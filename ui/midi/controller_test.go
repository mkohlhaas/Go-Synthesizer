package midi

import (
	"math"
	"sync"
	"testing"

	gomidi "gitlab.com/gomidi/midi/v2"

	"github.com/schmidh/go-synthesizer/synth"
	_ "github.com/schmidh/go-synthesizer/synth/modules"
	"github.com/schmidh/go-synthesizer/synth/patches"
)

type fakeNotes struct {
	mu  sync.Mutex
	on  []float64
	off []float64
}

func (f *fakeNotes) NoteOn(v float64)  { f.mu.Lock(); f.on = append(f.on, v); f.mu.Unlock() }
func (f *fakeNotes) NoteOff(v float64) { f.mu.Lock(); f.off = append(f.off, v); f.mu.Unlock() }

type fakeClock struct {
	mu                   sync.Mutex
	ticks, starts, stops int
}

func (f *fakeClock) OnMIDITick()  { f.mu.Lock(); f.ticks++; f.mu.Unlock() }
func (f *fakeClock) OnMIDIStart() { f.mu.Lock(); f.starts++; f.mu.Unlock() }
func (f *fakeClock) OnMIDIStop()  { f.mu.Lock(); f.stops++; f.mu.Unlock() }

func hasConn(pb *synth.PatchBay, fromID, fromPort, toID, toPort string) bool {
	for _, c := range pb.Connections() {
		if c.FromID == fromID && c.FromPort == fromPort && c.ToID == toID && c.ToPort == toPort {
			return true
		}
	}
	return false
}

func TestCCBindingsAndSceneDedupe(t *testing.T) {
	ctrl := NewController(nil)
	var got float64
	ctrl.BindCC(74, "cutoff", 60, 6000, true, func(v float64) { got = v })
	ctrl.HandleCC(74, 0)
	if math.Abs(got-60) > 1e-9 {
		t.Errorf("cc 0 -> %v, want 60", got)
	}
	ctrl.HandleCC(74, 127)
	if math.Abs(got-6000) > 1e-9 {
		t.Errorf("cc 127 -> %v, want 6000", got)
	}
	ctrl.HandleCC(74, 64)
	want := 60 * math.Pow(6000.0/60.0, 64.0/127.0)
	if math.Abs(got-want) > 1e-6 {
		t.Errorf("cc 64 -> %v, want %v", got, want)
	}

	ctrl.BindCC(71, "res", 0, 1, false, func(v float64) { got = v })
	ctrl.HandleCC(71, 127)
	if math.Abs(got-1) > 1e-9 {
		t.Errorf("linear cc 127 -> %v, want 1", got)
	}

	calls := 0
	var last uint8
	ctrl.BindScene(102, "scene", func(val uint8) {
		calls++
		last = val
	})
	ctrl.HandleCC(102, 1)
	ctrl.HandleCC(102, 1)
	ctrl.HandleCC(102, 1)
	if calls != 1 || last != 1 {
		t.Fatalf("dedupe failed: calls=%d last=%d", calls, last)
	}
	ctrl.HandleCC(102, 2)
	if calls != 2 || last != 2 {
		t.Fatalf("scene change failed: calls=%d last=%d", calls, last)
	}
	ctrl.HandleCC(102, 1)
	if calls != 3 || last != 1 {
		t.Fatalf("scene change back failed: calls=%d last=%d", calls, last)
	}
	// Scene takes priority over a CC binding on the same number.
	ctrl.BindCC(102, "shadowed", 0, 1, false, func(float64) { t.Error("binding called for scene CC") })
	ctrl.HandleCC(102, 0)
}

func TestNotesAndRawParsing(t *testing.T) {
	notes := &fakeNotes{}
	ctrl := NewController(notes)
	ctrl.HandleRawBytes([]byte{0x90, 69, 100})              // A4 note on
	ctrl.HandleRawBytes([]byte{0x90, 81, 0})                // note on vel 0 = note off
	ctrl.HandleRawBytes([]byte{0x80, 69, 0})                // explicit note off
	ctrl.HandleRawBytes([]byte{0x90, 57, 64, 0x90, 45, 64}) // two notes in one chunk
	if len(notes.on) != 3 {
		t.Fatalf("note ons = %v, want 3", notes.on)
	}
	if math.Abs(notes.on[0]) > 1e-9 || math.Abs(notes.on[1]+1.0) > 1e-9 || math.Abs(notes.on[2]+2.0) > 1e-9 {
		t.Errorf("vocts = %v, want [0 -1 -2]", notes.on)
	}
	if len(notes.off) != 2 || math.Abs(notes.off[0]-1.0) > 1e-9 || math.Abs(notes.off[1]) > 1e-9 {
		t.Errorf("note offs = %v, want [1 0]", notes.off)
	}

	ctrl.HandleMessage(gomidi.Message{0x90, 69, 100})
	if len(notes.on) != 4 {
		t.Errorf("HandleMessage note on not dispatched")
	}
	ctrl.HandleMessage(gomidi.Message{0xB0, 74, 64})
}

func TestClockMessages(t *testing.T) {
	clk := &fakeClock{}
	ctrl := NewController(nil)
	ctrl.SetClockModule(clk)
	ctrl.HandleRawBytes([]byte{0xF8, 0xF8, 0xFA, 0xFC})
	if clk.ticks != 2 || clk.starts != 1 || clk.stops != 1 {
		t.Fatalf("clock counts = %+v, want 2/1/1", clk)
	}
	ctrl.HandleMessage(gomidi.Message{0xF8})
	ctrl.HandleMessage(gomidi.Message{0xFA})
	ctrl.HandleMessage(gomidi.Message{0xFC})
	if clk.ticks != 3 || clk.starts != 2 || clk.stops != 2 {
		t.Fatalf("HandleMessage clock counts = %+v, want 3/2/2", clk)
	}
}

func TestPatchDefaultsAcid(t *testing.T) {
	pb, _, err := patches.Build("acid")
	if err != nil {
		t.Fatal(err)
	}
	ctrl := NewController(nil)
	BindPatchDefaults(pb, ctrl)

	ctrl.HandleCC(74, 127)
	vcf, _ := pb.Module("VCF_1")
	_, hi, _ := vcf.(synth.ParamRanger).ParamRange("cutoff")
	if got := vcf.(synth.StatefulModule).GetParams()["cutoff"].(float64); math.Abs(got-hi) > 1e-6 {
		t.Errorf("cutoff after CC74=127: %v, want filter max %v", got, hi)
	}
	ctrl.HandleCC(71, 127)
	if got := vcf.(synth.StatefulModule).GetParams()["resonance"].(float64); math.Abs(got-0.92) > 1e-9 {
		t.Errorf("resonance after CC71=127: %v, want 0.92", got)
	}
	ctrl.HandleCC(1, 127)
	folder, _ := pb.Module("Drive_1")
	if got := folder.(synth.StatefulModule).GetParams()["drive"].(float64); math.Abs(got-7) > 1e-9 {
		t.Errorf("drive after CC1=127: %v, want 7", got)
	}
	ctrl.HandleCC(7, 0)
	out, _ := pb.Module("Speakers")
	if got := out.(synth.StatefulModule).GetParams()["gain"].(float64); math.Abs(got) > 1e-9 {
		t.Errorf("gain after CC7=0: %v, want 0", got)
	}

	// Scene 102: 0 = saw, 1 = pulse, 2 = tri->folder.
	ctrl.HandleCC(102, 1)
	if !hasConn(pb, "VCO_1", "pulse", "VCF_1", "in") || hasConn(pb, "VCO_1", "saw", "VCF_1", "in") {
		t.Fatal("CC102=1 did not switch to pulse routing")
	}
	ctrl.HandleCC(102, 2)
	if !hasConn(pb, "VCO_1", "tri", "Drive_1", "in") || !hasConn(pb, "Drive_1", "fold", "VCF_1", "in") {
		t.Fatal("CC102=2 did not route tri through wavefolder")
	}
	if hasConn(pb, "VCO_1", "pulse", "VCF_1", "in") {
		t.Fatal("pulse cable left after CC102=2")
	}
	ctrl.HandleCC(102, 0)
	if !hasConn(pb, "VCO_1", "saw", "VCF_1", "in") {
		t.Fatal("CC102=0 did not restore saw routing")
	}

	// Scene 103: 0 bypasses delay, 1 restores it.
	ctrl.HandleCC(103, 0)
	if hasConn(pb, "VCA_1", "out", "Delay_1", "mono") {
		t.Fatal("delay still fed after CC103=0")
	}
	if !hasConn(pb, "VCA_1", "out", "Reverb_1", "left") {
		t.Fatal("bypass routing missing")
	}
	ctrl.HandleCC(103, 1)
	if !hasConn(pb, "VCA_1", "out", "Delay_1", "mono") || !hasConn(pb, "Delay_1", "left", "Reverb_1", "left") {
		t.Fatal("delay routing not restored after CC103=1")
	}
}

func TestWaveformScenePadPairsVoices(t *testing.T) {
	pb, _, err := patches.Build("pad")
	if err != nil {
		t.Fatal(err)
	}
	ctrl := NewController(nil)
	BindWaveformScene(pb, ctrl, 102)
	ctrl.HandleCC(102, 1)
	for i := 1; i <= 4; i++ {
		vco := "VCO_" + string(rune('0'+i))
		vcf := "VCF_" + string(rune('0'+i))
		if !hasConn(pb, vco, "pulse", vcf, "in") {
			t.Errorf("%s pulse not routed to %s", vco, vcf)
		}
		if hasConn(pb, vco, "saw", vcf, "in") {
			t.Errorf("%s saw still routed to %s", vco, vcf)
		}
	}
	ctrl.HandleCC(102, 2)
	for i := 1; i <= 4; i++ {
		vco := "VCO_" + string(rune('0'+i))
		vcf := "VCF_" + string(rune('0'+i))
		if !hasConn(pb, vco, "tri", vcf, "in") {
			t.Errorf("%s tri not routed to %s (no folder in pad)", vco, vcf)
		}
	}
}
