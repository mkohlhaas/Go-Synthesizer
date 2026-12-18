package modules

import (
	"math"

	"github.com/schmidh/go-synthesizer/synth"
)

// AudioOut is the stereo master output. It sums its inputs, applies the gain
// knob and soft-clips with tanh. Patch a mono signal into "mono" or a stereo
// pair into "left"/"right"; unpatched channels fall back to mono.
type AudioOut struct {
	id      string
	gain    *synth.Knob
	monoIn  synth.InputPort
	leftIn  synth.InputPort
	rightIn synth.InputPort
	outL    []float64
	outR    []float64
}

// NewAudioOut creates a stereo master output module.
func NewAudioOut(id string) *AudioOut {
	return &AudioOut{
		id:   id,
		gain: synth.NewKnob(1.0, 0.0, 2.0),
		outL: make([]float64, BlockSize),
		outR: make([]float64, BlockSize),
	}
}

func (a *AudioOut) ID() string                      { return a.id }
func (a *AudioOut) GetOutput(port string) []float64 { return nil }

func (a *AudioOut) InputPorts() []string  { return []string{"mono", "left", "right"} }
func (a *AudioOut) OutputPorts() []string { return nil }

func (a *AudioOut) AddInput(port string, buf []float64) {
	switch port {
	case "mono", "in":
		a.monoIn.AddCable(buf)
	case "left":
		a.leftIn.AddCable(buf)
	case "right":
		a.rightIn.AddCable(buf)
	}
}

func (a *AudioOut) ClearInputs() {
	a.monoIn.Clear()
	a.leftIn.Clear()
	a.rightIn.Clear()
}

func (a *AudioOut) ModuleType() string   { return "AudioOut" }
func (a *AudioOut) MermaidShape() string { return "((%s))" }

func (a *AudioOut) GetParams() map[string]any { return map[string]any{"gain": a.gain.Get()} }
func (a *AudioOut) SetParams(p map[string]any) {
	a.gain.Set(paramFloat(p, "gain", a.gain.Get()))
}
func (a *AudioOut) ParamRange(key string) (float64, float64, bool) {
	return rangeOf(a.gain, key, "gain")
}
func (a *AudioOut) SetGain(g float64) { a.gain.Set(g) }

func (a *AudioOut) InputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalAudio, true
}

// StereoOutput implements synth.StereoOut.
func (a *AudioOut) StereoOutput() (left, right []float64) {
	return a.outL, a.outR
}

func (a *AudioOut) Process(numSamples int) {
	gain := a.gain.Get()
	for i := 0; i < numSamples; i++ {
		mono := a.monoIn.Sum(i, 0.0)
		l := a.leftIn.Sum(i, mono)
		r := a.rightIn.Sum(i, mono)
		a.outL[i] = math.Tanh(l * gain)
		a.outR[i] = math.Tanh(r * gain)
	}
}
