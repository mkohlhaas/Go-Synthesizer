package synth

import (
	"errors"
	"fmt"
	"sort"
	"sync"
	"testing"
)

// testMod is a configurable module used by the engine tests. Its output is
// value plus the sum of every port listed in sumPorts.
type testMod struct {
	id       string
	out      []float64
	ins      map[string]*InputPort
	ports    []string
	outs     []string
	log      *[]string
	value    float64
	sumPorts []string
	shape    string
	sig      SignalType
	hasSig   bool
}

func newTestMod(id string, value float64) *testMod {
	return &testMod{
		id:    id,
		out:   make([]float64, BlockSize),
		ins:   make(map[string]*InputPort),
		value: value,
	}
}

func (m *testMod) ID() string { return m.id }

func (m *testMod) Process(n int) {
	if m.log != nil {
		*m.log = append(*m.log, m.id)
	}
	for i := 0; i < n; i++ {
		v := m.value
		for _, in := range m.ins {
			v += in.Sum(i, 0)
		}
		m.out[i] = v
	}
}

func (m *testMod) GetOutput(port string) []float64 {
	if port == "out" {
		return m.out
	}
	return nil
}

func (m *testMod) InputPorts() []string {
	seen := make(map[string]bool)
	for _, p := range m.ports {
		seen[p] = true
	}
	for k := range m.ins {
		seen[k] = true
	}
	if len(seen) == 0 {
		seen["in"] = true
	}
	out := make([]string, 0, len(seen))
	for k := range seen {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

func (m *testMod) OutputPorts() []string {
	if len(m.outs) > 0 {
		return m.outs
	}
	return []string{"out"}
}

func (m *testMod) AddInput(port string, buf []float64) {
	p, ok := m.ins[port]
	if !ok {
		p = &InputPort{}
		m.ins[port] = p
	}
	p.AddCable(buf)
}

func (m *testMod) ClearInputs() {
	for _, p := range m.ins {
		p.Clear()
	}
}

func (m *testMod) ModuleType() string { return "TestMod" }

func (m *testMod) GetParams() map[string]any {
	return map[string]any{"value": m.value}
}

func (m *testMod) SetParams(p map[string]any) {
	if v, ok := p["value"].(float64); ok {
		m.value = v
	}
}

func (m *testMod) MermaidShape() string {
	if m.shape == "" {
		return "[\"%s\"]"
	}
	return m.shape
}

func (m *testMod) InputSignal(port string) (SignalType, bool) {
	if m.hasSig {
		return m.sig, true
	}
	return SignalAudio, false
}

func (m *testMod) OutputSignal(port string) (SignalType, bool) {
	if m.hasSig {
		return m.sig, true
	}
	return SignalAudio, false
}

func newTestBay(mods ...Module) *PatchBay {
	pb := NewPatchBayWithRegistry(NewRegistry())
	for _, m := range mods {
		if err := pb.Add(m); err != nil {
			panic(err)
		}
	}
	return pb
}

func TestInputPortSumming(t *testing.T) {
	a := make([]float64, BlockSize)
	b := make([]float64, BlockSize)
	for i := range a {
		a[i] = 1.5
		b[i] = 2.25
	}
	var p InputPort
	if got := p.Sum(0, 7.0); got != 7.0 {
		t.Fatalf("unpatched Sum = %v, want 7.0", got)
	}
	if p.IsPatched() || p.Cables() != 0 {
		t.Fatalf("unpatched port reports patched=%v cables=%d", p.IsPatched(), p.Cables())
	}
	p.AddCable(a)
	p.AddCable(b)
	if !p.IsPatched() || p.Cables() != 2 {
		t.Fatalf("patched port reports patched=%v cables=%d", p.IsPatched(), p.Cables())
	}
	if got := p.Sum(3, 7.0); got != 3.75 {
		t.Fatalf("patched Sum = %v, want 3.75", got)
	}
	p.Clear()
	if got := p.Sum(3, 7.0); got != 7.0 {
		t.Fatalf("cleared Sum = %v, want 7.0", got)
	}
}

func TestTopologicalOrder(t *testing.T) {
	var log []string
	a := newTestMod("A", 1)
	b := newTestMod("B", 0)
	c := newTestMod("C", 0)
	a.log, b.log, c.log = &log, &log, &log
	b.sumPorts = []string{"in"}
	c.sumPorts = []string{"in"}

	// Insert in reverse order to prove the schedule follows the cables.
	pb := newTestBay(c, b, a)
	if err := pb.Connect("A", "out", "B", "in"); err != nil {
		t.Fatal(err)
	}
	if err := pb.Connect("B", "out", "C", "in"); err != nil {
		t.Fatal(err)
	}
	if err := pb.Compile(); err != nil {
		t.Fatal(err)
	}
	pb.ProcessBlock(8)

	want := []string{"A", "B", "C"}
	if fmt.Sprint(log) != fmt.Sprint(want) {
		t.Fatalf("process order = %v, want %v", log, want)
	}
	if c.out[0] != 1 {
		t.Fatalf("C out = %v, want 1", c.out[0])
	}
}

func TestFeedbackEdgeDelayedByOneBlock(t *testing.T) {
	a := newTestMod("A", 1) // out = 1 + in
	a.sumPorts = []string{"in"}
	b := newTestMod("B", 0) // out = in
	b.sumPorts = []string{"in"}

	pb := newTestBay(a, b)
	if err := pb.Connect("A", "out", "B", "in"); err != nil {
		t.Fatal(err)
	}
	if err := pb.Connect("B", "out", "A", "in"); err != nil {
		t.Fatal(err)
	}
	if err := pb.Compile(); err != nil {
		t.Fatal(err)
	}
	flags := pb.FeedbackFlags()
	if len(flags) != 2 {
		t.Fatalf("feedback flags len = %d, want 2", len(flags))
	}
	fbCount := 0
	for _, f := range flags {
		if f {
			fbCount++
		}
	}
	if fbCount != 1 {
		t.Fatalf("feedback edges = %d, want exactly 1 (flags %v)", fbCount, flags)
	}

	pb.ProcessBlock(4)
	if a.out[0] != 1 || b.out[0] != 1 {
		t.Fatalf("block 1: a=%v b=%v, want 1,1", a.out[0], b.out[0])
	}
	pb.ProcessBlock(4)
	if a.out[0] != 2 || b.out[0] != 2 {
		t.Fatalf("block 2: a=%v b=%v, want 2,2", a.out[0], b.out[0])
	}
	pb.ProcessBlock(4)
	if a.out[0] != 3 {
		t.Fatalf("block 3: a=%v, want 3", a.out[0])
	}
}

func TestSelfLoopIsFeedback(t *testing.T) {
	a := newTestMod("A", 1)
	a.sumPorts = []string{"in"}
	pb := newTestBay(a)
	if err := pb.Connect("A", "out", "A", "in"); err != nil {
		t.Fatal(err)
	}
	if err := pb.Compile(); err != nil {
		t.Fatal(err)
	}
	flags := pb.FeedbackFlags()
	if len(flags) != 1 || !flags[0] {
		t.Fatalf("self loop flags = %v, want [true]", flags)
	}
	pb.ProcessBlock(4)
	if a.out[0] != 1 {
		t.Fatalf("block 1 out = %v, want 1", a.out[0])
	}
	pb.ProcessBlock(4)
	if a.out[0] != 2 {
		t.Fatalf("block 2 out = %v, want 2", a.out[0])
	}
}

func TestConnectValidation(t *testing.T) {
	a := newTestMod("A", 1)
	b := newTestMod("B", 0)
	pb := newTestBay(a, b)
	if err := pb.Connect("A", "out", "B", "in"); err != nil {
		t.Fatalf("valid connection rejected: %v", err)
	}
	if err := pb.Connect("A", "out", "B", "in"); err == nil {
		t.Fatal("duplicate connection accepted")
	}
	if err := pb.Connect("A", "nope", "B", "in"); err == nil {
		t.Fatal("invalid source port accepted")
	}
	if err := pb.Connect("A", "out", "B", "nope"); err == nil {
		t.Fatal("invalid target port accepted")
	}
	if err := pb.Connect("X", "out", "B", "in"); err == nil {
		t.Fatal("unknown module accepted")
	}
	if err := pb.DisconnectPorts("A", "out", "B", "in"); err != nil {
		t.Fatal(err)
	}
	if err := pb.DisconnectPorts("A", "out", "B", "in"); err == nil {
		t.Fatal("disconnecting absent cable succeeded")
	}
}

func TestRemoveRewiresGraph(t *testing.T) {
	a := newTestMod("A", 2)
	b := newTestMod("B", 0)
	b.sumPorts = []string{"in"}
	c := newTestMod("C", 0)
	c.sumPorts = []string{"in"}
	pb := newTestBay(a, b, c)
	_ = pb.Connect("A", "out", "B", "in")
	_ = pb.Connect("B", "out", "C", "in")

	if err := pb.Remove("B"); err != nil {
		t.Fatal(err)
	}
	if len(pb.Connections()) != 0 {
		t.Fatalf("connections after remove = %v, want none", pb.Connections())
	}
	if _, ok := pb.Module("B"); ok {
		t.Fatal("removed module still present")
	}
	pb.ProcessBlock(4)
	if c.out[0] != 0 {
		t.Fatalf("C out after removing B = %v, want 0", c.out[0])
	}
	if err := pb.Remove("B"); err == nil {
		t.Fatal("removing absent module succeeded")
	}
}

func TestSpawnAndPositions(t *testing.T) {
	reg := NewRegistry()
	reg.Register("TestMod", func(id string) Module { return newTestMod(id, 5) })
	pb := NewPatchBayWithRegistry(reg)

	m1, err := pb.Spawn("TestMod", "", 10, 20)
	if err != nil {
		t.Fatal(err)
	}
	if m1.ID() != "TestMod_1" {
		t.Fatalf("auto id = %q, want TestMod_1", m1.ID())
	}
	x, y, ok := pb.Position(m1.ID())
	if !ok || x != 10 || y != 20 {
		t.Fatalf("position = (%v,%v,%v), want (10,20,true)", x, y, ok)
	}
	m2, err := pb.Spawn("TestMod", "", 30, 40)
	if err != nil {
		t.Fatal(err)
	}
	if m2.ID() != "TestMod_2" {
		t.Fatalf("second auto id = %q, want TestMod_2", m2.ID())
	}
	if _, err := pb.Spawn("Nope", "", 0, 0); err == nil {
		t.Fatal("spawning unknown type succeeded")
	}
	if err := pb.SetPosition(m1.ID(), 99, 100); err != nil {
		t.Fatal(err)
	}
	if x, y, _ := pb.Position(m1.ID()); x != 99 || y != 100 {
		t.Fatalf("updated position = (%v,%v), want (99,100)", x, y)
	}
	rev := pb.Revision()
	if err := pb.SetPosition(m1.ID(), 99, 100); err != nil {
		t.Fatal(err)
	}
	if pb.Revision() != rev {
		t.Fatal("no-op SetPosition bumped revision")
	}
}

func TestBatchPatchRollback(t *testing.T) {
	a := newTestMod("A", 1)
	b := newTestMod("B", 0)
	pb := newTestBay(a, b)
	before := pb.Revision()

	err := pb.BatchPatch(func(e *PatchEditor) error {
		if err := e.Connect("A", "out", "B", "in"); err != nil {
			return err
		}
		return errors.New("abort")
	})
	if err == nil {
		t.Fatal("BatchPatch returned nil error on abort")
	}
	if len(pb.Connections()) != 0 {
		t.Fatalf("connections not rolled back: %v", pb.Connections())
	}
	if pb.Revision() <= before {
		t.Fatal("rollback did not bump revision")
	}

	if err := pb.BatchPatch(func(e *PatchEditor) error {
		return e.Connect("A", "out", "B", "in")
	}); err != nil {
		t.Fatal(err)
	}
	if len(pb.Connections()) != 1 {
		t.Fatalf("connections = %v, want 1", pb.Connections())
	}
	pb.ProcessBlock(4)
	if b.out[0] != 1 {
		t.Fatalf("B out = %v, want 1", b.out[0])
	}
}

func TestConcurrentProcessAndBatchPatch(t *testing.T) {
	a := newTestMod("A", 1)
	b := newTestMod("B", 0)
	b.sumPorts = []string{"in"}
	pb := newTestBay(a, b)
	_ = pb.Connect("A", "out", "B", "in")
	_ = pb.Compile()

	var wg sync.WaitGroup
	stop := make(chan struct{})
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
				pb.ProcessBlock(BlockSize)
			}
		}
	}()

	for i := 0; i < 200; i++ {
		err := pb.BatchPatch(func(e *PatchEditor) error {
			if i%2 == 0 {
				return e.Disconnect(Connection{FromID: "A", FromPort: "out", ToID: "B", ToPort: "in"})
			}
			return e.Connect("A", "out", "B", "in")
		})
		if err != nil {
			t.Fatalf("batch %d: %v", i, err)
		}
	}
	close(stop)
	wg.Wait()
}

func TestBatchPatchAddRemove(t *testing.T) {
	pb := newTestBay()
	err := pb.BatchPatch(func(e *PatchEditor) error {
		m := newTestMod("X", 3)
		if err := e.Add(m); err != nil {
			return err
		}
		_, err := e.Spawn("TestMod", "", 0, 0)
		return err
	})
	if err == nil {
		t.Fatal("expected Spawn to fail in registry without TestMod")
	}
	if _, ok := pb.Module("X"); ok {
		t.Fatal("module X not rolled back")
	}
}

func TestGroupMembership(t *testing.T) {
	a := newTestMod("A", 1)
	b := newTestMod("B", 2)
	pb := NewPatchBayWithRegistry(NewRegistry())
	if err := pb.AddToGroup("G1", a); err != nil {
		t.Fatal(err)
	}
	if err := pb.Add(b); err != nil {
		t.Fatal(err)
	}
	groups := pb.Groups()
	if len(groups) != 1 || groups[0].Name != "G1" || fmt.Sprint(groups[0].Modules) != "[A]" {
		t.Fatalf("groups = %+v", groups)
	}
	if err := pb.SetGroup("B", "G1"); err != nil {
		t.Fatal(err)
	}
	groups = pb.Groups()
	if len(groups[0].Modules) != 2 {
		t.Fatalf("group modules = %v, want 2", groups[0].Modules)
	}
	if err := pb.SetGroup("missing", "G1"); err == nil {
		t.Fatal("SetGroup on missing module succeeded")
	}
}
