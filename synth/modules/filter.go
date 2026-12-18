package modules

import (
	"math"

	"github.com/schmidh/go-synthesizer/synth"
)

// SVFilter is a 2x oversampled state-variable filter (topology-preserving
// transform) with simultaneous low-pass, high-pass and band-pass outputs.
// Cutoff tracks 1V/Oct through the cutoff CV jack (+1.0 = one octave).
type SVFilter struct {
	id        string
	cutoff    *synth.Knob
	resonance *synth.Knob

	// Integrator states for the TPT SVF.
	ic1eq  float64
	ic2eq  float64
	lastIn float64

	inPort   synth.InputPort
	cutoffCV synth.InputPort
	lpOut    []float64
	hpOut    []float64
	bpOut    []float64
}

// NewSVFilter creates a state-variable filter at cutoffHz with resonance in
// [0, 0.98] (0 = no emphasis, 0.98 = screaming).
func NewSVFilter(id string, cutoffHz, resonance float64) *SVFilter {
	return &SVFilter{
		id:        id,
		cutoff:    synth.NewKnob(cutoffHz, 20.0, SampleRate*0.16),
		resonance: synth.NewKnob(resonance, 0.0, 0.98),
		lpOut:     make([]float64, BlockSize),
		hpOut:     make([]float64, BlockSize),
		bpOut:     make([]float64, BlockSize),
	}
}

func (f *SVFilter) ID() string { return f.id }

func (f *SVFilter) GetOutput(port string) []float64 {
	switch port {
	case "hp", "highpass":
		return f.hpOut
	case "bp", "bandpass":
		return f.bpOut
	case "lp", "lowpass", "out":
		return f.lpOut
	}
	return nil
}

func (f *SVFilter) InputPorts() []string  { return []string{"in", "cutoff"} }
func (f *SVFilter) OutputPorts() []string { return []string{"lp", "hp", "bp"} }

func (f *SVFilter) AddInput(port string, buf []float64) {
	switch port {
	case "in", "audio":
		f.inPort.AddCable(buf)
	case "cutoff", "cv", "freq", "fm":
		f.cutoffCV.AddCable(buf)
	}
}

func (f *SVFilter) ClearInputs() {
	f.inPort.Clear()
	f.cutoffCV.Clear()
}

func (f *SVFilter) ModuleType() string   { return "SVFilter" }
func (f *SVFilter) MermaidShape() string { return "[/%s/]" }

func (f *SVFilter) GetParams() map[string]any {
	return map[string]any{
		"cutoff":    f.cutoff.Get(),
		"resonance": f.resonance.Get(),
	}
}

func (f *SVFilter) SetParams(p map[string]any) {
	f.cutoff.Set(paramFloat(p, "cutoff", f.cutoff.Get()))
	f.resonance.Set(paramFloat(p, "resonance", f.resonance.Get()))
}

func (f *SVFilter) ParamRange(key string) (float64, float64, bool) {
	if lo, hi, ok := rangeOf(f.cutoff, key, "cutoff"); ok {
		return lo, hi, true
	}
	return rangeOf(f.resonance, key, "resonance")
}

func (f *SVFilter) SetCutoff(hz float64)   { f.cutoff.Set(hz) }
func (f *SVFilter) SetResonance(r float64) { f.resonance.Set(r) }

func (f *SVFilter) InputSignal(port string) (synth.SignalType, bool) {
	switch port {
	case "cutoff":
		return synth.SignalCV, true
	case "in":
		return synth.SignalAudio, true
	}
	return synth.SignalAudio, false
}

func (f *SVFilter) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalAudio, true
}

func (f *SVFilter) Process(numSamples int) {
	baseCutoff := f.cutoff.Get()
	k := 2.0 - 2.0*f.resonance.Get()
	if k < 0.02 {
		k = 0.02
	}
	const fs2 = 2.0 * SampleRate // oversampled rate
	maxCutoff := 0.45 * fs2

	for i := 0; i < numSamples; i++ {
		in := f.inPort.Sum(i, 0.0)
		freq := baseCutoff * math.Pow(2.0, f.cutoffCV.Sum(i, 0.0)*3.0)
		if freq > maxCutoff {
			freq = maxCutoff
		} else if freq < 10.0 {
			freq = 10.0
		}
		g := math.Tan(math.Pi * freq / fs2)
		a1 := 1.0 / (1.0 + g*(g+k))
		a2 := g * a1
		a3 := g * a2

		var lpSum, hpSum, bpSum float64
		for s := 1; s <= 2; s++ {
			x := f.lastIn + (in-f.lastIn)*float64(s)*0.5
			v3 := x - f.ic2eq
			v1 := a1*f.ic1eq + a2*v3
			v2 := f.ic2eq + a2*f.ic1eq + a3*v3
			f.ic1eq = 2*v1 - f.ic1eq
			f.ic2eq = 2*v2 - f.ic2eq
			lpSum += v2
			bpSum += v1
			hpSum += x - k*v1 - v2
		}
		f.lastIn = in
		f.lpOut[i] = lpSum * 0.5
		f.bpOut[i] = bpSum * 0.5
		f.hpOut[i] = hpSum * 0.5
	}
}
