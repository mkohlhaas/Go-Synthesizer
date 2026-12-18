package modules

import (
	"math"

	"github.com/schmidh/go-synthesizer/synth"
)

// Attenuverter scales, inverts and offsets a CV signal. It exposes both the
// scaled output ("out") and its inverse ("inv").
type Attenuverter struct {
	id     string
	scale  *synth.Knob
	offset *synth.Knob

	inPort  synth.InputPort
	scaleCV synth.InputPort
	outBuf  []float64
	invBuf  []float64
}

// NewAttenuverter creates an attenuverter with scale and offset.
func NewAttenuverter(id string, scale, offset float64) *Attenuverter {
	return &Attenuverter{
		id:     id,
		scale:  synth.NewKnob(scale, -2.0, 2.0),
		offset: synth.NewKnob(offset, -2.0, 2.0),
		outBuf: make([]float64, BlockSize),
		invBuf: make([]float64, BlockSize),
	}
}

func (a *Attenuverter) ID() string { return a.id }

func (a *Attenuverter) GetOutput(port string) []float64 {
	switch port {
	case "inv", "inverted":
		return a.invBuf
	case "out":
		return a.outBuf
	}
	return nil
}

func (a *Attenuverter) InputPorts() []string  { return []string{"in", "scale"} }
func (a *Attenuverter) OutputPorts() []string { return []string{"out", "inv"} }

func (a *Attenuverter) AddInput(port string, buf []float64) {
	switch port {
	case "in", "cv":
		a.inPort.AddCable(buf)
	case "scale", "cv_scale":
		a.scaleCV.AddCable(buf)
	}
}

func (a *Attenuverter) ClearInputs() {
	a.inPort.Clear()
	a.scaleCV.Clear()
}

func (a *Attenuverter) ModuleType() string   { return "Attenuverter" }
func (a *Attenuverter) MermaidShape() string { return "(%s)" }

func (a *Attenuverter) GetParams() map[string]any {
	return map[string]any{"scale": a.scale.Get(), "offset": a.offset.Get()}
}

func (a *Attenuverter) SetParams(p map[string]any) {
	a.scale.Set(paramFloat(p, "scale", a.scale.Get()))
	a.offset.Set(paramFloat(p, "offset", a.offset.Get()))
}

func (a *Attenuverter) ParamRange(key string) (float64, float64, bool) {
	if lo, hi, ok := rangeOf(a.scale, key, "scale"); ok {
		return lo, hi, true
	}
	return rangeOf(a.offset, key, "offset")
}

func (a *Attenuverter) SetScale(v float64)  { a.scale.Set(v) }
func (a *Attenuverter) SetOffset(v float64) { a.offset.Set(v) }

func (a *Attenuverter) InputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalCV, true
}

func (a *Attenuverter) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalCV, true
}

func (a *Attenuverter) Process(numSamples int) {
	baseScale := a.scale.Get()
	offset := a.offset.Get()
	for i := 0; i < numSamples; i++ {
		in := a.inPort.Sum(i, 0.0)
		curScale := baseScale + a.scaleCV.Sum(i, 0.0)
		val := in*curScale + offset
		a.outBuf[i] = val
		a.invBuf[i] = -val
	}
}

// SlewLimiter applies independent exponential rise and fall times to an input
// signal, turning steps into portamento glides or gates into AR envelopes.
type SlewLimiter struct {
	id      string
	riseSec *synth.Knob
	fallSec *synth.Knob
	current float64

	inPort synth.InputPort
	timeCV synth.InputPort
	outBuf []float64
}

// NewSlewLimiter creates a slew limiter with rise and fall times in seconds.
func NewSlewLimiter(id string, riseSec, fallSec float64) *SlewLimiter {
	return &SlewLimiter{
		id:      id,
		riseSec: synth.NewKnob(riseSec, 0.0001, 5.0),
		fallSec: synth.NewKnob(fallSec, 0.0001, 5.0),
		outBuf:  make([]float64, BlockSize),
	}
}

func (s *SlewLimiter) ID() string                      { return s.id }
func (s *SlewLimiter) GetOutput(port string) []float64 { return s.outBuf }

func (s *SlewLimiter) InputPorts() []string  { return []string{"in", "time"} }
func (s *SlewLimiter) OutputPorts() []string { return []string{"out"} }

func (s *SlewLimiter) AddInput(port string, buf []float64) {
	switch port {
	case "in", "cv":
		s.inPort.AddCable(buf)
	case "time", "cv_time":
		s.timeCV.AddCable(buf)
	}
}

func (s *SlewLimiter) ClearInputs() {
	s.inPort.Clear()
	s.timeCV.Clear()
}

func (s *SlewLimiter) ModuleType() string   { return "SlewLimiter" }
func (s *SlewLimiter) MermaidShape() string { return ">%s]" }

func (s *SlewLimiter) GetParams() map[string]any {
	return map[string]any{"rise": s.riseSec.Get(), "fall": s.fallSec.Get()}
}

func (s *SlewLimiter) SetParams(p map[string]any) {
	s.riseSec.Set(paramFloat(p, "rise", s.riseSec.Get()))
	s.fallSec.Set(paramFloat(p, "fall", s.fallSec.Get()))
}

func (s *SlewLimiter) ParamRange(key string) (float64, float64, bool) {
	if lo, hi, ok := rangeOf(s.riseSec, key, "rise"); ok {
		return lo, hi, true
	}
	return rangeOf(s.fallSec, key, "fall")
}

func (s *SlewLimiter) SetGlide(riseSec, fallSec float64) {
	s.riseSec.Set(riseSec)
	s.fallSec.Set(fallSec)
}

func (s *SlewLimiter) InputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalCV, true
}

func (s *SlewLimiter) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalCV, true
}

func slewCoeff(tau float64) float64 {
	if tau <= 0.0001 {
		return 1.0
	}
	return 1.0 - math.Exp(-1.0/(tau*SampleRate))
}

func (s *SlewLimiter) Process(numSamples int) {
	rise := s.riseSec.Get()
	fall := s.fallSec.Get()
	timeMod := s.timeCV.IsPatched()
	riseCoeff := slewCoeff(rise)
	fallCoeff := slewCoeff(fall)

	for i := 0; i < numSamples; i++ {
		target := s.inPort.Sum(i, 0.0)
		cr, cf := riseCoeff, fallCoeff
		if timeMod {
			mult := math.Pow(2.0, s.timeCV.Sum(i, 0.0))
			cr = slewCoeff(rise * mult)
			cf = slewCoeff(fall * mult)
		}
		if target > s.current {
			s.current += cr * (target - s.current)
		} else {
			s.current += cf * (target - s.current)
		}
		s.outBuf[i] = s.current
	}
}
