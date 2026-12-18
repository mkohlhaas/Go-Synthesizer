package modules

import (
	"github.com/schmidh/go-synthesizer/synth"
)

// NoiseGen produces white and pink noise from a fast lock-free xorshift64
// PRNG. Pink noise uses Paul Kellet's refined filter.
type NoiseGen struct {
	id                         string
	rngState                   uint64
	b0, b1, b2, b3, b4, b5, b6 float64

	whiteOut []float64
	pinkOut  []float64
}

// NewNoiseGen creates a noise generator. A zero seed selects a fixed default.
func NewNoiseGen(id string, seed uint64) *NoiseGen {
	if seed == 0 {
		seed = 0x123456789ABCDEF
	}
	return &NoiseGen{
		id:       id,
		rngState: seed,
		whiteOut: make([]float64, BlockSize),
		pinkOut:  make([]float64, BlockSize),
	}
}

func (n *NoiseGen) ID() string { return n.id }

func (n *NoiseGen) GetOutput(port string) []float64 {
	switch port {
	case "pink":
		return n.pinkOut
	case "white", "out":
		return n.whiteOut
	}
	return nil
}

func (n *NoiseGen) InputPorts() []string  { return nil }
func (n *NoiseGen) OutputPorts() []string { return []string{"white", "pink"} }

func (n *NoiseGen) ModuleType() string   { return "NoiseGen" }
func (n *NoiseGen) MermaidShape() string { return "([%s])" }

func (n *NoiseGen) GetParams() map[string]any {
	return map[string]any{"seed": float64(n.rngState)}
}

func (n *NoiseGen) SetParams(p map[string]any) {
	seed := uint64(paramFloat(p, "seed", float64(n.rngState)))
	if seed == 0 {
		seed = 0x123456789ABCDEF
	}
	n.rngState = seed
}

func (n *NoiseGen) SetSeed(seed uint64) {
	if seed == 0 {
		seed = 0x123456789ABCDEF
	}
	n.rngState = seed
}

func (n *NoiseGen) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalAudio, true
}

func (n *NoiseGen) Process(numSamples int) {
	for i := 0; i < numSamples; i++ {
		x := n.rngState
		x ^= x << 13
		x ^= x >> 7
		x ^= x << 17
		n.rngState = x
		white := (float64(x>>11)/float64(1<<53))*2.0 - 1.0
		n.whiteOut[i] = white

		n.b0 = 0.99886*n.b0 + white*0.0555179
		n.b1 = 0.99332*n.b1 + white*0.0750759
		n.b2 = 0.96900*n.b2 + white*0.1538520
		n.b3 = 0.86650*n.b3 + white*0.3104856
		n.b4 = 0.55000*n.b4 + white*0.5329522
		n.b5 = -0.7616*n.b5 - white*0.0168980
		pink := n.b0 + n.b1 + n.b2 + n.b3 + n.b4 + n.b5 + n.b6 + white*0.5362
		n.b6 = white * 0.115926
		n.pinkOut[i] = pink * 0.25
	}
}

// SampleAndHold latches the value of "in" on each rising edge of "trig".
type SampleAndHold struct {
	id       string
	heldVal  float64
	lastTrig float64

	inPort   synth.InputPort
	trigPort synth.InputPort
	outBuf   []float64
}

// NewSampleAndHold creates a sample & hold module.
func NewSampleAndHold(id string) *SampleAndHold {
	return &SampleAndHold{id: id, outBuf: make([]float64, BlockSize)}
}

func (sh *SampleAndHold) ID() string                      { return sh.id }
func (sh *SampleAndHold) GetOutput(port string) []float64 { return sh.outBuf }

func (sh *SampleAndHold) InputPorts() []string  { return []string{"in", "trig"} }
func (sh *SampleAndHold) OutputPorts() []string { return []string{"out"} }

func (sh *SampleAndHold) AddInput(port string, buf []float64) {
	switch port {
	case "in", "cv":
		sh.inPort.AddCable(buf)
	case "trig", "trigger", "clock":
		sh.trigPort.AddCable(buf)
	}
}

func (sh *SampleAndHold) ClearInputs() {
	sh.inPort.Clear()
	sh.trigPort.Clear()
}

func (sh *SampleAndHold) ModuleType() string        { return "SampleAndHold" }
func (sh *SampleAndHold) MermaidShape() string      { return "[[%s]]" }
func (sh *SampleAndHold) GetParams() map[string]any { return nil }
func (sh *SampleAndHold) SetParams(map[string]any)  {}

func (sh *SampleAndHold) InputSignal(port string) (synth.SignalType, bool) {
	switch port {
	case "in":
		return synth.SignalCV, true
	case "trig":
		return synth.SignalGate, true
	}
	return synth.SignalCV, false
}

func (sh *SampleAndHold) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalCV, true
}

func (sh *SampleAndHold) Process(numSamples int) {
	for i := 0; i < numSamples; i++ {
		trig := sh.trigPort.Sum(i, 0.0)
		if trig > 0.5 && sh.lastTrig <= 0.5 {
			sh.heldVal = sh.inPort.Sum(i, 0.0)
		}
		sh.lastTrig = trig
		sh.outBuf[i] = sh.heldVal
	}
}
