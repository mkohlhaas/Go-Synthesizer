package modules

import (
	"github.com/schmidh/go-synthesizer/synth"
)

type adsrStage int

const (
	stageIdle adsrStage = iota
	stageAttack
	stageDecay
	stageSustain
	stageRelease
)

// ADSR is a gate-driven attack/decay/sustain/release envelope generator.
// Retriggering during the release phase restarts the attack from the current
// level, avoiding clicks.
type ADSR struct {
	id      string
	attack  *synth.Knob
	decay   *synth.Knob
	sustain *synth.Knob
	release *synth.Knob

	stage adsrStage
	level float64

	gateIn synth.InputPort
	outBuf []float64
}

// NewADSR creates an envelope generator with times in seconds and sustain in
// [0, 1].
func NewADSR(id string, a, d, s, r float64) *ADSR {
	return &ADSR{
		id:      id,
		attack:  synth.NewKnob(a, 0.0005, 10.0),
		decay:   synth.NewKnob(d, 0.0005, 10.0),
		sustain: synth.NewKnob(s, 0.0, 1.0),
		release: synth.NewKnob(r, 0.0005, 15.0),
		outBuf:  make([]float64, BlockSize),
	}
}

func (e *ADSR) ID() string                      { return e.id }
func (e *ADSR) GetOutput(port string) []float64 { return e.outBuf }

func (e *ADSR) InputPorts() []string  { return []string{"gate"} }
func (e *ADSR) OutputPorts() []string { return []string{"out"} }

func (e *ADSR) AddInput(port string, buf []float64) {
	if port == "gate" || port == "trig" || port == "trigger" || port == "in" {
		e.gateIn.AddCable(buf)
	}
}

func (e *ADSR) ClearInputs() { e.gateIn.Clear() }

func (e *ADSR) ModuleType() string   { return "ADSR" }
func (e *ADSR) MermaidShape() string { return "([%s])" }

func (e *ADSR) GetParams() map[string]any {
	return map[string]any{
		"attack":  e.attack.Get(),
		"decay":   e.decay.Get(),
		"sustain": e.sustain.Get(),
		"release": e.release.Get(),
	}
}

func (e *ADSR) SetParams(p map[string]any) {
	e.attack.Set(paramFloat(p, "attack", e.attack.Get()))
	e.decay.Set(paramFloat(p, "decay", e.decay.Get()))
	e.sustain.Set(paramFloat(p, "sustain", e.sustain.Get()))
	e.release.Set(paramFloat(p, "release", e.release.Get()))
}

func (e *ADSR) ParamRange(key string) (float64, float64, bool) {
	switch key {
	case "attack":
		return rangeOf(e.attack, key, "attack")
	case "decay":
		return rangeOf(e.decay, key, "decay")
	case "sustain":
		return rangeOf(e.sustain, key, "sustain")
	case "release":
		return rangeOf(e.release, key, "release")
	}
	return 0, 0, false
}

func (e *ADSR) InputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalGate, true
}

func (e *ADSR) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalCV, true
}

func (e *ADSR) Process(numSamples int) {
	a := e.attack.Get()
	d := e.decay.Get()
	s := e.sustain.Get()
	r := e.release.Get()

	attackInc := 1.0 / (a * SampleRate)
	decayInc := 0.0
	if s < 1.0 {
		decayInc = (1.0 - s) / (d * SampleRate)
	}
	releaseInc := 1.0 / (r * SampleRate)

	for i := 0; i < numSamples; i++ {
		gate := e.gateIn.Sum(i, 0.0) > 0.5

		if gate {
			if e.stage == stageIdle || e.stage == stageRelease {
				e.stage = stageAttack
			}
		} else if e.stage != stageIdle && e.stage != stageRelease {
			e.stage = stageRelease
		}

		switch e.stage {
		case stageAttack:
			e.level += attackInc
			if e.level >= 1.0 {
				e.level = 1.0
				e.stage = stageDecay
			}
		case stageDecay:
			if s >= 1.0 {
				e.level = 1.0
				e.stage = stageSustain
			} else {
				e.level -= decayInc
				if e.level <= s {
					e.level = s
					e.stage = stageSustain
				}
			}
		case stageSustain:
			e.level = s
		case stageRelease:
			e.level -= releaseInc
			if e.level <= 0 {
				e.level = 0
				e.stage = stageIdle
			}
		}
		e.outBuf[i] = e.level
	}
}

// VCA is a voltage-controlled amplifier. The cv jack defaults to 1.0 when
// unpatched, so a bare VCA simply passes its input through at the gain knob.
type VCA struct {
	id     string
	gain   *synth.Knob
	inPort synth.InputPort
	cvIn   synth.InputPort
	outBuf []float64
}

// NewVCA creates a VCA with unity gain.
func NewVCA(id string) *VCA {
	return &VCA{
		id:     id,
		gain:   synth.NewKnob(1.0, 0.0, 2.0),
		outBuf: make([]float64, BlockSize),
	}
}

func (v *VCA) ID() string                      { return v.id }
func (v *VCA) GetOutput(port string) []float64 { return v.outBuf }

func (v *VCA) InputPorts() []string  { return []string{"in", "cv"} }
func (v *VCA) OutputPorts() []string { return []string{"out"} }

func (v *VCA) AddInput(port string, buf []float64) {
	switch port {
	case "in", "audio":
		v.inPort.AddCable(buf)
	case "cv", "gain":
		v.cvIn.AddCable(buf)
	}
}

func (v *VCA) ClearInputs() {
	v.inPort.Clear()
	v.cvIn.Clear()
}

func (v *VCA) ModuleType() string   { return "VCA" }
func (v *VCA) MermaidShape() string { return "(%s)" }

func (v *VCA) GetParams() map[string]any { return map[string]any{"gain": v.gain.Get()} }
func (v *VCA) SetParams(p map[string]any) {
	v.gain.Set(paramFloat(p, "gain", v.gain.Get()))
}
func (v *VCA) ParamRange(key string) (float64, float64, bool) {
	return rangeOf(v.gain, key, "gain")
}
func (v *VCA) SetGain(g float64) { v.gain.Set(g) }

func (v *VCA) InputSignal(port string) (synth.SignalType, bool) {
	switch port {
	case "cv":
		return synth.SignalCV, true
	case "in":
		return synth.SignalAudio, true
	}
	return synth.SignalAudio, false
}

func (v *VCA) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalAudio, true
}

func (v *VCA) Process(numSamples int) {
	gain := v.gain.Get()
	for i := 0; i < numSamples; i++ {
		in := v.inPort.Sum(i, 0.0)
		cv := v.cvIn.Sum(i, 1.0)
		v.outBuf[i] = in * cv * gain
	}
}
