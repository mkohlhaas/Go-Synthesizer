package rack

import (
	"fmt"
	"sort"
	"strings"

	"github.com/schmidh/go-synthesizer/synth"
)

// Layout constants (all in logical pixels / canvas units).
const (
	NodeWidth   = 220
	NodeHeaderH = 26
	PortRowH    = 18
	NodePad     = 8
	KnobCols    = 4
	KnobCellW   = 51
	KnobCellH   = 50
	KnobRadius  = 13
	JackRadius  = 6
)

// Point is a 2D position in canvas or screen space.
type Point struct {
	X, Y float32
}

// Jack is a clickable patch point on a module faceplate.
type Jack struct {
	ModuleID string
	Port     string
	IsOutput bool
	Signal   synth.SignalType
	Pos      Point
}

// Knob is a rendered parameter control.
type Knob struct {
	ModuleID string
	Key      string
	Min, Max float64
	Value    float64
	Norm     float32
	Pos      Point
}

// NodeBox is a module faceplate rectangle in canvas coordinates.
type NodeBox struct {
	ID      string
	Type    string
	Group   string
	X, Y    float32
	W, H    float32
	Inputs  []int // indices into Scene.Jacks
	Outputs []int
	Knobs   []int // indices into Scene.Knobs
}

// Scene is a snapshot of the patch layout used for drawing and hit testing.
type Scene struct {
	Nodes   []NodeBox
	Jacks   []Jack
	Knobs   []Knob
	outJack map[string]int
	inJack  map[string]int
	nodeIdx map[string]int
}

func jackKey(id, port string) string { return id + "\x00" + port }

// ModuleTypeName returns the registry type name of a module when available.
func ModuleTypeName(m synth.Module) string {
	if sm, ok := m.(synth.StatefulModule); ok {
		if t := sm.ModuleType(); t != "" {
			return t
		}
	}
	t := fmt.Sprintf("%T", m)
	t = strings.TrimPrefix(t, "*")
	if i := strings.LastIndex(t, "."); i >= 0 {
		t = t[i+1:]
	}
	return t
}

func numericParamKeys(m synth.Module) []string {
	sm, ok := m.(synth.StatefulModule)
	if !ok {
		return nil
	}
	ranger, ok := m.(synth.ParamRanger)
	if !ok {
		return nil
	}
	params := sm.GetParams()
	if len(params) == 0 {
		return nil
	}
	var keys []string
	for k, v := range params {
		switch v.(type) {
		case float64, float32, int, int64:
		default:
			continue
		}
		if _, _, ok := ranger.ParamRange(k); ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	return keys
}

func paramFloatValue(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case float32:
		return float64(x), true
	case int:
		return float64(x), true
	case int64:
		return float64(x), true
	}
	return 0, false
}

func nodePorts(m synth.Module) (ins, outs []string) {
	if pd, ok := m.(synth.PortDescriber); ok {
		ins = pd.InputPorts()
		outs = pd.OutputPorts()
	}
	return ins, outs
}

// nodeDimensions computes the faceplate size and the controls it hosts.
func nodeDimensions(m synth.Module) (w, h float32, ins, outs, params []string) {
	ins, outs = nodePorts(m)
	params = numericParamKeys(m)
	rows := len(ins)
	if len(outs) > rows {
		rows = len(outs)
	}
	h = NodeHeaderH
	if rows > 0 {
		h += 6 + float32(rows)*PortRowH
	}
	if len(params) > 0 {
		knobRows := (len(params) + KnobCols - 1) / KnobCols
		h += 6 + float32(knobRows)*KnobCellH
	}
	h += 8
	return NodeWidth, h, ins, outs, params
}

// PortSignal reports the signal type carried by a port, falling back to a
// heuristic on the port name for modules without SignalTyper.
func PortSignal(m synth.Module, port string, output bool) synth.SignalType {
	if st, ok := m.(synth.SignalTyper); ok {
		if output {
			if t, ok := st.OutputSignal(port); ok {
				return t
			}
		} else if t, ok := st.InputSignal(port); ok {
			return t
		}
	}
	return guessSignal(port)
}

func guessSignal(port string) synth.SignalType {
	p := strings.ToLower(port)
	for _, kw := range []string{"gate", "trig", "clock", "reset", "div", "mult"} {
		if strings.Contains(p, kw) {
			return synth.SignalGate
		}
	}
	for _, kw := range []string{"voct", "cv", "fm", "pwm", "cutoff", "time", "scale", "drive", "sym"} {
		if strings.Contains(p, kw) {
			return synth.SignalCV
		}
	}
	return synth.SignalAudio
}

// BuildScene snapshots the patch graph and computes every faceplate, jack and
// knob position in canvas coordinates.
func BuildScene(pb *synth.PatchBay) *Scene {
	s := &Scene{
		outJack: make(map[string]int),
		inJack:  make(map[string]int),
		nodeIdx: make(map[string]int),
	}
	for _, m := range pb.Modules() {
		id := m.ID()
		px, py, _ := pb.Position(id)
		w, h, ins, outs, params := nodeDimensions(m)
		box := NodeBox{
			ID:    id,
			Type:  ModuleTypeName(m),
			Group: pb.Group(id),
			X:     float32(px),
			Y:     float32(py),
			W:     w,
			H:     h,
		}
		rows := len(ins)
		if len(outs) > rows {
			rows = len(outs)
		}
		for i, p := range ins {
			idx := len(s.Jacks)
			s.Jacks = append(s.Jacks, Jack{
				ModuleID: id,
				Port:     p,
				IsOutput: false,
				Signal:   PortSignal(m, p, false),
				Pos: Point{
					X: box.X,
					Y: box.Y + NodeHeaderH + 6 + PortRowH*(float32(i)+0.5),
				},
			})
			box.Inputs = append(box.Inputs, idx)
			s.inJack[jackKey(id, p)] = idx
		}
		for i, p := range outs {
			idx := len(s.Jacks)
			s.Jacks = append(s.Jacks, Jack{
				ModuleID: id,
				Port:     p,
				IsOutput: true,
				Signal:   PortSignal(m, p, true),
				Pos: Point{
					X: box.X + box.W,
					Y: box.Y + NodeHeaderH + 6 + PortRowH*(float32(i)+0.5),
				},
			})
			box.Outputs = append(box.Outputs, idx)
			s.outJack[jackKey(id, p)] = idx
		}
		if len(params) > 0 {
			sm := m.(synth.StatefulModule)
			ranger := m.(synth.ParamRanger)
			vals := sm.GetParams()
			knobTop := box.Y + NodeHeaderH + 6 + float32(rows)*PortRowH + 6
			for i, key := range params {
				lo, hi, _ := ranger.ParamRange(key)
				val, _ := paramFloatValue(vals[key])
				norm := float32(0)
				if hi > lo {
					norm = float32((val - lo) / (hi - lo))
				}
				if norm < 0 {
					norm = 0
				} else if norm > 1 {
					norm = 1
				}
				row := i / KnobCols
				col := i % KnobCols
				kidx := len(s.Knobs)
				s.Knobs = append(s.Knobs, Knob{
					ModuleID: id,
					Key:      key,
					Min:      lo,
					Max:      hi,
					Value:    val,
					Norm:     norm,
					Pos: Point{
						X: box.X + NodePad + KnobCellW*(float32(col)+0.5),
						Y: knobTop + KnobCellH*float32(row) + 20,
					},
				})
				box.Knobs = append(box.Knobs, kidx)
			}
		}
		s.nodeIdx[id] = len(s.Nodes)
		s.Nodes = append(s.Nodes, box)
	}
	return s
}

// Node returns the node with the given ID.
func (s *Scene) Node(id string) (NodeBox, bool) {
	i, ok := s.nodeIdx[id]
	if !ok {
		return NodeBox{}, false
	}
	return s.Nodes[i], true
}

// OutJack looks up an output jack by module ID and port.
func (s *Scene) OutJack(id, port string) (Jack, bool) {
	i, ok := s.outJack[jackKey(id, port)]
	if !ok {
		return Jack{}, false
	}
	return s.Jacks[i], true
}

// InJack looks up an input jack by module ID and port.
func (s *Scene) InJack(id, port string) (Jack, bool) {
	i, ok := s.inJack[jackKey(id, port)]
	if !ok {
		return Jack{}, false
	}
	return s.Jacks[i], true
}

// JackAt returns the nearest jack within radius of p (canvas coords).
func (s *Scene) JackAt(p Point, radius float32) (Jack, bool) {
	best := -1
	var bestD float32 = radius * radius
	for i := range s.Jacks {
		d := distSq(p, s.Jacks[i].Pos)
		if d <= bestD {
			bestD = d
			best = i
		}
	}
	if best < 0 {
		return Jack{}, false
	}
	return s.Jacks[best], true
}

// KnobAt returns the nearest knob within radius of p (canvas coords).
func (s *Scene) KnobAt(p Point, radius float32) (int, bool) {
	best := -1
	var bestD float32 = radius * radius
	for i := range s.Knobs {
		d := distSq(p, s.Knobs[i].Pos)
		if d <= bestD {
			bestD = d
			best = i
		}
	}
	if best < 0 {
		return -1, false
	}
	return best, true
}

// NodeAt returns the topmost node containing p (canvas coords).
func (s *Scene) NodeAt(p Point) (int, bool) {
	for i := len(s.Nodes) - 1; i >= 0; i-- {
		n := s.Nodes[i]
		if p.X >= n.X && p.X <= n.X+n.W && p.Y >= n.Y && p.Y <= n.Y+n.H {
			return i, true
		}
	}
	return -1, false
}

func distSq(a, b Point) float32 {
	dx, dy := a.X-b.X, a.Y-b.Y
	return dx*dx + dy*dy
}

// CablePoint evaluates a cubic bezier cable curve at t in [0, 1].
func CablePoint(from, to Point, t float32) Point {
	dx := to.X - from.X
	if dx < 0 {
		dx = -dx
	}
	dx *= 0.5
	if dx < 50 {
		dx = 50
	}
	c1 := Point{from.X + dx, from.Y}
	c2 := Point{to.X - dx, to.Y}
	u := 1 - t
	u2, u3 := u*u, u*u*u
	t2, t3 := t*t, t*t*t
	return Point{
		X: u3*from.X + 3*u2*t*c1.X + 3*u*t2*c2.X + t3*to.X,
		Y: u3*from.Y + 3*u2*t*c1.Y + 3*u*t2*c2.Y + t3*to.Y,
	}
}

// EnsureLayout assigns a grid layout grouped by Mermaid subgraph whenever a
// patch has no meaningful stored faceplate positions (for example the demo
// patches or freshly loaded presets).
func EnsureLayout(pb *synth.PatchBay) {
	mods := pb.Modules()
	if len(mods) == 0 {
		return
	}
	seen := make(map[[2]float64]int)
	needs := false
	for _, m := range mods {
		x, y, _ := pb.Position(m.ID())
		key := [2]float64{x, y}
		seen[key]++
		if (x == 0 && y == 0) || seen[key] > 1 {
			needs = true
		}
	}
	if !needs {
		return
	}
	var groups []string
	byGroup := make(map[string][]synth.Module)
	for _, m := range mods {
		g := pb.Group(m.ID())
		if _, ok := byGroup[g]; !ok {
			groups = append(groups, g)
		}
		byGroup[g] = append(byGroup[g], m)
	}
	const (
		startX = 40.0
		startY = 40.0
		gapX   = 70.0
		gapY   = 40.0
	)
	for col, g := range groups {
		x := float32(startX + float64(col)*(NodeWidth+gapX))
		y := float32(startY)
		for _, m := range byGroup[g] {
			_, h, _, _, _ := nodeDimensions(m)
			_ = pb.SetPosition(m.ID(), float64(x), float64(y))
			y += h + gapY
		}
	}
}

// FreeSpot returns a canvas position near (x, y) that does not overlap any
// node in the scene.
func (s *Scene) FreeSpot(x, y float32) Point {
	p := Point{X: x - NodeWidth/2, Y: y - 40}
	for attempt := 0; attempt < 40; attempt++ {
		overlap := false
		for _, n := range s.Nodes {
			if p.X < n.X+n.W+20 && p.X+NodeWidth+20 > n.X &&
				p.Y < n.Y+n.H+20 && p.Y+160 > n.Y {
				overlap = true
				break
			}
		}
		if !overlap {
			return p
		}
		p.Y += 40
		if attempt%8 == 7 {
			p.Y -= 320
			p.X += NodeWidth + 60
		}
	}
	return p
}

// FindStereoOut returns the first module implementing synth.StereoOut.
func FindStereoOut(pb *synth.PatchBay) synth.StereoOut {
	for _, m := range pb.Modules() {
		if so, ok := m.(synth.StereoOut); ok {
			return so
		}
	}
	return nil
}
