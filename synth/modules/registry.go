package modules

import (
	"github.com/schmidh/go-synthesizer/synth"
)

func init() {
	RegisterDefaults(synth.DefaultRegistry())
}

// RegisterDefaults registers every built-in module type in reg. It is called
// automatically for synth.DefaultRegistry from init.
func RegisterDefaults(reg *synth.Registry) {
	reg.Register("PolyBLEPOsc", func(id string) synth.Module { return NewPolyBLEPOsc(id, 440.0) })
	reg.Register("SineOsc", func(id string) synth.Module { return NewSineOsc(id, 440.0) })
	reg.Register("SVFilter", func(id string) synth.Module { return NewSVFilter(id, 1000.0, 0.3) })
	reg.Register("Wavefolder", func(id string) synth.Module { return NewWavefolder(id, 1.5, 0.0) })
	reg.Register("ADSR", func(id string) synth.Module { return NewADSR(id, 0.01, 0.2, 0.7, 0.3) })
	reg.Register("VCA", func(id string) synth.Module { return NewVCA(id) })
	reg.Register("StereoPingPongDelay", func(id string) synth.Module { return NewStereoPingPongDelay(id, 0.375, 0.4, 0.3) })
	reg.Register("StereoReverb", func(id string) synth.Module { return NewStereoReverb(id, 0.8, 0.4, 0.3) })
	reg.Register("NoiseGen", func(id string) synth.Module { return NewNoiseGen(id, 42) })
	reg.Register("SampleAndHold", func(id string) synth.Module { return NewSampleAndHold(id) })
	reg.Register("StepSequencer", func(id string) synth.Module {
		return NewStepSequencer(id, 120.0, MustNotes("A2", "C3", "E3", "A3"))
	})
	reg.Register("EuclideanSeq", func(id string) synth.Module { return NewEuclideanSeq(id, 120.0, 3, 8, 0) })
	reg.Register("ClockDivMult", func(id string) synth.Module { return NewClockDivMult(id) })
	reg.Register("PolyAllocator", func(id string) synth.Module { return NewPolyAllocator(id, 4) })
	reg.Register("ChordSequencer", func(id string) synth.Module {
		return NewChordSequencer(id, 110.0, Progression("Am7", "Fmaj7", "Cmaj9", "G6"), ModeChord, 4)
	})
	reg.Register("Attenuverter", func(id string) synth.Module { return NewAttenuverter(id, 1.0, 0.0) })
	reg.Register("SlewLimiter", func(id string) synth.Module { return NewSlewLimiter(id, 0.02, 0.02) })
	reg.Register("AudioOut", func(id string) synth.Module { return NewAudioOut(id) })
	reg.Register("MIDIClockModule", func(id string) synth.Module { return NewMIDIClockModule(id, 120.0) })
	reg.Register("ScopeTap", func(id string) synth.Module { return synth.NewScopeTap(id) })
}
