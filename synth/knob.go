// Package synth is the engine of the modular synthesizer: it defines the
// module interfaces, the patch bay (a topologically sorted graph of modules),
// Mermaid export, JSON presets, WAV rendering and a scope tap for UIs.
//
// Audio is processed in blocks of BlockSize samples. Every cable is a
// *[]float64 pointing at the producer's output buffer, so patching never
// copies audio and the hot loop performs no allocations.
package synth

import (
	"math"
	"sync/atomic"
)

// Knob is a lock-free, thread-safe float64 parameter.
//
// It can be read from the audio goroutine and written from a UI, MIDI or HTTP
// goroutine without locking and without allocation.
type Knob struct {
	bits atomic.Uint64
	min  float64
	max  float64
}

// NewKnob creates a knob clamped to [minVal, maxVal].
func NewKnob(initial, minVal, maxVal float64) *Knob {
	if maxVal < minVal {
		minVal, maxVal = maxVal, minVal
	}
	k := &Knob{min: minVal, max: maxVal}
	k.Set(initial)
	return k
}

// Set stores a new value, clamped to the knob's range. NaN is ignored.
func (k *Knob) Set(v float64) {
	if math.IsNaN(v) {
		return
	}
	if v < k.min {
		v = k.min
	} else if v > k.max {
		v = k.max
	}
	k.bits.Store(math.Float64bits(v))
}

// Get returns the current value. It is safe to call from any goroutine.
func (k *Knob) Get() float64 {
	return math.Float64frombits(k.bits.Load())
}

// Min returns the lower bound of the knob.
func (k *Knob) Min() float64 { return k.min }

// Max returns the upper bound of the knob.
func (k *Knob) Max() float64 { return k.max }

// Range returns the knob's bounds, which UIs use to draw and drag it.
func (k *Knob) Range() (float64, float64) { return k.min, k.max }

// Norm returns the current value mapped to [0, 1].
func (k *Knob) Norm() float64 {
	span := k.max - k.min
	if span <= 0 {
		return 0
	}
	return (k.Get() - k.min) / span
}

// SetNorm maps a value in [0, 1] onto the knob's range.
func (k *Knob) SetNorm(n float64) {
	if math.IsNaN(n) {
		return
	}
	if n < 0 {
		n = 0
	} else if n > 1 {
		n = 1
	}
	k.Set(k.min + n*(k.max-k.min))
}

// knobRange is a helper for modules that expose ParamRange.
func knobRange(k *Knob, key, want string) (float64, float64, bool) {
	if k == nil || key != want {
		return 0, 0, false
	}
	lo, hi := k.Range()
	return lo, hi, true
}
