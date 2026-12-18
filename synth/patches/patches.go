// Package patches contains the ready-made demo patches of the synthesizer.
package patches

import (
	"fmt"

	"github.com/schmidh/go-synthesizer/synth"
	"github.com/schmidh/go-synthesizer/synth/modules"
)

// Names lists the available demo patch names.
func Names() []string {
	return []string{"acid", "pad", "pluck", "perc"}
}

// FindStereoOut returns the first module implementing synth.StereoOut.
func FindStereoOut(pb *synth.PatchBay) synth.StereoOut {
	for _, m := range pb.Modules() {
		if so, ok := m.(synth.StereoOut); ok {
			return so
		}
	}
	return nil
}

// Build constructs the named demo patch.
func Build(name string) (*synth.PatchBay, synth.StereoOut, error) {
	switch name {
	case "acid":
		return buildAcid()
	case "pad":
		return buildPad()
	case "pluck":
		return buildPluck()
	case "perc":
		return buildPerc()
	default:
		return nil, nil, fmt.Errorf("unknown patch %q (available: acid, pad, pluck, perc)", name)
	}
}

type patchBuilder struct {
	pb  *synth.PatchBay
	err error
}

func newBuilder() *patchBuilder {
	return &patchBuilder{pb: synth.NewPatchBay()}
}

func (b *patchBuilder) add(group string, m synth.Module) {
	if b.err != nil {
		return
	}
	b.err = b.pb.AddToGroup(group, m)
}

func (b *patchBuilder) connect(from synth.Module, fromPort string, to synth.Module, toPort string) {
	if b.err != nil {
		return
	}
	b.err = b.pb.ConnectModules(from, fromPort, to, toPort)
}

func buildAcid() (*synth.PatchBay, synth.StereoOut, error) {
	b := newBuilder()
	seq := modules.NewStepSequencer("BassSeq", 125, modules.MustNotes("A2", "A2", "A3", "A2", "E3", "A2", "G3", "F3"))
	seq.SetGateLength(0.5)
	glide := modules.NewSlewLimiter("Glide", 0.01, 0.01)
	osc := modules.NewPolyBLEPOsc("VCO_1", 440)
	vcf := modules.NewSVFilter("VCF_1", 200, 0.8)
	folder := modules.NewWavefolder("Drive_1", 1.2, 0.1)
	env := modules.NewADSR("Env_1", 0.005, 0.18, 0.15, 0.1)
	vca := modules.NewVCA("VCA_1")
	lfo := modules.NewSineOsc("LFO_1", 0.15)
	att := modules.NewAttenuverter("LFO_Amt", 0.5, 0.0)
	delay := modules.NewStereoPingPongDelay("Delay_1", 0.36, 0.45, 0.35)
	reverb := modules.NewStereoReverb("Reverb_1", 0.85, 0.4, 0.3)
	out := modules.NewAudioOut("Speakers")

	for _, m := range []synth.Module{seq, glide, osc, vcf, folder, env, vca, lfo, att} {
		b.add("Acid Voice", m)
	}
	for _, m := range []synth.Module{delay, reverb} {
		b.add("Effects Rack", m)
	}
	b.add("Output", out)

	b.connect(seq, "cv", glide, "in")
	b.connect(glide, "out", osc, "voct")
	b.connect(seq, "gate", env, "gate")
	b.connect(osc, "saw", vcf, "in")
	b.connect(lfo, "out", att, "in")
	b.connect(att, "out", vcf, "cutoff")
	b.connect(vcf, "lp", folder, "in")
	b.connect(env, "out", folder, "drive")
	b.connect(folder, "drive", vca, "in")
	b.connect(env, "out", vca, "cv")
	b.connect(vca, "out", delay, "mono")
	b.connect(delay, "left", reverb, "left")
	b.connect(delay, "right", reverb, "right")
	b.connect(reverb, "left", out, "left")
	b.connect(reverb, "right", out, "right")

	if b.err != nil {
		return nil, nil, b.err
	}
	return b.pb, out, nil
}

func buildPad() (*synth.PatchBay, synth.StereoOut, error) {
	b := newBuilder()
	alloc := modules.NewPolyAllocator("Poly", 4)
	chords := modules.NewChordSequencer("Chords", 90, modules.Progression("Am7", "Fmaj7", "Cmaj9", "G6"), modules.ModeChord, 2)
	chords.SetTarget(alloc)
	b.add("Sequencer", alloc)
	b.add("Sequencer", chords)
	b.connect(chords, "notes", alloc, "notes")

	lfo := modules.NewSineOsc("LFO_1", 0.12)
	att := modules.NewAttenuverter("LFO_Amt", 0.4, 0.0)
	b.add("Modulation", lfo)
	b.add("Modulation", att)
	b.connect(lfo, "out", att, "in")

	delay := modules.NewStereoPingPongDelay("Delay_1", 0.333, 0.4, 0.3)
	reverb := modules.NewStereoReverb("Reverb_1", 0.85, 0.4, 0.35)
	out := modules.NewAudioOut("Speakers")
	b.add("Effects Rack", delay)
	b.add("Effects Rack", reverb)
	b.add("Output", out)

	for i := 0; i < 4; i++ {
		osc := modules.NewPolyBLEPOsc(fmt.Sprintf("VCO_%d", i+1), 440)
		vcf := modules.NewSVFilter(fmt.Sprintf("VCF_%d", i+1), 900, 0.35)
		env := modules.NewADSR(fmt.Sprintf("Env_%d", i+1), 0.08, 0.4, 0.7, 0.5)
		vca := modules.NewVCA(fmt.Sprintf("VCA_%d", i+1))
		for _, m := range []synth.Module{osc, vcf, env, vca} {
			b.add("Voices", m)
		}
		b.connect(alloc, fmt.Sprintf("voct_%d", i), osc, "voct")
		b.connect(alloc, fmt.Sprintf("gate_%d", i), env, "gate")
		b.connect(osc, "saw", vcf, "in")
		b.connect(osc, "pulse", vcf, "in")
		b.connect(att, "out", vcf, "cutoff")
		b.connect(env, "out", vca, "cv")
		b.connect(vcf, "lp", vca, "in")
		b.connect(vca, "out", delay, "mono")
	}

	b.connect(delay, "left", reverb, "left")
	b.connect(delay, "right", reverb, "right")
	b.connect(reverb, "left", out, "left")
	b.connect(reverb, "right", out, "right")

	if b.err != nil {
		return nil, nil, b.err
	}
	return b.pb, out, nil
}

func buildPluck() (*synth.PatchBay, synth.StereoOut, error) {
	b := newBuilder()
	euc := modules.NewEuclideanSeq("Euc_3_8", 120, 3, 8, 0)
	seq := modules.NewStepSequencer("PluckSeq", 120, modules.MustNotes("A3", "C4", "E4", "G4", "A4", "G4", "E4", "C4"))
	sine := modules.NewSineOsc("Sine_VCO", 440)
	folder := modules.NewWavefolder("Folder_1", 1.2, 0.15)
	env := modules.NewADSR("PluckEnv", 0.002, 0.25, 0.0, 0.15)
	vca := modules.NewVCA("VCA_1")
	delay := modules.NewStereoPingPongDelay("Delay_1", 0.375, 0.45, 0.3)
	reverb := modules.NewStereoReverb("Reverb_1", 0.9, 0.35, 0.35)
	out := modules.NewAudioOut("Speakers")

	for _, m := range []synth.Module{euc, seq, sine, folder, env, vca} {
		b.add("West Coast Voice", m)
	}
	for _, m := range []synth.Module{delay, reverb} {
		b.add("Effects Rack", m)
	}
	b.add("Output", out)

	b.connect(euc, "gate", seq, "clock")
	b.connect(seq, "cv", sine, "voct")
	b.connect(euc, "gate", env, "gate")
	b.connect(sine, "out", folder, "in")
	b.connect(env, "out", folder, "drive")
	b.connect(folder, "fold", vca, "in")
	b.connect(env, "out", vca, "cv")
	b.connect(vca, "out", delay, "mono")
	b.connect(delay, "left", reverb, "left")
	b.connect(delay, "right", reverb, "right")
	b.connect(reverb, "left", out, "left")
	b.connect(reverb, "right", out, "right")

	if b.err != nil {
		return nil, nil, b.err
	}
	return b.pb, out, nil
}

func buildPerc() (*synth.PatchBay, synth.StereoOut, error) {
	b := newBuilder()
	master := modules.NewPolyBLEPOsc("MasterClock", 128.0/60.0*4.0)
	euc := modules.NewEuclideanSeq("Euc_5_8", 128, 5, 8, 0)
	div := modules.NewClockDivMult("ClockDivMult")

	kickOsc := modules.NewSineOsc("Kick_Osc", 50)
	kickEnv := modules.NewADSR("KickEnv", 0.001, 0.08, 0.0, 0.05)
	kickPitch := modules.NewAttenuverter("KickPitch", 1.2, 0.0)
	kickVCA := modules.NewVCA("Kick_VCA")

	noise := modules.NewNoiseGen("Noise_1", 42)
	snareVCF := modules.NewSVFilter("Snare_VCF", 1800, 0.5)
	snareEnv := modules.NewADSR("SnareEnv", 0.001, 0.12, 0.0, 0.08)
	snareVCA := modules.NewVCA("Snare_VCA")

	hatVCF := modules.NewSVFilter("Hat_VCF", 6000, 0.2)
	hatEnv := modules.NewADSR("HatEnv", 0.001, 0.04, 0.0, 0.03)
	hatVCA := modules.NewVCA("Hat_VCA")

	delay := modules.NewStereoPingPongDelay("Delay_1", 0.234, 0.3, 0.2)
	reverb := modules.NewStereoReverb("Reverb_1", 0.7, 0.5, 0.25)
	out := modules.NewAudioOut("Speakers")

	for _, m := range []synth.Module{master, euc, div} {
		b.add("Timing", m)
	}
	for _, m := range []synth.Module{kickOsc, kickEnv, kickPitch, kickVCA, noise, snareVCF, snareEnv, snareVCA, hatVCF, hatEnv, hatVCA} {
		b.add("Drums", m)
	}
	for _, m := range []synth.Module{delay, reverb} {
		b.add("Effects Rack", m)
	}
	b.add("Output", out)

	b.connect(master, "pulse", euc, "clock")
	b.connect(master, "pulse", div, "clock")

	b.connect(div, "div4", kickEnv, "gate")
	b.connect(kickEnv, "out", kickPitch, "in")
	b.connect(kickPitch, "out", kickOsc, "voct")
	b.connect(kickOsc, "out", kickVCA, "in")
	b.connect(kickEnv, "out", kickVCA, "cv")

	b.connect(euc, "gate", snareEnv, "gate")
	b.connect(noise, "white", snareVCF, "in")
	b.connect(snareVCF, "bp", snareVCA, "in")
	b.connect(snareEnv, "out", snareVCA, "cv")

	b.connect(euc, "inv", hatEnv, "gate")
	b.connect(noise, "pink", hatVCF, "in")
	b.connect(hatVCF, "hp", hatVCA, "in")
	b.connect(hatEnv, "out", hatVCA, "cv")

	b.connect(kickVCA, "out", delay, "mono")
	b.connect(snareVCA, "out", delay, "mono")
	b.connect(hatVCA, "out", delay, "mono")
	b.connect(delay, "left", reverb, "left")
	b.connect(delay, "right", reverb, "right")
	b.connect(reverb, "left", out, "left")
	b.connect(reverb, "right", out, "right")

	if b.err != nil {
		return nil, nil, b.err
	}
	return b.pb, out, nil
}
