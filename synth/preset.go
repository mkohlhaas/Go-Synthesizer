package synth

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"sync"
)

// Factory builds a module with the given unique ID.
type Factory func(id string) Module

// Registry maps module type names to factories. It is used by PatchBay.Spawn
// and by preset loading.
type Registry struct {
	mu        sync.RWMutex
	factories map[string]Factory
	order     []string
}

// NewRegistry creates an empty registry.
func NewRegistry() *Registry {
	return &Registry{factories: make(map[string]Factory)}
}

// Register adds or replaces a module factory.
func (r *Registry) Register(name string, f Factory) {
	if name == "" || f == nil {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if _, exists := r.factories[name]; !exists {
		r.order = append(r.order, name)
	}
	r.factories[name] = f
}

// New constructs a module of the named type.
func (r *Registry) New(name, id string) (Module, error) {
	r.mu.RLock()
	f, ok := r.factories[name]
	r.mu.RUnlock()
	if !ok {
		return nil, fmt.Errorf("synth: unknown module type %q", name)
	}
	m := f(id)
	if m == nil {
		return nil, fmt.Errorf("synth: factory for %q returned nil", name)
	}
	return m, nil
}

// Has reports whether a module type is registered.
func (r *Registry) Has(name string) bool {
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.factories[name]
	return ok
}

// Types returns registered type names in registration order.
func (r *Registry) Types() []string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]string, len(r.order))
	copy(out, r.order)
	return out
}

// SortedTypes returns registered type names alphabetically.
func (r *Registry) SortedTypes() []string {
	out := r.Types()
	sort.Strings(out)
	return out
}

var (
	defaultRegistryOnce sync.Once
	defaultRegistry     *Registry
)

// DefaultRegistry returns the process-wide registry. The synth/modules package
// registers its built-in modules into it from an init function.
func DefaultRegistry() *Registry {
	defaultRegistryOnce.Do(func() {
		defaultRegistry = NewRegistry()
	})
	return defaultRegistry
}

// RegisterModule registers a factory in DefaultRegistry.
func RegisterModule(name string, f Factory) {
	DefaultRegistry().Register(name, f)
}

// PresetLinker lets a module resolve a reference to another module by ID when
// a preset is loaded (for example ChordSequencer -> PolyAllocator).
type PresetLinker interface {
	LinkPreset(resolve func(id string) Module, targetID string) error
}

// ModuleSpec is the serialised form of a single module in a preset.
type ModuleSpec struct {
	ID     string         `json:"id"`
	Type   string         `json:"type"`
	Group  string         `json:"group,omitempty"`
	X      float64        `json:"x,omitempty"`
	Y      float64        `json:"y,omitempty"`
	Params map[string]any `json:"params,omitempty"`
}

// PatchPreset is the JSON document written by SaveJSON and read by LoadJSON.
type PatchPreset struct {
	Version     int          `json:"version"`
	Modules     []ModuleSpec `json:"modules"`
	Connections []Connection `json:"connections"`
}

// PresetVersion is the current preset schema version.
const PresetVersion = 1

// SavePreset snapshots the patch as a serialisable preset.
func (pb *PatchBay) SavePreset() (PatchPreset, error) {
	pb.mu.RLock()
	defer pb.mu.RUnlock()

	p := PatchPreset{
		Version:     PresetVersion,
		Modules:     make([]ModuleSpec, 0, len(pb.order)),
		Connections: make([]Connection, len(pb.connections)),
	}
	copy(p.Connections, pb.connections)
	for _, e := range pb.order {
		sm, ok := e.mod.(StatefulModule)
		if !ok {
			return PatchPreset{}, fmt.Errorf("synth: module %q (%T) is not serialisable", e.mod.ID(), e.mod)
		}
		p.Modules = append(p.Modules, ModuleSpec{
			ID:     e.mod.ID(),
			Type:   sm.ModuleType(),
			Group:  e.group,
			X:      e.x,
			Y:      e.y,
			Params: sm.GetParams(),
		})
	}
	return p, nil
}

// SaveJSON writes the preset as indented JSON.
func (pb *PatchBay) SaveJSON(w io.Writer) error {
	p, err := pb.SavePreset()
	if err != nil {
		return err
	}
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	return enc.Encode(p)
}

// SaveFile writes the preset to a JSON file.
func (pb *PatchBay) SaveFile(path string) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := pb.SaveJSON(f); err != nil {
		return err
	}
	return f.Close()
}

// LoadJSON decodes a preset from a JSON reader.
func LoadJSON(r io.Reader) (*PatchPreset, error) {
	var p PatchPreset
	dec := json.NewDecoder(r)
	if err := dec.Decode(&p); err != nil {
		return nil, err
	}
	if p.Version > PresetVersion {
		return nil, fmt.Errorf("synth: preset version %d is newer than supported version %d", p.Version, PresetVersion)
	}
	return &p, nil
}

// LoadFile decodes a preset from a JSON file.
func LoadFile(path string) (*PatchPreset, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return LoadJSON(f)
}

// LoadPreset replaces the entire patch with the given preset. Either the whole
// preset is applied or the patch is left untouched.
func (pb *PatchBay) LoadPreset(p PatchPreset) error {
	modules := make(map[string]*moduleEntry, len(p.Modules))
	order := make([]*moduleEntry, 0, len(p.Modules))
	for _, spec := range p.Modules {
		if spec.ID == "" {
			return errors.New("synth: preset module has empty id")
		}
		if _, dup := modules[spec.ID]; dup {
			return fmt.Errorf("synth: duplicate module id %q in preset", spec.ID)
		}
		m, err := pb.registry.New(spec.Type, spec.ID)
		if err != nil {
			return err
		}
		if sm, ok := m.(StatefulModule); ok && len(spec.Params) > 0 {
			sm.SetParams(spec.Params)
		}
		e := &moduleEntry{mod: m, group: spec.Group, x: spec.X, y: spec.Y}
		modules[spec.ID] = e
		order = append(order, e)
	}

	resolve := func(id string) Module {
		if e, ok := modules[id]; ok {
			return e.mod
		}
		return nil
	}
	for _, spec := range p.Modules {
		linker, ok := modules[spec.ID].mod.(PresetLinker)
		if !ok || spec.Params == nil {
			continue
		}
		target, _ := spec.Params["target"].(string)
		if target == "" {
			continue
		}
		if err := linker.LinkPreset(resolve, target); err != nil {
			return fmt.Errorf("synth: linking module %q: %w", spec.ID, err)
		}
	}

	// Validate and install the connections on a temporary bay sharing the
	// registry, then swap the finished graph in atomically.
	tmp := &PatchBay{modules: modules, order: order, registry: pb.registry}
	for _, c := range p.Connections {
		if err := tmp.connectLocked(c); err != nil {
			return err
		}
	}

	pb.mu.Lock()
	pb.modules = modules
	pb.order = order
	pb.connections = tmp.connections
	pb.compiled = nil
	pb.feedback = nil
	pb.fbBuffers = nil
	pb.dirty = true
	pb.revision.Add(1)
	pb.mu.Unlock()

	return pb.Compile()
}

// LoadJSONReader is a convenience method that loads a preset directly from an
// io.Reader into the patch bay.
func (pb *PatchBay) LoadJSONReader(r io.Reader) error {
	p, err := LoadJSON(r)
	if err != nil {
		return err
	}
	return pb.LoadPreset(*p)
}

// LoadFile replaces the patch with the preset stored at path.
func (pb *PatchBay) LoadFile(path string) error {
	p, err := LoadFile(path)
	if err != nil {
		return err
	}
	return pb.LoadPreset(*p)
}
