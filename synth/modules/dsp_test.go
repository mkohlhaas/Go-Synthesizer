package modules

import (
	"math"
	"math/rand"
	"testing"
)

func TestADSREnvelopeShape(t *testing.T) {
	e := NewADSR("env", 0.01, 0.02, 0.5, 0.05)
	gate := make([]float64, BlockSize)
	gate[0] = 1
	e.AddInput("gate", gate)

	// Attack: 10ms = 441 samples to reach 1.0.
	for i := 0; i < 441; i++ {
		e.Process(1)
	}
	if e.level < 0.99 {
		t.Fatalf("level after attack = %v, want ~1", e.level)
	}
	// Decay: 20ms = 882 samples from 1.0 down to sustain 0.5.
	for i := 0; i < 882; i++ {
		e.Process(1)
	}
	if math.Abs(e.level-0.5) > 0.02 {
		t.Fatalf("level after decay = %v, want ~0.5", e.level)
	}
	// Sustain holds while gate is high.
	for i := 0; i < 1000; i++ {
		e.Process(1)
	}
	if math.Abs(e.level-0.5) > 1e-9 {
		t.Fatalf("sustain level = %v, want 0.5", e.level)
	}
	// Release: 50ms = 2205 samples from 0.5 to 0.
	gate[0] = 0
	for i := 0; i < 2205; i++ {
		e.Process(1)
	}
	if e.level != 0 {
		t.Fatalf("level after release = %v, want 0", e.level)
	}
	if e.stage != stageIdle {
		t.Fatalf("stage after release = %v, want idle", e.stage)
	}
}

func TestADSRRetriggerDuringRelease(t *testing.T) {
	e := NewADSR("env", 0.001, 0.05, 0.5, 0.1)
	gate := make([]float64, BlockSize)
	gate[0] = 1
	e.AddInput("gate", gate)
	for i := 0; i < 200; i++ {
		e.Process(1)
	}
	gate[0] = 0
	for i := 0; i < 2500; i++ {
		e.Process(1)
	}
	mid := e.level
	if mid <= 0.01 || mid >= 0.5 {
		t.Fatalf("mid-release level = %v, want between 0.01 and 0.5", mid)
	}
	// Retrigger: attack resumes from current level without dropping to zero.
	gate[0] = 1
	e.Process(1)
	if e.level < mid {
		t.Fatalf("retrigger dropped level from %v to %v", mid, e.level)
	}
	for i := 0; i < 100; i++ {
		e.Process(1)
	}
	if e.level < 0.9 {
		t.Fatalf("level after retrigger attack = %v, want > 0.9", e.level)
	}
}

func TestSVFilterStabilityAndResponse(t *testing.T) {
	// Stability at maximum resonance with hot noise input.
	f := NewSVFilter("f", 5000, 0.98)
	rng := rand.New(rand.NewSource(1))
	in := make([]float64, BlockSize)
	f.AddInput("in", in)
	for block := 0; block < 500; block++ {
		for i := range in {
			in[i] = rng.Float64()*2 - 1
		}
		f.Process(BlockSize)
		for i := 0; i < BlockSize; i++ {
			for _, v := range []float64{f.lpOut[i], f.hpOut[i], f.bpOut[i]} {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					t.Fatalf("filter produced non-finite output at block %d sample %d", block, i)
				}
				if math.Abs(v) > 100 {
					t.Fatalf("filter output exploded: %v", v)
				}
			}
		}
	}

	// Low-pass should pass 689 Hz and strongly attenuate 10.3 kHz.
	rmsLP := func(cyclesPerBlock int) float64 {
		f := NewSVFilter("lp", 700, 0.3)
		buf := make([]float64, BlockSize)
		for i := range buf {
			buf[i] = math.Sin(2 * math.Pi * float64(cyclesPerBlock) * float64(i) / BlockSize)
		}
		f.AddInput("in", buf)
		var sum float64
		for block := 0; block < 60; block++ {
			f.Process(BlockSize)
			if block >= 40 {
				for i := 0; i < BlockSize; i++ {
					sum += f.lpOut[i] * f.lpOut[i]
				}
			}
		}
		return math.Sqrt(sum / (20 * BlockSize))
	}
	low := rmsLP(1)
	high := rmsLP(15)
	if low < 0.4 {
		t.Errorf("low-pass RMS at 689 Hz = %v, want > 0.4", low)
	}
	if high > low*0.25 {
		t.Errorf("high-pass leakage: 10.3 kHz RMS = %v vs 689 Hz RMS = %v", high, low)
	}
}

func dftAmp(samples []float64, freq float64) float64 {
	var re, im float64
	w := 2 * math.Pi * freq / SampleRate
	for n, s := range samples {
		c, sn := math.Sincos(w * float64(n))
		re += s * c
		im -= s * sn
	}
	return math.Hypot(re, im) * 2 / float64(len(samples))
}

func TestPolyBLEPReducesAliasing(t *testing.T) {
	const n = 4096
	// Pick a frequency that lands exactly on FFT bin 279: 8th harmonic folds
	// back to bin 1864, far from any true harmonic.
	bin := 279.0
	freq := bin * SampleRate / n
	aliasFreq := (n - 8*bin) * SampleRate / n

	poly := make([]float64, 0, n)
	osc := NewPolyBLEPOsc("osc", freq)
	for len(poly) < n {
		osc.Process(BlockSize)
		poly = append(poly, osc.sawOut...)
	}
	poly = poly[:n]

	naive := make([]float64, n)
	phase := 0.0
	dt := freq / SampleRate
	for i := 0; i < n; i++ {
		naive[i] = 2*phase - 1
		phase += dt
		if phase >= 1 {
			phase -= 1
		}
	}

	fundPoly := dftAmp(poly, freq)
	fundNaive := dftAmp(naive, freq)
	aliasPoly := dftAmp(poly, aliasFreq)
	aliasNaive := dftAmp(naive, aliasFreq)

	if fundPoly < 0.5 || fundNaive < 0.5 {
		t.Fatalf("fundamental too weak: poly=%v naive=%v", fundPoly, fundNaive)
	}
	if aliasPoly >= aliasNaive*0.5 {
		t.Fatalf("PolyBLEP alias amplitude %v not reduced vs naive %v (at %.1f Hz)", aliasPoly, aliasNaive, aliasFreq)
	}
}

func TestPolyBLEPWaveforms(t *testing.T) {
	osc := NewPolyBLEPOsc("osc", 440)
	osc.Process(BlockSize)
	for i := 0; i < BlockSize; i++ {
		for _, v := range []float64{osc.sawOut[i], osc.pulseOut[i], osc.triOut[i]} {
			if math.IsNaN(v) || math.IsInf(v, 0) {
				t.Fatalf("non-finite oscillator output at %d", i)
			}
		}
	}
}

func TestPingPongDelayImpulseTiming(t *testing.T) {
	d := NewStereoPingPongDelay("delay", 0.01, 0.0, 1.0) // 441 samples, no feedback, fully wet
	in := make([]float64, BlockSize)
	d.AddInput("mono", in)

	// 441 = 6*64 + 57 -> impulse appears in block 6 at sample 57.
	const delaySamples = 441
	var outL []float64
	for block := 0; block < 10; block++ {
		for i := range in {
			in[i] = 0
		}
		if block == 0 {
			in[0] = 1
		}
		d.Process(BlockSize)
		outL = append(outL, d.outL...)
	}
	if math.Abs(outL[delaySamples]-1.0) > 1e-6 {
		t.Fatalf("delay output at %d = %v, want 1", delaySamples, outL[delaySamples])
	}
	if math.Abs(outL[delaySamples-1]) > 1e-6 || math.Abs(outL[delaySamples+1]) > 1e-6 {
		t.Fatalf("delay impulse smeared: %v %v", outL[delaySamples-1], outL[delaySamples+1])
	}
	for i, v := range outL {
		if i == delaySamples {
			continue
		}
		if math.Abs(v) > 1e-6 {
			t.Fatalf("unexpected delay output at %d = %v", i, v)
		}
	}
}

func TestPingPongDelayStereoAndFeedback(t *testing.T) {
	d := NewStereoPingPongDelay("delay", 0.001, 0.5, 1.0) // ~44 samples
	in := make([]float64, BlockSize)
	d.AddInput("mono", in)
	in[0] = 1
	d.Process(BlockSize)
	var sumL, sumR float64
	for i := 0; i < BlockSize; i++ {
		sumL += d.outL[i]
		sumR += d.outR[i]
		if math.IsNaN(d.outL[i]) || math.IsNaN(d.outR[i]) {
			t.Fatal("non-finite delay output")
		}
	}
	// The first echo lands on the left; the right channel receives cross-feedback later.
	if sumL == 0 {
		t.Fatal("delay left output is silent")
	}
	// Process more blocks with silence: ping-pong should eventually energise right.
	for block := 0; block < 4; block++ {
		for i := range in {
			in[i] = 0
		}
		d.Process(BlockSize)
		for i := 0; i < BlockSize; i++ {
			sumR += math.Abs(d.outR[i])
		}
	}
	if sumR == 0 {
		t.Fatal("delay right channel never received a ping-pong echo")
	}
}

func TestReverbTailAndStability(t *testing.T) {
	r := NewStereoReverb("rev", 0.9, 0.3, 1.0) // fully wet
	in := make([]float64, BlockSize)
	r.AddInput("mono", in)
	in[0] = 1
	r.Process(BlockSize)
	for block := 0; block < 300; block++ {
		for i := range in {
			in[i] = 0
		}
		r.Process(BlockSize)
		for i := 0; i < BlockSize; i++ {
			for _, v := range []float64{r.outL[i], r.outR[i]} {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					t.Fatal("reverb produced non-finite output")
				}
				if math.Abs(v) > 10 {
					t.Fatalf("reverb output exploded: %v", v)
				}
			}
		}
	}
	var energy float64
	for i := 0; i < BlockSize; i++ {
		energy += math.Abs(r.outL[i]) + math.Abs(r.outR[i])
	}
	if energy == 0 {
		t.Fatal("reverb tail is silent")
	}
}

func TestWavefolderOversampled(t *testing.T) {
	w := NewWavefolder("wf", 10.0, 0.5)
	in := make([]float64, BlockSize)
	for i := range in {
		in[i] = math.Sin(2 * math.Pi * float64(i) / BlockSize)
	}
	w.AddInput("in", in)
	for block := 0; block < 20; block++ {
		w.Process(BlockSize)
		for i := 0; i < BlockSize; i++ {
			for _, v := range []float64{w.foldOut[i], w.driveOut[i]} {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					t.Fatal("wavefolder produced non-finite output")
				}
				if math.Abs(v) > 2.1 {
					t.Fatalf("wavefolder output out of range: %v", v)
				}
			}
		}
	}
}

func TestNoiseGenAndSampleHold(t *testing.T) {
	n1 := NewNoiseGen("n1", 42)
	n2 := NewNoiseGen("n2", 42)
	n3 := NewNoiseGen("n3", 43)
	n1.Process(BlockSize)
	n2.Process(BlockSize)
	n3.Process(BlockSize)
	same, diff := true, false
	for i := 0; i < BlockSize; i++ {
		if n1.whiteOut[i] < -1 || n1.whiteOut[i] > 1 {
			t.Fatalf("white noise out of range: %v", n1.whiteOut[i])
		}
		if math.IsNaN(n1.pinkOut[i]) || math.IsInf(n1.pinkOut[i], 0) {
			t.Fatal("pink noise non-finite")
		}
		if n1.whiteOut[i] != n2.whiteOut[i] {
			same = false
		}
		if n1.whiteOut[i] != n3.whiteOut[i] {
			diff = true
		}
	}
	if !same {
		t.Error("same seed did not reproduce the same noise")
	}
	if !diff {
		t.Error("different seeds produced identical noise")
	}

	sh := NewSampleAndHold("sh")
	in := make([]float64, BlockSize)
	trig := make([]float64, BlockSize)
	sh.AddInput("in", in)
	sh.AddInput("trig", trig)
	in[0], trig[0] = 0.25, 0
	sh.Process(1)
	if sh.outBuf[0] != 0 {
		t.Fatalf("initial S&H output = %v, want 0", sh.outBuf[0])
	}
	trig[0] = 1
	sh.Process(1)
	if sh.outBuf[0] != 0.25 {
		t.Fatalf("S&H output after rising edge = %v, want 0.25", sh.outBuf[0])
	}
	in[0] = 0.75
	trig[0] = 1 // still high: no new latch
	sh.Process(1)
	if sh.outBuf[0] != 0.25 {
		t.Fatalf("S&H latched without a new edge: %v", sh.outBuf[0])
	}
	trig[0] = 0
	sh.Process(1)
	trig[0] = 1
	sh.Process(1)
	if sh.outBuf[0] != 0.75 {
		t.Fatalf("S&H output after second edge = %v, want 0.75", sh.outBuf[0])
	}
}

func TestAttenuverterAndSlewLimiter(t *testing.T) {
	a := NewAttenuverter("att", -0.5, 1.0)
	in := make([]float64, BlockSize)
	in[0] = 1.0
	a.AddInput("in", in)
	a.Process(1)
	if !almost(a.outBuf[0], 0.5) || !almost(a.invBuf[0], -0.5) {
		t.Fatalf("attenuverter out=%v inv=%v, want 0.5 -0.5", a.outBuf[0], a.invBuf[0])
	}

	s := NewSlewLimiter("slew", 0.01, 0.1)
	s.AddInput("in", in)
	// Rise: after ~10ms (1 tau) the output should be around 1-e^-1 = 0.632.
	for i := 0; i < 441; i++ {
		s.Process(1)
	}
	if s.current < 0.55 || s.current > 0.72 {
		t.Fatalf("slew after 1 rise tau = %v, want ~0.632", s.current)
	}
	for i := 0; i < 2000; i++ {
		s.Process(1)
	}
	if s.current < 0.98 {
		t.Fatalf("slew after 5 rise taus = %v, want ~1", s.current)
	}
	// Fall is slower (100ms).
	in[0] = 0
	for i := 0; i < 441; i++ {
		s.Process(1)
	}
	if s.current < 0.85 || s.current > 0.95 {
		t.Fatalf("slew after 0.1 fall tau = %v, want ~0.905", s.current)
	}
}
