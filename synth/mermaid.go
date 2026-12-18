package synth

import (
	"fmt"
	"strings"
)

// ToMermaid renders the patch as a Mermaid flowchart. Modules in the same
// group are emitted inside a subgraph; cables are styled by signal type
// (audio = thick green, CV = blue, gate = dotted orange) and feedback edges
// are drawn as dotted red arrows labelled [FB].
func (pb *PatchBay) ToMermaid() string {
	pb.mu.RLock()
	if pb.dirty {
		pb.mu.RUnlock()
		_ = pb.Compile()
		pb.mu.RLock()
	}
	defer pb.mu.RUnlock()

	var b strings.Builder
	b.WriteString("graph LR\n")

	// Stable Mermaid node IDs, independent of module ID characters.
	nodeID := make(map[string]string, len(pb.order))
	used := make(map[string]bool, len(pb.order))
	for _, e := range pb.order {
		raw := e.mod.ID()
		id := sanitizeMermaidID(raw)
		if id == "" {
			id = "n"
		}
		base := id
		for n := 2; used[id]; n++ {
			id = fmt.Sprintf("%s_%d", base, n)
		}
		used[id] = true
		nodeID[raw] = id
	}

	// Groups in first-appearance order.
	var groupOrder []string
	grouped := make(map[string][]*moduleEntry)
	for _, e := range pb.order {
		if e.group == "" {
			continue
		}
		if _, exists := grouped[e.group]; !exists {
			groupOrder = append(groupOrder, e.group)
		}
		grouped[e.group] = append(grouped[e.group], e)
	}

	writeNode := func(e *moduleEntry) {
		id := e.mod.ID()
		nid := nodeID[id]
		label := mermaidLabel(id)
		shape := "[\"%s\"]"
		if shaper, ok := e.mod.(MermaidShaper); ok {
			if f := shaper.MermaidShape(); strings.Count(f, "%s") == 1 {
				shape = f
			}
		}
		b.WriteString("        " + nid + fmt.Sprintf(shape, label) + "\n")
	}

	for gi, g := range groupOrder {
		fmt.Fprintf(&b, "    subgraph sg_%d [\"%s\"]\n", gi+1, mermaidLabel(g))
		for _, e := range grouped[g] {
			writeNode(e)
		}
		b.WriteString("    end\n")
	}
	for _, e := range pb.order {
		if e.group != "" {
			continue
		}
		writeNode(e)
	}

	// Cables.
	b.WriteString("\n")
	type edgeStyle struct {
		kind SignalType
		fb   bool
	}
	var styles []edgeStyle
	for ci, c := range pb.connections {
		from, okF := pb.modules[c.FromID]
		to, okT := pb.modules[c.ToID]
		if !okF || !okT {
			continue
		}
		fb := ci < len(pb.feedback) && pb.feedback[ci]
		kind := classifySignal(from.mod, to.mod, c.FromPort, c.ToPort)
		arrow := "==>"
		switch {
		case fb:
			arrow = "-.->"
		case kind == SignalCV:
			arrow = "-->"
		case kind == SignalGate:
			arrow = "-.->"
		}
		label := fmt.Sprintf("%s → %s", c.FromPort, c.ToPort)
		if fb {
			label += " [FB]"
		}
		fmt.Fprintf(&b, "    %s %s|%s| %s\n", nodeID[c.FromID], arrow, label, nodeID[c.ToID])
		styles = append(styles, edgeStyle{kind: kind, fb: fb})
	}

	// Per-edge colours. linkStyle indices refer to edges in emission order.
	for i, s := range styles {
		switch {
		case s.fb:
			fmt.Fprintf(&b, "    linkStyle %d stroke:#e53935,stroke-width:2px,stroke-dasharray:4 3\n", i)
		case s.kind == SignalAudio:
			fmt.Fprintf(&b, "    linkStyle %d stroke:#43a047,stroke-width:3px\n", i)
		case s.kind == SignalCV:
			fmt.Fprintf(&b, "    linkStyle %d stroke:#1e88e5,stroke-width:1.5px\n", i)
		case s.kind == SignalGate:
			fmt.Fprintf(&b, "    linkStyle %d stroke:#fb8c00,stroke-width:1.5px,stroke-dasharray:2 3\n", i)
		}
	}
	return b.String()
}

func sanitizeMermaidID(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '_':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	out := b.String()
	if out == "" {
		return out
	}
	if out[0] >= '0' && out[0] <= '9' {
		out = "n_" + out
	}
	return out
}

func mermaidLabel(s string) string {
	s = strings.ReplaceAll(s, "\"", "'")
	s = strings.ReplaceAll(s, "\n", " ")
	return s
}

// classifySignal uses the SignalTyper interface when available and otherwise
// falls back to port-name heuristics.
func classifySignal(from Module, to Module, fromPort, toPort string) SignalType {
	if st, ok := from.(SignalTyper); ok {
		if kind, ok := st.OutputSignal(fromPort); ok {
			return kind
		}
	}
	if st, ok := to.(SignalTyper); ok {
		if kind, ok := st.InputSignal(toPort); ok {
			return kind
		}
	}
	return heuristicSignal(fromPort, toPort)
}

func heuristicSignal(fromPort, toPort string) SignalType {
	for _, p := range []string{fromPort, toPort} {
		lp := strings.ToLower(p)
		switch {
		case lp == "gate", lp == "trig", lp == "trigger", lp == "clock", lp == "clk", lp == "reset", lp == "accent":
			return SignalGate
		case lp == "voct", lp == "v/oct", lp == "cv", lp == "fm", lp == "pwm", lp == "cutoff", lp == "res", lp == "resonance",
			lp == "time", lp == "sym", lp == "symmetry", lp == "scale", lp == "drive", lp == "pitch":
			return SignalCV
		}
	}
	return SignalAudio
}

// GroupInfo describes a module's placement for UIs and diagnostics.
type GroupInfo struct {
	Name    string
	Modules []string
}

// Groups returns the rack groups in first-appearance order.
func (pb *PatchBay) Groups() []GroupInfo {
	pb.mu.RLock()
	defer pb.mu.RUnlock()
	idx := make(map[string]int)
	var out []GroupInfo
	for _, e := range pb.order {
		if e.group == "" {
			continue
		}
		i, ok := idx[e.group]
		if !ok {
			i = len(out)
			idx[e.group] = i
			out = append(out, GroupInfo{Name: e.group})
		}
		out[i].Modules = append(out[i].Modules, e.mod.ID())
	}
	return out
}
