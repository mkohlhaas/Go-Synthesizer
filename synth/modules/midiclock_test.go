package modules

import (
	"testing"
	"time"

	"github.com/schmidh/go-synthesizer/synth"
)

func TestMIDIClockPulseAndTransport(t *testing.T) {
	clk := NewMIDIClockModule("Clk", 120)
	if clk.ModuleType() != "MIDIClockModule" || clk.ID() != "Clk" {
		t.Fatalf("type/id = %q/%q", clk.ModuleType(), clk.ID())
	}
	if outs := clk.OutputPorts(); len(outs) != 1 || outs[0] != "pulse" {
		t.Fatalf("outputs = %v", outs)
	}
	if sig, ok := clk.OutputSignal("pulse"); !ok || sig != synth.SignalGate {
		t.Errorf("pulse signal = %v, %v; want gate", sig, ok)
	}

	// Six 24-PPQN ticks = one 16th note; the first tick fires a gate pulse.
	for i := 0; i < 6; i++ {
		clk.OnMIDITick()
	}
	clk.Process(BlockSize)
	out := clk.GetOutput("pulse")
	if out[0] != 1.0 {
		t.Fatalf("pulse[0] = %v, want 1", out[0])
	}
	// Half of a 16th at 120 BPM = 0.125s * 44100 / 2 = 2756 samples, so the
	// whole 64-sample block stays high.
	if out[BlockSize-1] != 1.0 {
		t.Errorf("pulse[%d] = %v, want 1", BlockSize-1, out[BlockSize-1])
	}

	// Stop zeroes output and suppresses queued ticks.
	clk.OnMIDIStop()
	clk.OnMIDITick()
	clk.Process(BlockSize)
	for i := 0; i < BlockSize; i++ {
		if out[i] != 0 {
			t.Fatalf("pulse[%d] = %v after stop, want 0", i, out[i])
		}
	}
	clk.OnMIDIStart()
	clk.OnMIDITick()
	clk.Process(BlockSize)
	if out[0] != 1.0 {
		t.Errorf("pulse[0] = %v after start+tick, want 1", out[0])
	}
}

func TestMIDIClockBPMEstimate(t *testing.T) {
	clk := NewMIDIClockModule("Clk", 90)
	// Simulate a 120 BPM clock: 24 PPQN -> 20.833ms between ticks.
	clk.mu.Lock()
	clk.lastTickTime = time.Now().Add(-20 * time.Millisecond)
	clk.mu.Unlock()
	clk.OnMIDITick()
	got := clk.GetBPM()
	// Instant BPM for 20ms ticks is 125; EMA from 90 moves part way there.
	if got <= 90 || got >= 125.1 {
		t.Errorf("smoothed BPM = %v, want between 90 and 125", got)
	}
	if _, _, ok := clk.ParamRange("bpm"); !ok {
		t.Error("bpm ParamRange missing")
	}
	clk.SetParams(map[string]any{"bpm": 140.0})
	if clk.GetBPM() != 140 {
		t.Errorf("GetBPM after SetParams = %v, want 140", clk.GetBPM())
	}
}

func TestDelaySyncToBPM(t *testing.T) {
	d := NewStereoPingPongDelay("Delay", 0.3, 0.4, 0.3)
	d.SyncToBPM(120, 0.75)
	got := d.GetParams()["time"].(float64)
	if got < 0.374 || got > 0.376 {
		t.Errorf("delay time = %v, want 0.375 (dotted 8th at 120 BPM)", got)
	}
	d.SyncToBPM(0, 0.5)
	if d.GetParams()["time"].(float64) != got {
		t.Error("SyncToBPM with bpm=0 changed delay time")
	}
}
