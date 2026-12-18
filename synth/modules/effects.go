package modules

import (
	"math"

	"github.com/schmidh/go-synthesizer/synth"
)

const maxDelaySamples = int(SampleRate * 2.0)

// StereoPingPongDelay is a stereo delay with cross-channel feedback, damping
// in the feedback loop and a fractional (linearly interpolated) read pointer
// so delay-time modulation does not zipper.
type StereoPingPongDelay struct {
	id       string
	time     *synth.Knob // seconds
	feedback *synth.Knob
	mix      *synth.Knob
	damping  *synth.Knob

	bufL, bufR []float64
	writeIdx   int
	lpL, lpR   float64

	inL, inR synth.InputPort
	timeCV   synth.InputPort
	outL     []float64
	outR     []float64
}

// NewStereoPingPongDelay creates a delay with delaySec, feedback and wet/dry
// mix.
func NewStereoPingPongDelay(id string, delaySec, feedback, mix float64) *StereoPingPongDelay {
	return &StereoPingPongDelay{
		id:       id,
		time:     synth.NewKnob(delaySec, 0.001, 2.0),
		feedback: synth.NewKnob(feedback, 0.0, 0.95),
		mix:      synth.NewKnob(mix, 0.0, 1.0),
		damping:  synth.NewKnob(0.35, 0.0, 0.9),
		bufL:     make([]float64, maxDelaySamples),
		bufR:     make([]float64, maxDelaySamples),
		outL:     make([]float64, BlockSize),
		outR:     make([]float64, BlockSize),
	}
}

func (d *StereoPingPongDelay) ID() string { return d.id }

func (d *StereoPingPongDelay) GetOutput(port string) []float64 {
	switch port {
	case "right":
		return d.outR
	case "left", "out":
		return d.outL
	}
	return nil
}

func (d *StereoPingPongDelay) InputPorts() []string  { return []string{"mono", "left", "right", "time"} }
func (d *StereoPingPongDelay) OutputPorts() []string { return []string{"left", "right"} }

func (d *StereoPingPongDelay) AddInput(port string, buf []float64) {
	switch port {
	case "mono", "in":
		d.inL.AddCable(buf)
		d.inR.AddCable(buf)
	case "left":
		d.inL.AddCable(buf)
	case "right":
		d.inR.AddCable(buf)
	case "time", "cv":
		d.timeCV.AddCable(buf)
	}
}

func (d *StereoPingPongDelay) ClearInputs() {
	d.inL.Clear()
	d.inR.Clear()
	d.timeCV.Clear()
}

func (d *StereoPingPongDelay) ModuleType() string   { return "StereoPingPongDelay" }
func (d *StereoPingPongDelay) MermaidShape() string { return "[(%s)]" }

func (d *StereoPingPongDelay) GetParams() map[string]any {
	return map[string]any{
		"time":     d.time.Get(),
		"feedback": d.feedback.Get(),
		"mix":      d.mix.Get(),
		"damping":  d.damping.Get(),
	}
}

func (d *StereoPingPongDelay) SetParams(p map[string]any) {
	d.time.Set(paramFloat(p, "time", d.time.Get()))
	d.feedback.Set(paramFloat(p, "feedback", d.feedback.Get()))
	d.mix.Set(paramFloat(p, "mix", d.mix.Get()))
	d.damping.Set(paramFloat(p, "damping", d.damping.Get()))
}

func (d *StereoPingPongDelay) ParamRange(key string) (float64, float64, bool) {
	switch key {
	case "time":
		return rangeOf(d.time, key, "time")
	case "feedback":
		return rangeOf(d.feedback, key, "feedback")
	case "mix":
		return rangeOf(d.mix, key, "mix")
	case "damping":
		return rangeOf(d.damping, key, "damping")
	}
	return 0, 0, false
}

func (d *StereoPingPongDelay) SetTime(sec float64) { d.time.Set(sec) }

// SyncToBPM sets the delay time to a musical subdivision of bpm: 1.0 is a
// quarter note, 0.5 an eighth, 0.75 a dotted eighth. Safe to call live.
func (d *StereoPingPongDelay) SyncToBPM(bpm, beatMultiplier float64) {
	if bpm <= 0 || beatMultiplier <= 0 {
		return
	}
	seconds := (60.0 / bpm) * beatMultiplier
	d.time.Set(seconds)
}
func (d *StereoPingPongDelay) SetFeedback(f float64) { d.feedback.Set(f) }
func (d *StereoPingPongDelay) SetMix(m float64)      { d.mix.Set(m) }
func (d *StereoPingPongDelay) SetDamping(v float64)  { d.damping.Set(v) }

func (d *StereoPingPongDelay) InputSignal(port string) (synth.SignalType, bool) {
	switch port {
	case "time":
		return synth.SignalCV, true
	case "mono", "left", "right":
		return synth.SignalAudio, true
	}
	return synth.SignalAudio, false
}

func (d *StereoPingPongDelay) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalAudio, true
}

func (d *StereoPingPongDelay) Process(numSamples int) {
	timeSec := d.time.Get()
	fb := d.feedback.Get()
	mix := d.mix.Get()
	damp := d.damping.Get()
	maxLen := len(d.bufL)

	for i := 0; i < numSamples; i++ {
		dryL := d.inL.Sum(i, 0.0)
		dryR := d.inR.Sum(i, 0.0)

		delaySamps := timeSec*SampleRate + d.timeCV.Sum(i, 0.0)*0.25*SampleRate
		if delaySamps < 1 {
			delaySamps = 1
		} else if delaySamps > float64(maxLen-2) {
			delaySamps = float64(maxLen - 2)
		}

		readPos := float64(d.writeIdx) - delaySamps
		for readPos < 0 {
			readPos += float64(maxLen)
		}
		i0 := int(readPos) % maxLen
		frac := readPos - math.Floor(readPos)
		i1 := (i0 + 1) % maxLen

		wetL := d.bufL[i0]*(1-frac) + d.bufL[i1]*frac
		wetR := d.bufR[i0]*(1-frac) + d.bufR[i1]*frac

		d.lpL += (1.0 - damp) * (wetL - d.lpL)
		d.lpR += (1.0 - damp) * (wetR - d.lpR)

		d.bufL[d.writeIdx] = dryL + d.lpR*fb
		d.bufR[d.writeIdx] = dryR*0.5 + d.lpL*fb

		d.writeIdx++
		if d.writeIdx >= maxLen {
			d.writeIdx = 0
		}

		d.outL[i] = dryL*(1.0-mix) + wetL*mix
		d.outR[i] = dryR*(1.0-mix) + wetR*mix
	}
}

type combFilter struct {
	buf      []float64
	idx      int
	feedback float64
	damp     float64
	store    float64
}

func newComb(size int, feedback, damp float64) combFilter {
	return combFilter{buf: make([]float64, size), feedback: feedback, damp: damp}
}

func (c *combFilter) process(in float64) float64 {
	out := c.buf[c.idx]
	c.store = out*(1.0-c.damp) + c.store*c.damp
	c.buf[c.idx] = in + c.store*c.feedback
	c.idx++
	if c.idx >= len(c.buf) {
		c.idx = 0
	}
	return out
}

type allpassFilter struct {
	buf []float64
	idx int
}

func newAllpass(size int) allpassFilter {
	return allpassFilter{buf: make([]float64, size)}
}

func (a *allpassFilter) process(in float64) float64 {
	bufOut := a.buf[a.idx]
	out := -in + bufOut
	a.buf[a.idx] = in + bufOut*0.5
	a.idx++
	if a.idx >= len(a.buf) {
		a.idx = 0
	}
	return out
}

// StereoReverb is a Freeverb-style stereo reverb with four parallel damped
// comb filters and two series all-pass diffusers per channel.
type StereoReverb struct {
	id       string
	roomSize *synth.Knob
	damping  *synth.Knob
	mix      *synth.Knob

	combsL   [4]combFilter
	combsR   [4]combFilter
	allpassL [2]allpassFilter
	allpassR [2]allpassFilter

	inL, inR synth.InputPort
	outL     []float64
	outR     []float64
}

// NewStereoReverb creates a reverb with roomSize, damping and mix in [0, 1].
func NewStereoReverb(id string, roomSize, damping, mix float64) *StereoReverb {
	r := &StereoReverb{
		id:       id,
		roomSize: synth.NewKnob(roomSize, 0.0, 1.0),
		damping:  synth.NewKnob(damping, 0.0, 1.0),
		mix:      synth.NewKnob(mix, 0.0, 1.0),
		outL:     make([]float64, BlockSize),
		outR:     make([]float64, BlockSize),
	}
	combLens := [4]int{1557, 1617, 1491, 1422}
	apLens := [2]int{225, 556}
	fb := 0.70 + clamp(roomSize, 0, 1)*0.25
	d := clamp(damping, 0, 1)
	for i := 0; i < 4; i++ {
		r.combsL[i] = newComb(combLens[i], fb, d)
		r.combsR[i] = newComb(combLens[i]+23, fb, d)
	}
	for i := 0; i < 2; i++ {
		r.allpassL[i] = newAllpass(apLens[i])
		r.allpassR[i] = newAllpass(apLens[i] + 23)
	}
	return r
}

func (r *StereoReverb) ID() string { return r.id }

func (r *StereoReverb) GetOutput(port string) []float64 {
	switch port {
	case "right":
		return r.outR
	case "left", "out":
		return r.outL
	}
	return nil
}

func (r *StereoReverb) InputPorts() []string  { return []string{"mono", "left", "right"} }
func (r *StereoReverb) OutputPorts() []string { return []string{"left", "right"} }

func (r *StereoReverb) AddInput(port string, buf []float64) {
	switch port {
	case "mono", "in":
		r.inL.AddCable(buf)
		r.inR.AddCable(buf)
	case "left":
		r.inL.AddCable(buf)
	case "right":
		r.inR.AddCable(buf)
	}
}

func (r *StereoReverb) ClearInputs() {
	r.inL.Clear()
	r.inR.Clear()
}

func (r *StereoReverb) ModuleType() string   { return "StereoReverb" }
func (r *StereoReverb) MermaidShape() string { return "[(%s)]" }

func (r *StereoReverb) GetParams() map[string]any {
	return map[string]any{
		"roomSize": r.roomSize.Get(),
		"damping":  r.damping.Get(),
		"mix":      r.mix.Get(),
	}
}

func (r *StereoReverb) SetParams(p map[string]any) {
	r.roomSize.Set(paramFloat(p, "roomSize", r.roomSize.Get()))
	r.damping.Set(paramFloat(p, "damping", r.damping.Get()))
	r.mix.Set(paramFloat(p, "mix", r.mix.Get()))
}

func (r *StereoReverb) ParamRange(key string) (float64, float64, bool) {
	switch key {
	case "roomSize":
		return rangeOf(r.roomSize, key, "roomSize")
	case "damping":
		return rangeOf(r.damping, key, "damping")
	case "mix":
		return rangeOf(r.mix, key, "mix")
	}
	return 0, 0, false
}

func (r *StereoReverb) SetRoomSize(v float64) { r.roomSize.Set(v) }
func (r *StereoReverb) SetDamping(v float64)  { r.damping.Set(v) }
func (r *StereoReverb) SetMix(v float64)      { r.mix.Set(v) }

func (r *StereoReverb) InputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalAudio, true
}

func (r *StereoReverb) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalAudio, true
}

func (r *StereoReverb) Process(numSamples int) {
	mix := r.mix.Get()
	fb := 0.70 + clamp(r.roomSize.Get(), 0, 1)*0.25
	damp := clamp(r.damping.Get(), 0, 1)
	for c := 0; c < 4; c++ {
		r.combsL[c].feedback = fb
		r.combsR[c].feedback = fb
		r.combsL[c].damp = damp
		r.combsR[c].damp = damp
	}

	for i := 0; i < numSamples; i++ {
		dryL := r.inL.Sum(i, 0.0)
		dryR := r.inR.Sum(i, 0.0)
		inL, inR := dryL*0.2, dryR*0.2
		var wetL, wetR float64
		for c := 0; c < 4; c++ {
			wetL += r.combsL[c].process(inL)
			wetR += r.combsR[c].process(inR)
		}
		for a := 0; a < 2; a++ {
			wetL = r.allpassL[a].process(wetL)
			wetR = r.allpassR[a].process(wetR)
		}
		r.outL[i] = dryL*(1.0-mix) + wetL*mix
		r.outR[i] = dryR*(1.0-mix) + wetR*mix
	}
}
