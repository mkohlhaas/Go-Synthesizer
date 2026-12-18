package rack

import (
	"bytes"
	"testing"

	"github.com/schmidh/go-synthesizer/synth"
	"github.com/schmidh/go-synthesizer/synth/modules"
	"github.com/schmidh/go-synthesizer/synth/patches"
)

func TestBuildSceneLayout(t *testing.T) {
	pb, _, err := patches.Build("acid")
	if err != nil {
		t.Fatalf("build acid: %v", err)
	}
	EnsureLayout(pb)
	scene := BuildScene(pb)
	if len(scene.Nodes) != len(pb.IDs()) {
		t.Fatalf("scene nodes = %d, want %d", len(scene.Nodes), len(pb.IDs()))
	}
	for _, n := range scene.Nodes {
		if n.W != NodeWidth || n.H <= NodeHeaderH {
			t.Errorf("node %s has size %v x %v", n.ID, n.W, n.H)
		}
		if len(n.Inputs) == 0 && len(n.Outputs) == 0 {
			t.Errorf("node %s has no jacks", n.ID)
		}
		for _, ji := range n.Inputs {
			j := scene.Jacks[ji]
			if !j.IsOutput && j.Pos.X != n.X {
				t.Errorf("input jack %s.%s x = %v, want %v", j.ModuleID, j.Port, j.Pos.X, n.X)
			}
		}
		for _, ji := range n.Outputs {
			j := scene.Jacks[ji]
			if !j.IsOutput || j.Pos.X != n.X+n.W {
				t.Errorf("output jack %s.%s x = %v, want %v", j.ModuleID, j.Port, j.Pos.X, n.X+n.W)
			}
		}
		for _, ki := range n.Knobs {
			k := scene.Knobs[ki]
			if k.Norm < 0 || k.Norm > 1 {
				t.Errorf("knob %s.%s norm = %v out of range", k.ModuleID, k.Key, k.Norm)
			}
			if k.Pos.X < n.X || k.Pos.X > n.X+n.W || k.Pos.Y < n.Y || k.Pos.Y > n.Y+n.H {
				t.Errorf("knob %s.%s at %+v outside node %s", k.ModuleID, k.Key, k.Pos, n.ID)
			}
		}
	}
}

func TestSceneHitTesting(t *testing.T) {
	pb, _, err := patches.Build("acid")
	if err != nil {
		t.Fatal(err)
	}
	EnsureLayout(pb)
	scene := BuildScene(pb)
	if len(scene.Jacks) == 0 || len(scene.Knobs) == 0 {
		t.Fatal("expected jacks and knobs in acid patch")
	}

	j := scene.Jacks[0]
	got, ok := scene.JackAt(j.Pos, 4)
	if !ok || got.ModuleID != j.ModuleID || got.Port != j.Port {
		t.Fatalf("JackAt = %+v, %v; want %+v", got, ok, j)
	}
	if _, ok := scene.JackAt(Point{X: -1000, Y: -1000}, 4); ok {
		t.Error("JackAt far away should fail")
	}

	k := scene.Knobs[0]
	ki, ok := scene.KnobAt(k.Pos, 4)
	if !ok || scene.Knobs[ki].ModuleID != k.ModuleID || scene.Knobs[ki].Key != k.Key {
		t.Fatalf("KnobAt = %d, %v; want %s.%s", ki, ok, k.ModuleID, k.Key)
	}

	n := scene.Nodes[0]
	ni, ok := scene.NodeAt(Point{X: n.X + n.W/2, Y: n.Y + n.H/2})
	if !ok || scene.Nodes[ni].ID != n.ID {
		t.Fatalf("NodeAt = %d, %v; want %s", ni, ok, n.ID)
	}
	if _, ok := scene.NodeAt(Point{X: -500, Y: -500}); ok {
		t.Error("NodeAt far away should fail")
	}
}

func TestCablePointEndpoints(t *testing.T) {
	from := Point{X: 10, Y: 20}
	to := Point{X: 300, Y: 120}
	if p := CablePoint(from, to, 0); p != from {
		t.Errorf("t=0 got %+v, want %+v", p, from)
	}
	if p := CablePoint(from, to, 1); p != to {
		t.Errorf("t=1 got %+v, want %+v", p, to)
	}
	mid := CablePoint(from, to, 0.5)
	if mid.X <= from.X || mid.X >= to.X {
		t.Errorf("midpoint x = %v, want between %v and %v", mid.X, from.X, to.X)
	}
}

func TestEnsureLayoutIdempotent(t *testing.T) {
	pb, _, err := patches.Build("pluck")
	if err != nil {
		t.Fatal(err)
	}
	EnsureLayout(pb)
	first := make(map[string][2]float64)
	for _, id := range pb.IDs() {
		x, y, ok := pb.Position(id)
		if !ok {
			t.Fatalf("missing position for %s", id)
		}
		first[id] = [2]float64{x, y}
	}
	EnsureLayout(pb)
	for id, want := range first {
		x, y, _ := pb.Position(id)
		if x != want[0] || y != want[1] {
			t.Errorf("second EnsureLayout moved %s from %v to (%v,%v)", id, want, x, y)
		}
	}
	// Nodes should not overlap after auto-layout.
	scene := BuildScene(pb)
	for i := 0; i < len(scene.Nodes); i++ {
		for j := i + 1; j < len(scene.Nodes); j++ {
			a, b := scene.Nodes[i], scene.Nodes[j]
			overlap := a.X < b.X+b.W && a.X+a.W > b.X && a.Y < b.Y+b.H && a.Y+a.H > b.Y
			if overlap {
				t.Errorf("nodes %s and %s overlap after EnsureLayout", a.ID, b.ID)
			}
		}
	}
}

func TestPortSignal(t *testing.T) {
	osc := modules.NewPolyBLEPOsc("O", 440)
	if got := PortSignal(osc, "voct", false); got != synth.SignalCV {
		t.Errorf("osc voct signal = %v, want CV", got)
	}
	if got := PortSignal(osc, "saw", true); got != synth.SignalAudio {
		t.Errorf("osc saw signal = %v, want audio", got)
	}
	seq := modules.NewStepSequencer("S", 120, modules.MustNotes("A2"))
	if got := PortSignal(seq, "gate", true); got != synth.SignalGate {
		t.Errorf("seq gate signal = %v, want gate", got)
	}
	if got := PortSignal(seq, "cv", true); got != synth.SignalCV {
		t.Errorf("seq cv signal = %v, want CV", got)
	}
	if got := guessSignal("my_clock"); got != synth.SignalGate {
		t.Errorf("guessSignal(my_clock) = %v, want gate", got)
	}
	if got := guessSignal("audio_out"); got != synth.SignalAudio {
		t.Errorf("guessSignal(audio_out) = %v, want audio", got)
	}
}

func TestSceneKnobsAndSpawn(t *testing.T) {
	pb, _, err := patches.Build("acid")
	if err != nil {
		t.Fatal(err)
	}
	EnsureLayout(pb)
	scene := BuildScene(pb)
	knobCount := func(id string) int {
		for _, n := range scene.Nodes {
			if n.ID == id {
				return len(n.Knobs)
			}
		}
		return -1
	}
	if got := knobCount("VCF_1"); got != 2 {
		t.Errorf("VCF_1 knobs = %d, want 2", got)
	}
	if got := knobCount("Env_1"); got != 4 {
		t.Errorf("Env_1 knobs = %d, want 4", got)
	}

	spot := scene.FreeSpot(600, 400)
	m, err := pb.Spawn("SVFilter", "", float64(spot.X), float64(spot.Y))
	if err != nil {
		t.Fatalf("spawn: %v", err)
	}
	scene2 := BuildScene(pb)
	n, ok := scene2.Node(m.ID())
	if !ok {
		t.Fatalf("spawned module %s missing from scene", m.ID())
	}
	for _, existing := range scene.Nodes {
		overlap := n.X < existing.X+existing.W && n.X+n.W > existing.X && n.Y < existing.Y+existing.H && n.Y+n.H > existing.Y
		if overlap {
			t.Errorf("spawned node %s overlaps %s", n.ID, existing.ID)
		}
	}
}

func TestShaderSourcesEmbeddedAndCompile(t *testing.T) {
	wave, spec, liss := ShaderSources()
	for name, src := range map[string][]byte{
		"waveform":  wave,
		"spectrum":  spec,
		"lissajous": liss,
	} {
		if len(src) == 0 {
			t.Errorf("%s shader source is empty", name)
		}
		if !bytes.Contains(src, []byte("func Fragment")) {
			t.Errorf("%s shader has no Fragment entry point", name)
		}
		if !bytes.Contains(src, []byte("//kage:unit pixels")) {
			t.Errorf("%s shader is missing pixel unit directive", name)
		}
	}
	w, s, l, err := compileShaders()
	if err != nil {
		t.Fatalf("compileShaders: %v", err)
	}
	if w == nil || s == nil || l == nil {
		t.Fatal("compileShaders returned nil shader")
	}
}
