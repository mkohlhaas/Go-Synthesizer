package synth

import (
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
)

const (
	// BlockSize is the number of frames processed per audio block.
	BlockSize = 64
	// SampleRate is the engine sample rate in Hz.
	SampleRate = 44100.0
)

type moduleEntry struct {
	mod   Module
	group string
	x, y  float64
}

func (e *moduleEntry) clone() *moduleEntry {
	c := *e
	return &c
}

// PatchBay is a directed graph of modules. Cables are virtual (Connection
// values); Compile turns them into direct buffer pointers between modules.
//
// All exported methods are safe for concurrent use. The audio goroutine calls
// ProcessBlock, which only takes a read lock; graph edits take the write lock
// and mark the patch dirty so the next ProcessBlock recompiles it.
type PatchBay struct {
	mu          sync.RWMutex
	modules     map[string]*moduleEntry
	order       []*moduleEntry // insertion order, deterministic output
	connections []Connection

	// Compiled state.
	compiled  []*moduleEntry
	feedback  []bool      // parallel to connections
	fbBuffers [][]float64 // one BlockSize buffer per feedback edge
	dirty     bool

	revision atomic.Uint64
	registry *Registry
}

// NewPatchBay creates an empty patch bay using DefaultRegistry for Spawn and
// preset loading.
func NewPatchBay() *PatchBay {
	return NewPatchBayWithRegistry(DefaultRegistry())
}

// NewPatchBayWithRegistry creates an empty patch bay with a custom registry.
func NewPatchBayWithRegistry(reg *Registry) *PatchBay {
	if reg == nil {
		reg = DefaultRegistry()
	}
	pb := &PatchBay{
		modules:  make(map[string]*moduleEntry),
		dirty:    true,
		registry: reg,
	}
	pb.revision.Store(1)
	return pb
}

// Registry returns the module factory registry used by Spawn.
func (pb *PatchBay) Registry() *Registry { return pb.registry }

// Revision returns a counter that increments on every graph edit. UIs use it
// to decide when cached renderings (Mermaid, layout, presets) are stale.
func (pb *PatchBay) Revision() uint64 { return pb.revision.Load() }

func (pb *PatchBay) touchLocked() {
	pb.dirty = true
	pb.revision.Add(1)
}

// Add registers a module in the ungrouped section of the rack.
func (pb *PatchBay) Add(m Module) error {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	return pb.addLocked(m, "")
}

// AddToGroup registers a module inside a named Mermaid subgraph / rack group.
func (pb *PatchBay) AddToGroup(group string, m Module) error {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	return pb.addLocked(m, group)
}

func (pb *PatchBay) addLocked(m Module, group string) error {
	if m == nil {
		return errors.New("synth: cannot add nil module")
	}
	id := m.ID()
	if id == "" {
		return errors.New("synth: module ID must not be empty")
	}
	if _, exists := pb.modules[id]; exists {
		return fmt.Errorf("synth: module %q already exists", id)
	}
	e := &moduleEntry{mod: m, group: group}
	pb.modules[id] = e
	pb.order = append(pb.order, e)
	pb.touchLocked()
	return nil
}

// Module looks up a module by ID.
func (pb *PatchBay) Module(id string) (Module, bool) {
	pb.mu.RLock()
	defer pb.mu.RUnlock()
	e, ok := pb.modules[id]
	if !ok {
		return nil, false
	}
	return e.mod, true
}

// IDs returns module IDs in insertion order.
func (pb *PatchBay) IDs() []string {
	pb.mu.RLock()
	defer pb.mu.RUnlock()
	out := make([]string, len(pb.order))
	for i, e := range pb.order {
		out[i] = e.mod.ID()
	}
	return out
}

// Modules returns all modules in insertion order.
func (pb *PatchBay) Modules() []Module {
	pb.mu.RLock()
	defer pb.mu.RUnlock()
	out := make([]Module, len(pb.order))
	for i, e := range pb.order {
		out[i] = e.mod
	}
	return out
}

// Group returns the group a module belongs to ("" when ungrouped).
func (pb *PatchBay) Group(id string) string {
	pb.mu.RLock()
	defer pb.mu.RUnlock()
	if e, ok := pb.modules[id]; ok {
		return e.group
	}
	return ""
}

// SetGroup moves a module into a group ("" removes it from any group).
func (pb *PatchBay) SetGroup(id, group string) error {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	e, ok := pb.modules[id]
	if !ok {
		return fmt.Errorf("synth: unknown module %q", id)
	}
	if e.group != group {
		e.group = group
		pb.revision.Add(1)
	}
	return nil
}

// SetPosition stores the faceplate position of a module (used by GUI and
// persisted in presets).
func (pb *PatchBay) SetPosition(id string, x, y float64) error {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	e, ok := pb.modules[id]
	if !ok {
		return fmt.Errorf("synth: unknown module %q", id)
	}
	if e.x != x || e.y != y {
		e.x, e.y = x, y
		pb.revision.Add(1)
	}
	return nil
}

// Position returns the stored faceplate position of a module.
func (pb *PatchBay) Position(id string) (x, y float64, ok bool) {
	pb.mu.RLock()
	defer pb.mu.RUnlock()
	e, exists := pb.modules[id]
	if !exists {
		return 0, 0, false
	}
	return e.x, e.y, true
}

// Remove deletes a module and every cable attached to it.
func (pb *PatchBay) Remove(id string) error {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	return pb.removeLocked(id)
}

func (pb *PatchBay) removeLocked(id string) error {
	if _, ok := pb.modules[id]; !ok {
		return fmt.Errorf("synth: unknown module %q", id)
	}
	delete(pb.modules, id)
	for i, e := range pb.order {
		if e.mod.ID() == id {
			pb.order = append(pb.order[:i], pb.order[i+1:]...)
			break
		}
	}
	kept := pb.connections[:0]
	for _, c := range pb.connections {
		if c.FromID != id && c.ToID != id {
			kept = append(kept, c)
		}
	}
	pb.connections = kept
	pb.touchLocked()
	return nil
}

// Spawn creates a module from the registry and adds it at (x, y). When id is
// empty a unique ID of the form "<Type>_<n>" is generated.
func (pb *PatchBay) Spawn(typeName, id string, x, y float64) (Module, error) {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	if id == "" {
		id = pb.uniqueIDLocked(typeName)
	}
	m, err := pb.registry.New(typeName, id)
	if err != nil {
		return nil, err
	}
	e := &moduleEntry{mod: m, x: x, y: y}
	if err := pb.addLocked(m, ""); err != nil {
		return nil, err
	}
	pb.modules[id] = e
	pb.order[len(pb.order)-1] = e
	return m, nil
}

func (pb *PatchBay) uniqueIDLocked(typeName string) string {
	for n := 1; ; n++ {
		id := fmt.Sprintf("%s_%d", typeName, n)
		if _, exists := pb.modules[id]; !exists {
			return id
		}
	}
}

// Connect adds a cable between two module ports. Port names are validated
// against PortDescriber when the module implements it. Connections to modules
// that are not InputModules are kept as virtual (metadata / ordering) edges.
func (pb *PatchBay) Connect(fromID, fromPort, toID, toPort string) error {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	return pb.connectLocked(Connection{FromID: fromID, FromPort: fromPort, ToID: toID, ToPort: toPort})
}

// ConnectModules is a convenience wrapper around Connect.
func (pb *PatchBay) ConnectModules(from Module, fromPort string, to Module, toPort string) error {
	if from == nil || to == nil {
		return errors.New("synth: cannot connect nil module")
	}
	return pb.Connect(from.ID(), fromPort, to.ID(), toPort)
}

func (pb *PatchBay) connectLocked(c Connection) error {
	if err := pb.validateConnectionLocked(c); err != nil {
		return err
	}
	for _, existing := range pb.connections {
		if existing == c {
			return fmt.Errorf("synth: %s.%s is already connected to %s.%s", c.FromID, c.FromPort, c.ToID, c.ToPort)
		}
	}
	pb.connections = append(pb.connections, c)
	pb.touchLocked()
	return nil
}

func (pb *PatchBay) validateConnectionLocked(c Connection) error {
	from, ok := pb.modules[c.FromID]
	if !ok {
		return fmt.Errorf("synth: unknown source module %q", c.FromID)
	}
	to, ok := pb.modules[c.ToID]
	if !ok {
		return fmt.Errorf("synth: unknown target module %q", c.ToID)
	}
	if c.FromPort == "" {
		return errors.New("synth: source port must not be empty")
	}
	if c.ToPort == "" {
		return errors.New("synth: target port must not be empty")
	}
	if pd, ok := from.mod.(PortDescriber); ok {
		if !containsString(pd.OutputPorts(), c.FromPort) {
			return fmt.Errorf("synth: module %q has no output port %q", c.FromID, c.FromPort)
		}
	}
	if pd, ok := to.mod.(PortDescriber); ok {
		if !containsString(pd.InputPorts(), c.ToPort) {
			return fmt.Errorf("synth: module %q has no input port %q", c.ToID, c.ToPort)
		}
	}
	return nil
}

func containsString(list []string, want string) bool {
	for _, s := range list {
		if s == want {
			return true
		}
	}
	return false
}

// Disconnect removes an exact cable. It is an error if the cable is absent.
func (pb *PatchBay) Disconnect(c Connection) error {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	return pb.disconnectLocked(c)
}

// DisconnectPorts removes a cable identified by its four endpoint strings.
func (pb *PatchBay) DisconnectPorts(fromID, fromPort, toID, toPort string) error {
	return pb.Disconnect(Connection{FromID: fromID, FromPort: fromPort, ToID: toID, ToPort: toPort})
}

func (pb *PatchBay) disconnectLocked(c Connection) error {
	for i, existing := range pb.connections {
		if existing == c {
			pb.connections = append(pb.connections[:i], pb.connections[i+1:]...)
			pb.touchLocked()
			return nil
		}
	}
	return fmt.Errorf("synth: no cable from %s.%s to %s.%s", c.FromID, c.FromPort, c.ToID, c.ToPort)
}

// Connections returns a copy of all cables in insertion order.
func (pb *PatchBay) Connections() []Connection {
	pb.mu.RLock()
	defer pb.mu.RUnlock()
	out := make([]Connection, len(pb.connections))
	copy(out, pb.connections)
	return out
}

// IsFeedback reports whether the cable at index i is a feedback edge that is
// delayed by one block. The slice is a snapshot taken at Compile time.
func (pb *PatchBay) FeedbackFlags() []bool {
	pb.mu.RLock()
	defer pb.mu.RUnlock()
	out := make([]bool, len(pb.feedback))
	copy(out, pb.feedback)
	return out
}

// Compile topologically sorts the graph and rebuilds every module's input
// buffers. Cycles are broken automatically: the edge(s) closing a cycle are
// marked as feedback and routed through a one-block delay buffer.
func (pb *PatchBay) Compile() error {
	pb.mu.Lock()
	defer pb.mu.Unlock()
	return pb.compileLocked()
}

func (pb *PatchBay) compileLocked() error {
	n := len(pb.order)
	index := make(map[string]int, n)
	for i, e := range pb.order {
		index[e.mod.ID()] = i
		// Unplug everything before rebuilding from the connection list.
		if im, ok := e.mod.(InputModule); ok {
			im.ClearInputs()
		}
	}

	m := len(pb.connections)
	adj := make([][]int, n)     // adjacency list of connection indices
	indeg := make([]int, n)     // count of non-feedback incoming edges
	feedback := make([]bool, m) // parallel to pb.connections
	fbBuffers := make([][]float64, m)

	for ci, c := range pb.connections {
		u, okU := index[c.FromID]
		v, okV := index[c.ToID]
		if !okU || !okV {
			continue
		}
		if u == v {
			// Self-patch: always a one-block delayed feedback edge.
			feedback[ci] = true
			continue
		}
		adj[u] = append(adj[u], ci)
		indeg[v]++
	}

	// Kahn's algorithm. Ready nodes are always taken in insertion order so the
	// resulting schedule (and Mermaid output) is deterministic.
	inOrder := make([]bool, n)
	processed := 0
	for processed < n {
		u := -1
		for i := 0; i < n; i++ {
			if !inOrder[i] && indeg[i] == 0 {
				u = i
				break
			}
		}
		if u == -1 {
			// A cycle remains. Pick the earliest unprocessed node and mark all
			// of its still-pending incoming edges as feedback.
			for i := 0; i < n; i++ {
				if !inOrder[i] {
					u = i
					break
				}
			}
			for ci, c := range pb.connections {
				if feedback[ci] {
					continue
				}
				from, okF := index[c.FromID]
				to, okT := index[c.ToID]
				if !okF || !okT || inOrder[from] || to != u || from == u {
					continue
				}
				feedback[ci] = true
				indeg[u]--
			}
			if indeg[u] > 0 {
				// Defensive: should not happen because every remaining
				// incoming edge was just marked.
				indeg[u] = 0
			}
		}
		inOrder[u] = true
		processed++
		for _, ci := range adj[u] {
			if feedback[ci] {
				continue
			}
			v := index[pb.connections[ci].ToID]
			indeg[v]--
		}
	}

	order := make([]*moduleEntry, 0, n)
	// Re-run the deterministic Kahn pass to produce the order (cheap; the
	// pass above already determined which edges are feedback).
	{
		ind := make([]int, n)
		for ci, c := range pb.connections {
			if feedback[ci] {
				continue
			}
			u, okU := index[c.FromID]
			v, okV := index[c.ToID]
			if !okU || !okV || u == v {
				continue
			}
			ind[v]++
		}
		done := make([]bool, n)
		for len(order) < n {
			u := -1
			for i := 0; i < n; i++ {
				if !done[i] && ind[i] == 0 {
					u = i
					break
				}
			}
			if u == -1 {
				// Should be impossible once feedback edges are excluded.
				for i := 0; i < n; i++ {
					if !done[i] {
						u = i
						break
					}
				}
			}
			done[u] = true
			order = append(order, pb.order[u])
			for _, ci := range adj[u] {
				if feedback[ci] {
					continue
				}
				v := index[pb.connections[ci].ToID]
				ind[v]--
			}
		}
	}

	// Rebuild input buffers now that feedback edges are known.
	for ci, c := range pb.connections {
		src, ok := pb.modules[c.FromID]
		if !ok {
			continue
		}
		dst, ok := pb.modules[c.ToID]
		if !ok {
			continue
		}
		im, ok := dst.mod.(InputModule)
		if !ok {
			continue // virtual connection
		}
		if feedback[ci] {
			buf := make([]float64, BlockSize)
			fbBuffers[ci] = buf
			im.AddInput(c.ToPort, buf)
			continue
		}
		buf := src.mod.GetOutput(c.FromPort)
		if len(buf) == 0 {
			continue
		}
		im.AddInput(c.ToPort, buf)
	}

	pb.compiled = order
	pb.feedback = feedback
	pb.fbBuffers = fbBuffers
	pb.dirty = false
	return nil
}

// ProcessBlock advances the whole graph by numSamples frames. Large requests
// are split into BlockSize chunks. It takes a read lock, so it never observes
// a half-rewired graph.
func (pb *PatchBay) ProcessBlock(numSamples int) {
	for numSamples > 0 {
		n := numSamples
		if n > BlockSize {
			n = BlockSize
		}
		pb.processChunk(n)
		numSamples -= n
	}
}

func (pb *PatchBay) processChunk(n int) {
	pb.mu.RLock()
	if pb.dirty {
		pb.mu.RUnlock()
		_ = pb.Compile()
		pb.mu.RLock()
	}
	for _, e := range pb.compiled {
		e.mod.Process(n)
	}
	// Feedback cables carry the previous block's output.
	for ci, isFB := range pb.feedback {
		if !isFB || pb.fbBuffers[ci] == nil {
			continue
		}
		c := pb.connections[ci]
		src, ok := pb.modules[c.FromID]
		if !ok {
			continue
		}
		out := src.mod.GetOutput(c.FromPort)
		buf := pb.fbBuffers[ci]
		limit := n
		if limit > len(out) {
			limit = len(out)
		}
		if limit > len(buf) {
			limit = len(buf)
		}
		copy(buf[:limit], out[:limit])
	}
	pb.mu.RUnlock()
}

// PatchEditor exposes graph mutations while a BatchPatch holds the write lock.
type PatchEditor struct {
	pb *PatchBay
}

// Add registers a module in the ungrouped section.
func (e *PatchEditor) Add(m Module) error { return e.pb.addLocked(m, "") }

// AddToGroup registers a module inside a named group.
func (e *PatchEditor) AddToGroup(group string, m Module) error {
	return e.pb.addLocked(m, group)
}

// Remove deletes a module and its cables.
func (e *PatchEditor) Remove(id string) error { return e.pb.removeLocked(id) }

// Connect adds a cable.
func (e *PatchEditor) Connect(fromID, fromPort, toID, toPort string) error {
	return e.pb.connectLocked(Connection{FromID: fromID, FromPort: fromPort, ToID: toID, ToPort: toPort})
}

// Disconnect removes a cable.
func (e *PatchEditor) Disconnect(c Connection) error { return e.pb.disconnectLocked(c) }

// Spawn creates a module from the registry and adds it.
func (e *PatchEditor) Spawn(typeName, id string, x, y float64) (Module, error) {
	if id == "" {
		id = e.pb.uniqueIDLocked(typeName)
	}
	m, err := e.pb.registry.New(typeName, id)
	if err != nil {
		return nil, err
	}
	entry := &moduleEntry{mod: m, x: x, y: y}
	if err := e.pb.addLocked(m, ""); err != nil {
		return nil, err
	}
	e.pb.modules[id] = entry
	e.pb.order[len(e.pb.order)-1] = entry
	return m, nil
}

// SetPosition stores a faceplate position.
func (e *PatchEditor) SetPosition(id string, x, y float64) error {
	entry, ok := e.pb.modules[id]
	if !ok {
		return fmt.Errorf("synth: unknown module %q", id)
	}
	entry.x, entry.y = x, y
	e.pb.revision.Add(1)
	return nil
}

// BatchPatch applies several graph edits atomically: the audio thread never
// sees an intermediate state, and if fn returns an error the patch is rolled
// back to its previous state.
func (pb *PatchBay) BatchPatch(fn func(*PatchEditor) error) error {
	pb.mu.Lock()
	defer pb.mu.Unlock()

	// Snapshot.
	oldModules := make(map[string]*moduleEntry, len(pb.modules))
	for id, e := range pb.modules {
		oldModules[id] = e.clone()
	}
	oldOrder := make([]*moduleEntry, len(pb.order))
	for i, e := range pb.order {
		oldOrder[i] = e.clone()
	}
	oldConnections := make([]Connection, len(pb.connections))
	copy(oldConnections, pb.connections)

	if err := fn(&PatchEditor{pb: pb}); err != nil {
		pb.modules = oldModules
		pb.order = oldOrder
		pb.connections = oldConnections
		pb.dirty = true
		pb.revision.Add(1)
		return err
	}
	return nil
}
