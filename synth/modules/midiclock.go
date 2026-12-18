package modules

import (
	"sync"
	"sync/atomic"
	"time"

	"github.com/schmidh/go-synthesizer/synth"
)

// MIDIClockModule bridges MIDI real-time clock messages (0xF8, 24 PPQN) into
// the modular rack. Its "pulse" output emits a gate for every 16th note
// (every 6 MIDI clock ticks) so it can drive EuclideanSeq or ClockDivMult
// from Strudel's tempo. It also measures and smooths the incoming BPM so
// delays can sync to the external clock.
type MIDIClockModule struct {
	id      string
	bpm     *synth.Knob
	running atomic.Bool

	tickQueue   atomic.Int32
	tickCounter atomic.Int64

	// Audio-thread state.
	pulseSamplesLeft int
	pulseOut         []float64

	// MIDI-goroutine state.
	mu           sync.Mutex
	lastTickTime time.Time
	smoothedBPM  float64
}

// NewMIDIClockModule creates a clock module starting at initialBPM.
func NewMIDIClockModule(id string, initialBPM float64) *MIDIClockModule {
	m := &MIDIClockModule{
		id:          id,
		bpm:         synth.NewKnob(initialBPM, 20.0, 300.0),
		smoothedBPM: initialBPM,
		pulseOut:    make([]float64, BlockSize),
	}
	m.running.Store(true)
	return m
}

func (m *MIDIClockModule) ID() string                      { return m.id }
func (m *MIDIClockModule) GetOutput(port string) []float64 { return m.pulseOut }
func (m *MIDIClockModule) InputPorts() []string            { return nil }
func (m *MIDIClockModule) OutputPorts() []string           { return []string{"pulse"} }

func (m *MIDIClockModule) ModuleType() string   { return "MIDIClockModule" }
func (m *MIDIClockModule) MermaidShape() string { return "{{%s}}" }

func (m *MIDIClockModule) GetParams() map[string]any {
	return map[string]any{"bpm": m.bpm.Get()}
}

func (m *MIDIClockModule) SetParams(p map[string]any) {
	bpm := paramFloat(p, "bpm", m.bpm.Get())
	m.bpm.Set(bpm)
	m.mu.Lock()
	m.smoothedBPM = m.bpm.Get()
	m.mu.Unlock()
}

func (m *MIDIClockModule) ParamRange(key string) (float64, float64, bool) {
	return rangeOf(m.bpm, key, "bpm")
}

func (m *MIDIClockModule) OutputSignal(port string) (synth.SignalType, bool) {
	if port == "pulse" {
		return synth.SignalGate, true
	}
	return synth.SignalGate, false
}

// GetBPM returns the smoothed tempo measured from incoming clock ticks.
func (m *MIDIClockModule) GetBPM() float64 { return m.bpm.Get() }

// OnMIDITick records one 24-PPQN clock tick (MIDI 0xF8) from any goroutine.
func (m *MIDIClockModule) OnMIDITick() {
	now := time.Now()
	m.mu.Lock()
	if !m.lastTickTime.IsZero() {
		dt := now.Sub(m.lastTickTime).Seconds()
		// Ignore pauses and impossibly fast bursts (MIDI jitter).
		if dt > 0.002 && dt < 0.5 {
			instantBPM := 60.0 / (dt * 24.0)
			m.smoothedBPM += 0.15 * (instantBPM - m.smoothedBPM)
			m.bpm.Set(m.smoothedBPM)
		}
	}
	m.lastTickTime = now
	m.mu.Unlock()
	m.tickQueue.Add(1)
}

// OnMIDIStart resets the 16th-note phase on MIDI Start (0xFA).
func (m *MIDIClockModule) OnMIDIStart() {
	m.tickCounter.Store(0)
	m.tickQueue.Store(0)
	m.running.Store(true)
}

// OnMIDIStop halts pulse generation on MIDI Stop (0xFC).
func (m *MIDIClockModule) OnMIDIStop() {
	m.running.Store(false)
}

func (m *MIDIClockModule) Process(numSamples int) {
	pending := int(m.tickQueue.Swap(0))
	if !m.running.Load() {
		pending = 0
		m.pulseSamplesLeft = 0
	}
	if pending > 0 {
		bpm := m.bpm.Get()
		if bpm <= 0 {
			bpm = 120
		}
		sixteenthSamples := int((60.0 / bpm / 4.0) * float64(synth.SampleRate))
		for t := 0; t < pending; t++ {
			if int(m.tickCounter.Load())%6 == 0 {
				m.pulseSamplesLeft = sixteenthSamples / 2
			}
			m.tickCounter.Add(1)
		}
	}
	for i := 0; i < numSamples; i++ {
		if m.pulseSamplesLeft > 0 {
			m.pulseOut[i] = 1.0
			m.pulseSamplesLeft--
		} else {
			m.pulseOut[i] = 0.0
		}
	}
}
