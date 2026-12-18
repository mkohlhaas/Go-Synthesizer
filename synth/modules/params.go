// Package modules contains the DSP and sequencing modules of the synthesizer.
// Every module implements synth.Module (and synth.InputModule where it has
// jacks), uses lock-free synth.Knob parameters and performs no allocations in
// Process.
package modules

import (
	"encoding/json"
	"fmt"
	"math"

	"github.com/schmidh/go-synthesizer/synth"
)

const (
	BlockSize  = synth.BlockSize
	SampleRate = synth.SampleRate
)

func clamp(v, lo, hi float64) float64 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func paramFloat(p map[string]any, key string, def float64) float64 {
	if p == nil {
		return def
	}
	v, ok := p[key]
	if !ok {
		return def
	}
	switch x := v.(type) {
	case float64:
		return x
	case float32:
		return float64(x)
	case int:
		return float64(x)
	case int64:
		return float64(x)
	case uint64:
		return float64(x)
	case json.Number:
		f, err := x.Float64()
		if err == nil {
			return f
		}
	}
	return def
}

func paramInt(p map[string]any, key string, def int) int {
	if p == nil {
		return def
	}
	v, ok := p[key]
	if !ok {
		return def
	}
	switch x := v.(type) {
	case float64:
		return int(math.Round(x))
	case float32:
		return int(math.Round(float64(x)))
	case int:
		return x
	case int64:
		return int(x)
	case json.Number:
		i, err := x.Int64()
		if err == nil {
			return int(i)
		}
	}
	return def
}

func paramString(p map[string]any, key string, def string) string {
	if p == nil {
		return def
	}
	if s, ok := p[key].(string); ok {
		return s
	}
	return def
}

func paramFloats(p map[string]any, key string, def []float64) []float64 {
	if p == nil {
		return def
	}
	v, ok := p[key]
	if !ok {
		return def
	}
	switch x := v.(type) {
	case []float64:
		out := make([]float64, len(x))
		copy(out, x)
		return out
	case []any:
		out := make([]float64, len(x))
		for i, item := range x {
			switch n := item.(type) {
			case float64:
				out[i] = n
			case int:
				out[i] = float64(n)
			default:
				return def
			}
		}
		return out
	}
	return def
}

func paramFloatMatrix(p map[string]any, key string, def [][]float64) [][]float64 {
	if p == nil {
		return def
	}
	v, ok := p[key]
	if !ok {
		return def
	}
	var rows []any
	switch x := v.(type) {
	case [][]float64:
		out := make([][]float64, len(x))
		for i := range x {
			out[i] = append([]float64(nil), x[i]...)
		}
		return out
	case []any:
		rows = x
	default:
		return def
	}
	out := make([][]float64, 0, len(rows))
	for _, row := range rows {
		var items []any
		switch r := row.(type) {
		case []float64:
			out = append(out, append([]float64(nil), r...))
			continue
		case []any:
			items = r
		default:
			return def
		}
		notes := make([]float64, len(items))
		for i, item := range items {
			switch n := item.(type) {
			case float64:
				notes[i] = n
			case int:
				notes[i] = float64(n)
			default:
				return def
			}
		}
		out = append(out, notes)
	}
	return out
}

func rangeOf(k *synth.Knob, key, want string) (float64, float64, bool) {
	if k == nil || key != want {
		return 0, 0, false
	}
	lo, hi := k.Range()
	return lo, hi, true
}

func typeName(m any) string {
	return fmt.Sprintf("%T", m)
}
