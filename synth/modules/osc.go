package modules

import (
	"math"

	"github.com/schmidh/go-synthesizer/synth"
)

// polyBlep computes the 2-sample polynomial band-limited step correction.
// t is the normalised phase in [0, 1) and dt is the phase increment.
func polyBlep(t, dt float64) float64 {
	if dt <= 0 {
		return 0
	}
	if t < dt {
		t /= dt
		return t + t - t*t - 1.0
	}
	if t > 1.0-dt {
		t = (t - 1.0) / dt
		return t*t + t + t + 1.0
	}
	return 0.0
}

// PolyBLEPOsc is an anti-aliased oscillator producing saw, pulse and triangle
// simultaneously. Pitch is controlled by 1V/Oct (voct) and linear FM (fm);
// pulse width can be modulated through pwm.
type PolyBLEPOsc struct {
	id         string
	baseFreq   *synth.Knob
	pulseWidth *synth.Knob
	phase      float64
	triState   float64

	voctIn synth.InputPort
	fmIn   synth.InputPort
	pwmIn  synth.InputPort

	sawOut   []float64
	pulseOut []float64
	triOut   []float64
}

// NewPolyBLEPOsc creates an oscillator whose 0V pitch is baseFreq.
func NewPolyBLEPOsc(id string, baseFreq float64) *PolyBLEPOsc {
	return &PolyBLEPOsc{
		id:         id,
		baseFreq:   synth.NewKnob(baseFreq, 0.1, 20000),
		pulseWidth: synth.NewKnob(0.5, 0.05, 0.95),
		sawOut:     make([]float64, BlockSize),
		pulseOut:   make([]float64, BlockSize),
		triOut:     make([]float64, BlockSize),
	}
}

func (o *PolyBLEPOsc) ID() string { return o.id }

func (o *PolyBLEPOsc) GetOutput(port string) []float64 {
	switch port {
	case "pulse", "square":
		return o.pulseOut
	case "tri", "triangle":
		return o.triOut
	case "saw", "out":
		return o.sawOut
	}
	return nil
}

func (o *PolyBLEPOsc) InputPorts() []string  { return []string{"voct", "fm", "pwm"} }
func (o *PolyBLEPOsc) OutputPorts() []string { return []string{"saw", "pulse", "tri"} }

func (o *PolyBLEPOsc) AddInput(port string, buf []float64) {
	switch port {
	case "voct", "v/oct", "pitch":
		o.voctIn.AddCable(buf)
	case "fm":
		o.fmIn.AddCable(buf)
	case "pwm", "pw":
		o.pwmIn.AddCable(buf)
	}
}

func (o *PolyBLEPOsc) ClearInputs() {
	o.voctIn.Clear()
	o.fmIn.Clear()
	o.pwmIn.Clear()
}

func (o *PolyBLEPOsc) ModuleType() string   { return "PolyBLEPOsc" }
func (o *PolyBLEPOsc) MermaidShape() string { return "{{%s}}" }

func (o *PolyBLEPOsc) GetParams() map[string]any {
	return map[string]any{
		"baseFreq":   o.baseFreq.Get(),
		"pulseWidth": o.pulseWidth.Get(),
	}
}

func (o *PolyBLEPOsc) SetParams(p map[string]any) {
	o.baseFreq.Set(paramFloat(p, "baseFreq", o.baseFreq.Get()))
	o.pulseWidth.Set(paramFloat(p, "pulseWidth", o.pulseWidth.Get()))
}

func (o *PolyBLEPOsc) ParamRange(key string) (float64, float64, bool) {
	if lo, hi, ok := rangeOf(o.baseFreq, key, "baseFreq"); ok {
		return lo, hi, true
	}
	return rangeOf(o.pulseWidth, key, "pulseWidth")
}

func (o *PolyBLEPOsc) SetBaseFreq(hz float64)   { o.baseFreq.Set(hz) }
func (o *PolyBLEPOsc) SetPulseWidth(pw float64) { o.pulseWidth.Set(pw) }

func (o *PolyBLEPOsc) InputSignal(port string) (synth.SignalType, bool) {
	switch port {
	case "voct", "fm", "pwm":
		return synth.SignalCV, true
	}
	return synth.SignalAudio, false
}

func (o *PolyBLEPOsc) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalAudio, true
}

func (o *PolyBLEPOsc) Process(numSamples int) {
	base := o.baseFreq.Get()
	pwBase := o.pulseWidth.Get()
	maxFreq := SampleRate * 0.45

	for i := 0; i < numSamples; i++ {
		voct := o.voctIn.Sum(i, 0.0)
		fm := o.fmIn.Sum(i, 0.0) * 100.0
		freq := base*math.Pow(2.0, voct) + fm
		if freq > maxFreq {
			freq = maxFreq
		} else if freq < 0.1 {
			freq = 0.1
		}
		dt := freq / SampleRate

		// Sawtooth.
		naiveSaw := 2.0*o.phase - 1.0
		o.sawOut[i] = naiveSaw - polyBlep(o.phase, dt)

		// Pulse with PWM.
		pw := clamp(pwBase+o.pwmIn.Sum(i, 0.0)*0.4, 0.05, 0.95)
		naivePulse := -1.0
		if o.phase < pw {
			naivePulse = 1.0
		}
		pulse := naivePulse + polyBlep(o.phase, dt)
		shifted := o.phase - pw
		if shifted < 0 {
			shifted += 1.0
		}
		pulse -= polyBlep(shifted, dt)
		o.pulseOut[i] = pulse

		// Triangle from leaky integration of the band-limited pulse.
		o.triState = dt*pulse + (1.0-dt)*o.triState
		o.triOut[i] = o.triState * 3.8

		o.phase += dt
		if o.phase >= 1.0 {
			o.phase -= math.Floor(o.phase)
		}
	}
}

// SineOsc is a sine oscillator / LFO with 1V/Oct and linear FM inputs.
type SineOsc struct {
	id    string
	freq  *synth.Knob
	amp   *synth.Knob
	phase float64

	voctIn synth.InputPort
	fmIn   synth.InputPort
	outBuf []float64
}

// NewSineOsc creates a sine oscillator at freq Hz.
func NewSineOsc(id string, freq float64) *SineOsc {
	return &SineOsc{
		id:     id,
		freq:   synth.NewKnob(freq, 0.01, 20000),
		amp:    synth.NewKnob(1.0, 0.0, 1.0),
		outBuf: make([]float64, BlockSize),
	}
}

func (s *SineOsc) ID() string                      { return s.id }
func (s *SineOsc) GetOutput(port string) []float64 { return s.outBuf }

func (s *SineOsc) InputPorts() []string  { return []string{"voct", "fm"} }
func (s *SineOsc) OutputPorts() []string { return []string{"out"} }

func (s *SineOsc) AddInput(port string, buf []float64) {
	switch port {
	case "voct", "v/oct", "pitch":
		s.voctIn.AddCable(buf)
	case "fm":
		s.fmIn.AddCable(buf)
	}
}

func (s *SineOsc) ClearInputs() {
	s.voctIn.Clear()
	s.fmIn.Clear()
}

func (s *SineOsc) ModuleType() string   { return "SineOsc" }
func (s *SineOsc) MermaidShape() string { return "{{%s}}" }

func (s *SineOsc) GetParams() map[string]any {
	return map[string]any{"freq": s.freq.Get(), "amp": s.amp.Get()}
}

func (s *SineOsc) SetParams(p map[string]any) {
	s.freq.Set(paramFloat(p, "freq", s.freq.Get()))
	s.amp.Set(paramFloat(p, "amp", s.amp.Get()))
}

func (s *SineOsc) ParamRange(key string) (float64, float64, bool) {
	if lo, hi, ok := rangeOf(s.freq, key, "freq"); ok {
		return lo, hi, true
	}
	return rangeOf(s.amp, key, "amp")
}

func (s *SineOsc) SetFreq(hz float64) { s.freq.Set(hz) }
func (s *SineOsc) SetAmp(a float64)   { s.amp.Set(a) }

func (s *SineOsc) InputSignal(port string) (synth.SignalType, bool) {
	switch port {
	case "voct", "fm":
		return synth.SignalCV, true
	}
	return synth.SignalAudio, false
}

func (s *SineOsc) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalAudio, true
}

func (s *SineOsc) Process(numSamples int) {
	base := s.freq.Get()
	amp := s.amp.Get()
	maxFreq := SampleRate * 0.45
	for i := 0; i < numSamples; i++ {
		voct := s.voctIn.Sum(i, 0.0)
		fm := s.fmIn.Sum(i, 0.0) * 100.0
		freq := base*math.Pow(2.0, voct) + fm
		if freq > maxFreq {
			freq = maxFreq
		} else if freq < 0 {
			freq = 0
		}
		s.outBuf[i] = math.Sin(2*math.Pi*s.phase) * amp
		s.phase += freq / SampleRate
		if s.phase >= 1.0 {
			s.phase -= math.Floor(s.phase)
		}
	}
}
