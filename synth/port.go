package synth

// InputPort is a self-summing modular jack.
//
// Every cable plugged into the port contributes its producer's output buffer.
// Summing on read means any input jack doubles as a mixer, and an unpatched
// port cleanly falls back to a module supplied default value.
type InputPort struct {
	sources [][]float64
}

// AddCable connects an output buffer to this jack. Nil or empty buffers are
// ignored, which makes virtual (metadata only) connections harmless.
func (p *InputPort) AddCable(buf []float64) {
	if len(buf) == 0 {
		return
	}
	p.sources = append(p.sources, buf)
}

// Clear removes every cable from the jack.
func (p *InputPort) Clear() {
	p.sources = p.sources[:0]
}

// IsPatched reports whether at least one cable is plugged in.
func (p *InputPort) IsPatched() bool {
	return len(p.sources) > 0
}

// Cables returns the number of connected cables.
func (p *InputPort) Cables() int {
	return len(p.sources)
}

// Sum returns the summed signal of all cables at sample index i, or def when
// nothing is patched. Sources shorter than i are skipped rather than panicking.
func (p *InputPort) Sum(i int, def float64) float64 {
	if len(p.sources) == 0 {
		return def
	}
	total := 0.0
	for _, src := range p.sources {
		if i < len(src) {
			total += src[i]
		}
	}
	return total
}
