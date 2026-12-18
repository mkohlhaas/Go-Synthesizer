package synth

import (
	"strings"
	"testing"
)

func TestMermaidExport(t *testing.T) {
	pb := NewPatchBayWithRegistry(NewRegistry())

	osc := newTestMod("Osc 1", 1)
	osc.shape = "{{%s}}"
	osc.hasSig, osc.sig = true, SignalAudio
	vca := newTestMod("VCA_1", 0)
	vca.shape = "(%s)"
	vca.hasSig, vca.sig = true, SignalAudio
	delay := newTestMod("Delay_1", 0)
	delay.shape = "[(%s)]"
	delay.hasSig, delay.sig = true, SignalAudio
	reverb := newTestMod("Reverb_1", 0)
	reverb.hasSig, reverb.sig = true, SignalAudio
	cv := newTestMod("LFO_1", 0)
	cv.hasSig, cv.sig = true, SignalCV
	gate := newTestMod("Gate_1", 0)
	gate.hasSig, gate.sig = true, SignalGate

	_ = pb.AddToGroup("Voice", osc)
	_ = pb.AddToGroup("Voice", vca)
	_ = pb.AddToGroup("Voice", cv)
	_ = pb.AddToGroup("Voice", gate)
	_ = pb.AddToGroup("Effects Rack", delay)
	_ = pb.AddToGroup("Effects Rack", reverb)

	_ = pb.Connect("Osc 1", "out", "VCA_1", "in")
	_ = pb.Connect("LFO_1", "out", "VCA_1", "in")
	_ = pb.Connect("Gate_1", "out", "VCA_1", "in")
	_ = pb.Connect("VCA_1", "out", "Delay_1", "in")
	_ = pb.Connect("Delay_1", "out", "Reverb_1", "in")
	_ = pb.Connect("Reverb_1", "out", "Delay_1", "in") // feedback

	out := pb.ToMermaid()
	checks := []string{
		"graph LR",
		`subgraph sg_1 ["Voice"]`,
		`subgraph sg_2 ["Effects Rack"]`,
		`Osc_1{{Osc 1}}`,
		`VCA_1(VCA_1)`,
		`Delay_1[(Delay_1)]`,
		`Reverb_1["Reverb_1"]`,
		`Osc_1 ==>|out → in| VCA_1`,
		`LFO_1 -->|out → in| VCA_1`,
		`Gate_1 -.->|out → in| VCA_1`,
		`[FB]`,
		`stroke:#e53935`,
		`stroke:#43a047`,
		`stroke:#1e88e5`,
		`stroke:#fb8c00`,
	}
	for _, want := range checks {
		if !strings.Contains(out, want) {
			t.Errorf("Mermaid output missing %q\n%s", want, out)
		}
	}
}

func TestMermaidFeedbackSelfLoop(t *testing.T) {
	pb := NewPatchBayWithRegistry(NewRegistry())
	a := newTestMod("Echo", 1)
	_ = pb.Add(a)
	if err := pb.Connect("Echo", "out", "Echo", "in"); err != nil {
		t.Fatal(err)
	}
	out := pb.ToMermaid()
	if !strings.Contains(out, `Echo ==>|out → in [FB]| Echo`) && !strings.Contains(out, `Echo -.->|out → in [FB]| Echo`) {
		t.Fatalf("self-loop feedback edge missing:\n%s", out)
	}
	if !strings.Contains(out, "stroke:#e53935") {
		t.Fatalf("feedback style missing:\n%s", out)
	}
}

func TestMermaidHeuristicSignalTypes(t *testing.T) {
	pb := NewPatchBayWithRegistry(NewRegistry())
	a := newTestMod("Seq", 1)
	a.outs = []string{"out", "gate"}
	b := newTestMod("Env", 0)
	_ = pb.Add(a)
	_ = pb.Add(b)
	if err := pb.Connect("Seq", "gate", "Env", "in"); err != nil {
		t.Fatal(err)
	}
	out := pb.ToMermaid()
	if !strings.Contains(out, "Seq -.->|gate → in| Env") {
		t.Fatalf("gate heuristic not applied:\n%s", out)
	}
	if !strings.Contains(out, "stroke:#fb8c00") {
		t.Fatalf("gate colour missing:\n%s", out)
	}
}
