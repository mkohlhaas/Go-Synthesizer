package synth

import (
	"bytes"
	"strings"
	"testing"
)

func TestPresetRoundTrip(t *testing.T) {
	reg := NewRegistry()
	reg.Register("TestMod", func(id string) Module { return newTestMod(id, 0) })

	pb := NewPatchBayWithRegistry(reg)
	a := newTestMod("A", 3.5)
	b := newTestMod("B", 0)
	b.sumPorts = []string{"in"}
	if err := pb.AddToGroup("Voice", a); err != nil {
		t.Fatal(err)
	}
	if err := pb.AddToGroup("Voice", b); err != nil {
		t.Fatal(err)
	}
	if err := pb.SetPosition("A", 12, 34); err != nil {
		t.Fatal(err)
	}
	if err := pb.Connect("A", "out", "B", "in"); err != nil {
		t.Fatal(err)
	}

	var buf bytes.Buffer
	if err := pb.SaveJSON(&buf); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(buf.String(), `"version": 1`) {
		t.Fatalf("preset JSON missing version:\n%s", buf.String())
	}
	preset, err := LoadJSON(bytes.NewReader(buf.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	if len(preset.Modules) != 2 || len(preset.Connections) != 1 {
		t.Fatalf("preset = %+v", preset)
	}

	pb2 := NewPatchBayWithRegistry(reg)
	if err := pb2.LoadPreset(*preset); err != nil {
		t.Fatal(err)
	}
	if len(pb2.Modules()) != 2 {
		t.Fatalf("loaded modules = %d, want 2", len(pb2.Modules()))
	}
	if got := pb2.Group("A"); got != "Voice" {
		t.Fatalf("loaded group = %q, want Voice", got)
	}
	x, y, ok := pb2.Position("A")
	if !ok || x != 12 || y != 34 {
		t.Fatalf("loaded position = (%v,%v,%v), want (12,34,true)", x, y, ok)
	}
	m, ok := pb2.Module("A")
	if !ok {
		t.Fatal("module A missing after load")
	}
	tm := m.(*testMod)
	if tm.value != 3.5 {
		t.Fatalf("loaded value = %v, want 3.5", tm.value)
	}
	if len(pb2.Connections()) != 1 {
		t.Fatalf("loaded connections = %v, want 1", pb2.Connections())
	}
	pb2.ProcessBlock(4)
	b2 := pb2.Modules()[1].(*testMod)
	if b2.out[0] != 3.5 {
		t.Fatalf("loaded patch audio = %v, want 3.5", b2.out[0])
	}

	// The loaded patch must also be re-saveable.
	if _, err := pb2.SavePreset(); err != nil {
		t.Fatalf("re-save after load: %v", err)
	}
}

func TestLoadPresetIsAtomic(t *testing.T) {
	reg := NewRegistry()
	reg.Register("TestMod", func(id string) Module { return newTestMod(id, 0) })

	pb := NewPatchBayWithRegistry(reg)
	_ = pb.Add(newTestMod("Keep", 1))

	bad := PatchPreset{
		Version: 1,
		Modules: []ModuleSpec{
			{ID: "A", Type: "TestMod"},
			{ID: "B", Type: "TestMod"},
		},
		Connections: []Connection{
			{FromID: "A", FromPort: "out", ToID: "B", ToPort: "nonexistent"},
		},
	}
	if err := pb.LoadPreset(bad); err == nil {
		t.Fatal("LoadPreset accepted an invalid connection")
	}
	if _, ok := pb.Module("Keep"); !ok {
		t.Fatal("failed LoadPreset modified the existing patch")
	}
	if len(pb.Modules()) != 1 {
		t.Fatalf("modules after failed load = %d, want 1", len(pb.Modules()))
	}

	badType := PatchPreset{Version: 1, Modules: []ModuleSpec{{ID: "A", Type: "Unknown"}}}
	if err := pb.LoadPreset(badType); err == nil {
		t.Fatal("LoadPreset accepted unknown module type")
	}
	if _, ok := pb.Module("Keep"); !ok {
		t.Fatal("failed LoadPreset (bad type) modified the existing patch")
	}
}

func TestLoadJSONRejectsFutureVersion(t *testing.T) {
	if _, err := LoadJSON(strings.NewReader(`{"version":99,"modules":[]}`)); err == nil {
		t.Fatal("LoadJSON accepted future version")
	}
	if _, err := LoadJSON(strings.NewReader(`not json`)); err == nil {
		t.Fatal("LoadJSON accepted invalid JSON")
	}
}

func TestRegistryTypes(t *testing.T) {
	reg := NewRegistry()
	reg.Register("B", func(id string) Module { return newTestMod(id, 0) })
	reg.Register("A", func(id string) Module { return newTestMod(id, 0) })
	if !reg.Has("A") || reg.Has("C") {
		t.Fatal("Has returned wrong result")
	}
	if got := strings.Join(reg.SortedTypes(), ","); got != "A,B" {
		t.Fatalf("SortedTypes = %q, want A,B", got)
	}
	if _, err := reg.New("C", "x"); err == nil {
		t.Fatal("New succeeded for unknown type")
	}
}
