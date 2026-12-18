package synth

import (
	"math"
	"sync/atomic"
)

const (
	// ScopeWindow is the number of samples in a waveform/Lissajous snapshot.
	ScopeWindow = 512
	// ScopeRingSize is the power-of-two ring buffer length. It must be larger
	// than ScopeWindow so the UI can copy the latest window without racing the
	// audio thread.
	ScopeRingSize = 4096
	scopeMask     = ScopeRingSize - 1
	// SpectrumBands is the number of log-spaced spectrum bands.
	SpectrumBands = 64
	fftSize       = ScopeWindow
)

// ScopeTap is a module that copies its stereo inputs into a lock-free ring
// buffer for visualisers (waveform scope, spectrum analyser, Lissajous). It
// has no outputs and does not alter the audio path.
//
// The audio thread only writes into the ring and bumps an atomic sample
// counter; snapshots are computed on the reader's goroutine.
type ScopeTap struct {
	id    string
	left  InputPort
	right InputPort
	mono  InputPort

	ringL [ScopeRingSize]float64
	ringR [ScopeRingSize]float64
	write atomic.Uint64
}

// NewScopeTap creates a scope tap module.
func NewScopeTap(id string) *ScopeTap {
	return &ScopeTap{id: id}
}

func (s *ScopeTap) ID() string                      { return s.id }
func (s *ScopeTap) GetOutput(port string) []float64 { return nil }
func (s *ScopeTap) ModuleType() string              { return "ScopeTap" }
func (s *ScopeTap) GetParams() map[string]any       { return nil }
func (s *ScopeTap) SetParams(map[string]any)        {}
func (s *ScopeTap) MermaidShape() string            { return "([%s])" }

func (s *ScopeTap) InputPorts() []string  { return []string{"left", "right", "mono"} }
func (s *ScopeTap) OutputPorts() []string { return nil }

func (s *ScopeTap) AddInput(port string, buf []float64) {
	switch port {
	case "left":
		s.left.AddCable(buf)
	case "right":
		s.right.AddCable(buf)
	case "mono":
		s.mono.AddCable(buf)
	}
}

func (s *ScopeTap) ClearInputs() {
	s.left.Clear()
	s.right.Clear()
	s.mono.Clear()
}

func (s *ScopeTap) InputSignal(port string) (SignalType, bool) {
	return SignalAudio, true
}

// Process copies the summed inputs into the ring buffer.
func (s *ScopeTap) Process(numSamples int) {
	if numSamples > BlockSize {
		numSamples = BlockSize
	}
	w := s.write.Load()
	for i := 0; i < numSamples; i++ {
		m := s.mono.Sum(i, 0)
		l := s.left.Sum(i, m)
		r := s.right.Sum(i, m)
		pos := (w + uint64(i)) & scopeMask
		s.ringL[pos] = l
		s.ringR[pos] = r
	}
	s.write.Store(w + uint64(numSamples))
}

// PushStereo copies a stereo block directly into the ring buffer. It is for
// audio paths that do not route through a ScopeTap module, such as the native
// GUI's SynthReader callback. It follows the same single-writer discipline as
// Process.
func (s *ScopeTap) PushStereo(left, right []float64) {
	n := len(left)
	if n == 0 {
		return
	}
	w := s.write.Load()
	for i := 0; i < n; i++ {
		pos := (w + uint64(i)) & scopeMask
		s.ringL[pos] = left[i]
		if i < len(right) {
			s.ringR[pos] = right[i]
		} else {
			s.ringR[pos] = left[i]
		}
	}
	s.write.Store(w + uint64(n))
}

// ScopeSnapshot is an immutable copy of the latest scope window and spectrum.
type ScopeSnapshot struct {
	Left, Right []float64              // ScopeWindow samples each
	Mono        []float64              // ScopeWindow samples (mono mix)
	Bands       [SpectrumBands]float64 // 0..1, log-spaced from 20 Hz to Nyquist
	PeakL       float64
	PeakR       float64
	RMSL        float64
	RMSR        float64
}

// Snapshot returns a fresh snapshot of the scope window and spectrum.
func (s *ScopeTap) Snapshot() ScopeSnapshot {
	snap := ScopeSnapshot{
		Left:  make([]float64, ScopeWindow),
		Right: make([]float64, ScopeWindow),
		Mono:  make([]float64, ScopeWindow),
	}
	s.SnapshotInto(&snap)
	return snap
}

// SnapshotInto fills dst, reusing its slices when they are large enough.
func (s *ScopeTap) SnapshotInto(dst *ScopeSnapshot) {
	if cap(dst.Left) < ScopeWindow {
		dst.Left = make([]float64, ScopeWindow)
	} else {
		dst.Left = dst.Left[:ScopeWindow]
	}
	if cap(dst.Right) < ScopeWindow {
		dst.Right = make([]float64, ScopeWindow)
	} else {
		dst.Right = dst.Right[:ScopeWindow]
	}
	if cap(dst.Mono) < ScopeWindow {
		dst.Mono = make([]float64, ScopeWindow)
	} else {
		dst.Mono = dst.Mono[:ScopeWindow]
	}

	w := s.write.Load()
	start := w - ScopeWindow
	var sumL, sumR float64
	var peakL, peakR float64
	for i := 0; i < ScopeWindow; i++ {
		pos := (start + uint64(i)) & scopeMask
		l := s.ringL[pos]
		r := s.ringR[pos]
		dst.Left[i] = l
		dst.Right[i] = r
		dst.Mono[i] = 0.5 * (l + r)
		sumL += l * l
		sumR += r * r
		if a := math.Abs(l); a > peakL {
			peakL = a
		}
		if a := math.Abs(r); a > peakR {
			peakR = a
		}
	}
	dst.PeakL = peakL
	dst.PeakR = peakR
	dst.RMSL = math.Sqrt(sumL / ScopeWindow)
	dst.RMSR = math.Sqrt(sumR / ScopeWindow)
	dst.Bands = computeSpectrumBands(dst.Mono)
}

// computeSpectrumBands runs a 512-point FFT over the mono window and buckets
// the magnitude spectrum into 64 log-spaced bands. Each band is mapped from
// -60 dB..0 dB to 0..1.
func computeSpectrumBands(mono []float64) [SpectrumBands]float64 {
	var bands [SpectrumBands]float64
	n := fftSize
	if len(mono) < n {
		n = len(mono)
	}
	if n < 2 {
		return bands
	}

	var re, im [fftSize]float64
	// Do not subtract the sample mean before windowing: for a tone that does
	// not complete an integer number of cycles the sample mean is non-zero,
	// and subtracting it would add a genuine DC term that the window then
	// smears across the lowest bands.
	// 4-term Blackman-Harris window: -92 dB sidelobes keep low bands clean
	// when a bright tone is playing.
	const (
		bhA0 = 0.35875
		bhA1 = 0.48829
		bhA2 = 0.14128
		bhA3 = 0.01168
	)
	for i := 0; i < n; i++ {
		x := 2 * math.Pi * float64(i) / float64(n-1)
		win := bhA0 - bhA1*math.Cos(x) + bhA2*math.Cos(2*x) - bhA3*math.Cos(3*x)
		re[i] = mono[i] * win
	}

	// Iterative radix-2 Cooley-Tukey FFT with bit reversal.
	for i, j := 1, 0; i < n; i++ {
		bit := n >> 1
		for ; j&bit != 0; bit >>= 1 {
			j ^= bit
		}
		j ^= bit
		if i < j {
			re[i], re[j] = re[j], re[i]
			im[i], im[j] = im[j], im[i]
		}
	}
	for size := 2; size <= n; size <<= 1 {
		half := size >> 1
		ang := -2 * math.Pi / float64(size)
		wRe, wIm := math.Cos(ang), math.Sin(ang)
		for start := 0; start < n; start += size {
			curRe, curIm := 1.0, 0.0
			for k := 0; k < half; k++ {
				uRe, uIm := re[start+k], im[start+k]
				vRe := re[start+k+half]*curRe - im[start+k+half]*curIm
				vIm := re[start+k+half]*curIm + im[start+k+half]*curRe
				re[start+k] = uRe + vRe
				im[start+k] = uIm + vIm
				re[start+k+half] = uRe - vRe
				im[start+k+half] = uIm - vIm
				curRe, curIm = curRe*wRe-curIm*wIm, curRe*wIm+curIm*wRe
			}
		}
	}

	nyquist := SampleRate / 2
	const fMin = 20.0
	logRatio := math.Log(nyquist/fMin) / float64(SpectrumBands)
	// Coherent gain of the Blackman-Harris window is 0.35875, so a full-scale
	// sine has magnitude ~ n*0.35875/2 in the positive-frequency bin. Scale
	// to an amplitude near 1.0.
	scale := 2.0 / (float64(n) * bhA0)
	for b := 0; b < SpectrumBands; b++ {
		fLo := fMin * math.Exp(logRatio*float64(b))
		fHi := fMin * math.Exp(logRatio*float64(b+1))
		binLo := int(fLo * float64(n) / SampleRate)
		binHi := int(math.Ceil(fHi * float64(n) / SampleRate))
		// A 512-point FFT has 86 Hz bin spacing, so skip bins 0 and 1 (DC and
		// its leakage/main lobe) rather than colouring the lowest bands with
		// them.
		if binLo < 2 {
			binLo = 2
		}
		if binHi < binLo {
			binHi = binLo
		}
		if binHi > n/2 {
			binHi = n / 2
		}
		maxMag := 0.0
		for k := binLo; k <= binHi && k < n/2; k++ {
			mag := math.Hypot(re[k], im[k]) * scale
			if mag > maxMag {
				maxMag = mag
			}
		}
		db := 20 * math.Log10(maxMag+1e-9)
		norm := (db + 60) / 60
		if norm < 0 {
			norm = 0
		} else if norm > 1 {
			norm = 1
		}
		bands[b] = norm
	}
	return bands
}
