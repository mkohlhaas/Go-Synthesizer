package modules

import (
	"errors"
	"fmt"
	"math"
	"sync"
	"sync/atomic"

	"github.com/schmidh/go-synthesizer/synth"
)

// StepSequencer is a 16th-note step sequencer with an internal BPM clock or
// an optional external clock input. It outputs 1V/Oct pitch ("cv"), a gate and
// a one-sample trigger pulse.
type StepSequencer struct {
	id         string
	bpm        *synth.Knob
	gateLength *synth.Knob
	notes      atomic.Pointer[[]float64]

	phase     float64
	step      int
	newStep   bool
	lastClock float64
	lastReset float64

	clockIn synth.InputPort
	resetIn synth.InputPort
	cvOut   []float64
	gateOut []float64
	trigOut []float64
}

// NewStepSequencer creates a sequencer playing notes at bpm. The first step
// fires on the first sample.
func NewStepSequencer(id string, bpm float64, notes []float64) *StepSequencer {
	s := &StepSequencer{
		id:         id,
		bpm:        synth.NewKnob(bpm, 20.0, 300.0),
		gateLength: synth.NewKnob(0.5, 0.05, 0.95),
		step:       -1,
		cvOut:      make([]float64, BlockSize),
		gateOut:    make([]float64, BlockSize),
		trigOut:    make([]float64, BlockSize),
	}
	s.SetNotes(notes)
	return s
}

func (s *StepSequencer) ID() string { return s.id }

func (s *StepSequencer) GetOutput(port string) []float64 {
	switch port {
	case "cv", "pitch":
		return s.cvOut
	case "gate":
		return s.gateOut
	case "trig", "trigger":
		return s.trigOut
	}
	return nil
}

func (s *StepSequencer) InputPorts() []string  { return []string{"clock", "reset"} }
func (s *StepSequencer) OutputPorts() []string { return []string{"cv", "gate", "trig"} }

func (s *StepSequencer) AddInput(port string, buf []float64) {
	switch port {
	case "clock", "clk":
		s.clockIn.AddCable(buf)
	case "reset":
		s.resetIn.AddCable(buf)
	}
}

func (s *StepSequencer) ClearInputs() {
	s.clockIn.Clear()
	s.resetIn.Clear()
}

func (s *StepSequencer) ModuleType() string   { return "StepSequencer" }
func (s *StepSequencer) MermaidShape() string { return "[[%s]]" }

func (s *StepSequencer) GetParams() map[string]any {
	notes := s.Notes()
	return map[string]any{
		"bpm":        s.bpm.Get(),
		"gateLength": s.gateLength.Get(),
		"notes":      notes,
	}
}

func (s *StepSequencer) SetParams(p map[string]any) {
	s.bpm.Set(paramFloat(p, "bpm", s.bpm.Get()))
	s.gateLength.Set(paramFloat(p, "gateLength", s.gateLength.Get()))
	if notes := paramFloats(p, "notes", nil); notes != nil {
		s.SetNotes(notes)
	}
}

func (s *StepSequencer) ParamRange(key string) (float64, float64, bool) {
	if lo, hi, ok := rangeOf(s.bpm, key, "bpm"); ok {
		return lo, hi, true
	}
	return rangeOf(s.gateLength, key, "gateLength")
}

// Notes returns a copy of the current sequence.
func (s *StepSequencer) Notes() []float64 {
	p := s.notes.Load()
	if p == nil {
		return nil
	}
	out := make([]float64, len(*p))
	copy(out, *p)
	return out
}

// SetNotes replaces the sequence. Safe to call while audio is running.
func (s *StepSequencer) SetNotes(notes []float64) {
	cp := make([]float64, len(notes))
	copy(cp, notes)
	s.notes.Store(&cp)
}

func (s *StepSequencer) SetBPM(bpm float64)      { s.bpm.Set(bpm) }
func (s *StepSequencer) SetGateLength(v float64) { s.gateLength.Set(v) }

func (s *StepSequencer) InputSignal(port string) (synth.SignalType, bool) {
	switch port {
	case "clock", "reset":
		return synth.SignalGate, true
	}
	return synth.SignalGate, false
}

func (s *StepSequencer) OutputSignal(port string) (synth.SignalType, bool) {
	switch port {
	case "cv":
		return synth.SignalCV, true
	case "gate", "trig":
		return synth.SignalGate, true
	}
	return synth.SignalCV, false
}

func (s *StepSequencer) Process(numSamples int) {
	p := s.notes.Load()
	if p == nil || len(*p) == 0 {
		for i := 0; i < numSamples; i++ {
			s.cvOut[i], s.gateOut[i], s.trigOut[i] = 0, 0, 0
		}
		return
	}
	notes := *p
	bpm := s.bpm.Get()
	gateLen := s.gateLength.Get()
	inc := (bpm / 60.0) * 4.0 / SampleRate
	extClocked := s.clockIn.IsPatched()

	for i := 0; i < numSamples; i++ {
		reset := s.resetIn.Sum(i, 0.0)
		if reset > 0.5 && s.lastReset <= 0.5 {
			s.step = -1
			s.phase = 0
			s.newStep = true
		}
		s.lastReset = reset

		var gateHigh bool
		trig := 0.0
		if extClocked {
			clk := s.clockIn.Sum(i, 0.0)
			if clk > 0.5 && s.lastClock <= 0.5 {
				s.step = (s.step + 1) % len(notes)
				trig = 1.0
			}
			s.lastClock = clk
			gateHigh = clk > 0.5
		} else {
			if s.step < 0 {
				s.step = 0
				s.newStep = true
			}
			if s.newStep {
				trig = 1.0
				s.newStep = false
			}
			gateHigh = s.phase < gateLen
			s.phase += inc
			if s.phase >= 1.0 {
				s.phase -= 1.0
				s.step = (s.step + 1) % len(notes)
				s.newStep = true
			}
		}
		if s.step < 0 {
			s.step = 0
		}
		s.cvOut[i] = notes[s.step]
		if gateHigh {
			s.gateOut[i] = 1.0
		} else {
			s.gateOut[i] = 0.0
		}
		s.trigOut[i] = trig
	}
}

// GenerateEuclidean distributes hits as evenly as possible over steps and
// rotates the result. E(3,8) yields "x..x..x." (the Cuban tresillo).
func GenerateEuclidean(hits, steps, rotation int) []bool {
	if steps <= 0 {
		return []bool{}
	}
	if hits < 0 {
		hits = 0
	} else if hits > steps {
		hits = steps
	}
	pattern := make([]bool, steps)
	for i := 0; i < steps; i++ {
		pattern[i] = (i*hits)%steps < hits
	}
	if rotation == 0 {
		return pattern
	}
	rotated := make([]bool, steps)
	for i := 0; i < steps; i++ {
		src := ((i-rotation)%steps + steps) % steps
		rotated[i] = pattern[src]
	}
	return rotated
}

// EuclideanSeq generates Euclidean rhythms with an internal BPM clock or an
// external clock input. Outputs: gate, inv (fires on rests), accent (step 0).
type EuclideanSeq struct {
	id         string
	bpm        *synth.Knob
	gateLength *synth.Knob
	hits       atomic.Int32
	steps      atomic.Int32
	rotation   atomic.Int32
	pattern    atomic.Pointer[[]bool]

	phase     float64
	step      int
	lastClock float64

	clockIn   synth.InputPort
	gateOut   []float64
	invOut    []float64
	accentOut []float64
}

// NewEuclideanSeq creates a Euclidean sequencer for E(hits, steps) rotated by
// rotation.
func NewEuclideanSeq(id string, bpm float64, hits, steps, rotation int) *EuclideanSeq {
	e := &EuclideanSeq{
		id:         id,
		bpm:        synth.NewKnob(bpm, 20.0, 300.0),
		gateLength: synth.NewKnob(0.4, 0.05, 0.95),
		step:       -1,
		gateOut:    make([]float64, BlockSize),
		invOut:     make([]float64, BlockSize),
		accentOut:  make([]float64, BlockSize),
	}
	e.SetPattern(hits, steps, rotation)
	return e
}

func (e *EuclideanSeq) ID() string { return e.id }

func (e *EuclideanSeq) GetOutput(port string) []float64 {
	switch port {
	case "inv", "inverted":
		return e.invOut
	case "accent":
		return e.accentOut
	case "gate", "trig", "out":
		return e.gateOut
	}
	return nil
}

func (e *EuclideanSeq) InputPorts() []string  { return []string{"clock"} }
func (e *EuclideanSeq) OutputPorts() []string { return []string{"gate", "inv", "accent"} }

func (e *EuclideanSeq) AddInput(port string, buf []float64) {
	if port == "clock" || port == "trig" || port == "trigger" {
		e.clockIn.AddCable(buf)
	}
}

func (e *EuclideanSeq) ClearInputs() { e.clockIn.Clear() }

func (e *EuclideanSeq) ModuleType() string   { return "EuclideanSeq" }
func (e *EuclideanSeq) MermaidShape() string { return "[[%s]]" }

func (e *EuclideanSeq) GetParams() map[string]any {
	return map[string]any{
		"bpm":        e.bpm.Get(),
		"gateLength": e.gateLength.Get(),
		"hits":       int(e.hits.Load()),
		"steps":      int(e.steps.Load()),
		"rotation":   int(e.rotation.Load()),
	}
}

func (e *EuclideanSeq) SetParams(p map[string]any) {
	e.bpm.Set(paramFloat(p, "bpm", e.bpm.Get()))
	e.gateLength.Set(paramFloat(p, "gateLength", e.gateLength.Get()))
	hits := paramInt(p, "hits", int(e.hits.Load()))
	steps := paramInt(p, "steps", int(e.steps.Load()))
	rotation := paramInt(p, "rotation", int(e.rotation.Load()))
	e.SetPattern(hits, steps, rotation)
}

func (e *EuclideanSeq) ParamRange(key string) (float64, float64, bool) {
	if lo, hi, ok := rangeOf(e.bpm, key, "bpm"); ok {
		return lo, hi, true
	}
	return rangeOf(e.gateLength, key, "gateLength")
}

// SetPattern rebuilds the Euclidean pattern. Safe for live use.
func (e *EuclideanSeq) SetPattern(hits, steps, rotation int) {
	if steps < 1 {
		steps = 1
	}
	if hits < 0 {
		hits = 0
	}
	if hits > steps {
		hits = steps
	}
	e.hits.Store(int32(hits))
	e.steps.Store(int32(steps))
	e.rotation.Store(int32(rotation))
	pat := GenerateEuclidean(hits, steps, rotation)
	e.pattern.Store(&pat)
}

func (e *EuclideanSeq) Pattern() []bool {
	p := e.pattern.Load()
	if p == nil {
		return nil
	}
	out := make([]bool, len(*p))
	copy(out, *p)
	return out
}

func (e *EuclideanSeq) SetBPM(bpm float64)      { e.bpm.Set(bpm) }
func (e *EuclideanSeq) SetGateLength(v float64) { e.gateLength.Set(v) }

func (e *EuclideanSeq) InputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalGate, true
}

func (e *EuclideanSeq) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalGate, true
}

func (e *EuclideanSeq) Process(numSamples int) {
	p := e.pattern.Load()
	if p == nil || len(*p) == 0 {
		for i := 0; i < numSamples; i++ {
			e.gateOut[i], e.invOut[i], e.accentOut[i] = 0, 0, 0
		}
		return
	}
	pattern := *p
	bpm := e.bpm.Get()
	gateLen := e.gateLength.Get()
	inc := (bpm / 60.0) * 4.0 / SampleRate
	extClocked := e.clockIn.IsPatched()

	for i := 0; i < numSamples; i++ {
		var gateHigh bool
		if extClocked {
			clk := e.clockIn.Sum(i, 0.0)
			if clk > 0.5 && e.lastClock <= 0.5 {
				e.step = (e.step + 1) % len(pattern)
			}
			e.lastClock = clk
			gateHigh = clk > 0.5
		} else {
			if e.step < 0 {
				e.step = 0
			}
			gateHigh = e.phase < gateLen
			e.phase += inc
			if e.phase >= 1.0 {
				e.phase -= 1.0
				e.step = (e.step + 1) % len(pattern)
			}
		}
		if e.step < 0 {
			e.step = 0
		}
		active := pattern[e.step]
		if gateHigh && active {
			e.gateOut[i] = 1.0
		} else {
			e.gateOut[i] = 0.0
		}
		if gateHigh && !active {
			e.invOut[i] = 1.0
		} else {
			e.invOut[i] = 0.0
		}
		if gateHigh && e.step == 0 && active {
			e.accentOut[i] = 1.0
		} else {
			e.accentOut[i] = 0.0
		}
	}
}

// ClockDivMult derives divided and multiplied clock outputs from a master
// clock input. Divisions are edge-counted; multiplications measure the master
// period between rising edges and subdivide it.
type ClockDivMult struct {
	id        string
	lastClock float64
	tickCount uint64

	samplesSinceTick int
	measuredPeriod   int
	hasPeriod        bool

	clockIn  synth.InputPort
	div2Out  []float64
	div3Out  []float64
	div4Out  []float64
	div8Out  []float64
	mult2Out []float64
	mult3Out []float64
	mult4Out []float64
}

// NewClockDivMult creates a clock divider/multiplier.
func NewClockDivMult(id string) *ClockDivMult {
	return &ClockDivMult{
		id:       id,
		div2Out:  make([]float64, BlockSize),
		div3Out:  make([]float64, BlockSize),
		div4Out:  make([]float64, BlockSize),
		div8Out:  make([]float64, BlockSize),
		mult2Out: make([]float64, BlockSize),
		mult3Out: make([]float64, BlockSize),
		mult4Out: make([]float64, BlockSize),
	}
}

func (c *ClockDivMult) ID() string { return c.id }

func (c *ClockDivMult) GetOutput(port string) []float64 {
	switch port {
	case "div2", "/2":
		return c.div2Out
	case "div3", "/3":
		return c.div3Out
	case "div4", "/4":
		return c.div4Out
	case "div8", "/8":
		return c.div8Out
	case "mult2", "x2":
		return c.mult2Out
	case "mult3", "x3":
		return c.mult3Out
	case "mult4", "x4":
		return c.mult4Out
	}
	return nil
}

func (c *ClockDivMult) InputPorts() []string {
	return []string{"clock"}
}

func (c *ClockDivMult) OutputPorts() []string {
	return []string{"div2", "div3", "div4", "div8", "mult2", "mult3", "mult4"}
}

func (c *ClockDivMult) AddInput(port string, buf []float64) {
	if port == "clock" || port == "in" || port == "trig" {
		c.clockIn.AddCable(buf)
	}
}

func (c *ClockDivMult) ClearInputs() { c.clockIn.Clear() }

func (c *ClockDivMult) ModuleType() string        { return "ClockDivMult" }
func (c *ClockDivMult) MermaidShape() string      { return "{%s}" }
func (c *ClockDivMult) GetParams() map[string]any { return nil }
func (c *ClockDivMult) SetParams(map[string]any)  {}

func (c *ClockDivMult) InputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalGate, true
}

func (c *ClockDivMult) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalGate, true
}

func multPulse(elapsed, period, mult int) float64 {
	if period <= 0 {
		return 0.0
	}
	subPeriod := float64(period) / float64(mult)
	posInSub := math.Mod(float64(elapsed), subPeriod)
	if float64(elapsed) < float64(period)*1.25 && posInSub < subPeriod*0.5 {
		return 1.0
	}
	return 0.0
}

func (c *ClockDivMult) Process(numSamples int) {
	for i := 0; i < numSamples; i++ {
		clk := c.clockIn.Sum(i, 0.0)
		clkHigh := clk > 0.5

		if clkHigh && c.lastClock <= 0.5 {
			if c.samplesSinceTick > 0 {
				c.measuredPeriod = c.samplesSinceTick
				c.hasPeriod = true
			}
			c.samplesSinceTick = 0
			c.tickCount++
		}
		c.lastClock = clk

		if clkHigh && c.tickCount%2 == 1 {
			c.div2Out[i] = 1.0
		} else {
			c.div2Out[i] = 0.0
		}
		if clkHigh && c.tickCount%3 == 1 {
			c.div3Out[i] = 1.0
		} else {
			c.div3Out[i] = 0.0
		}
		if clkHigh && c.tickCount%4 == 1 {
			c.div4Out[i] = 1.0
		} else {
			c.div4Out[i] = 0.0
		}
		if clkHigh && c.tickCount%8 == 1 {
			c.div8Out[i] = 1.0
		} else {
			c.div8Out[i] = 0.0
		}

		if c.hasPeriod {
			c.mult2Out[i] = multPulse(c.samplesSinceTick, c.measuredPeriod, 2)
			c.mult3Out[i] = multPulse(c.samplesSinceTick, c.measuredPeriod, 3)
			c.mult4Out[i] = multPulse(c.samplesSinceTick, c.measuredPeriod, 4)
		} else if clkHigh {
			c.mult2Out[i] = 1.0
			c.mult3Out[i] = 1.0
			c.mult4Out[i] = 1.0
		} else {
			c.mult2Out[i] = 0.0
			c.mult3Out[i] = 0.0
			c.mult4Out[i] = 0.0
		}
		c.samplesSinceTick++
	}
}

type voiceSlot struct {
	voct   float64
	gate   float64
	active bool
	age    uint64
}

// PolyAllocator distributes notes across N monophonic voice slots. Each voice
// exposes a "voct_<i>" and "gate_<i>" output pair.
type PolyAllocator struct {
	id        string
	numVoices int
	mu        sync.Mutex
	voices    []voiceSlot
	age       uint64

	notesIn  synth.InputPort // virtual ordering input
	voctOuts [][]float64
	gateOuts [][]float64
}

// NewPolyAllocator creates an allocator with numVoices voices (clamped to
// 1..16).
func NewPolyAllocator(id string, numVoices int) *PolyAllocator {
	if numVoices < 1 {
		numVoices = 1
	} else if numVoices > 16 {
		numVoices = 16
	}
	p := &PolyAllocator{
		id:        id,
		numVoices: numVoices,
		voices:    make([]voiceSlot, numVoices),
		voctOuts:  make([][]float64, numVoices),
		gateOuts:  make([][]float64, numVoices),
	}
	for i := 0; i < numVoices; i++ {
		p.voctOuts[i] = make([]float64, BlockSize)
		p.gateOuts[i] = make([]float64, BlockSize)
	}
	return p
}

func (p *PolyAllocator) ID() string     { return p.id }
func (p *PolyAllocator) NumVoices() int { return p.numVoices }

func (p *PolyAllocator) GetOutput(port string) []float64 {
	for i := 0; i < p.numVoices; i++ {
		if port == fmt.Sprintf("voct_%d", i) {
			return p.voctOuts[i]
		}
		if port == fmt.Sprintf("gate_%d", i) {
			return p.gateOuts[i]
		}
	}
	return nil
}

func (p *PolyAllocator) InputPorts() []string { return []string{"notes"} }
func (p *PolyAllocator) OutputPorts() []string {
	out := make([]string, 0, p.numVoices*2)
	for i := 0; i < p.numVoices; i++ {
		out = append(out, fmt.Sprintf("voct_%d", i), fmt.Sprintf("gate_%d", i))
	}
	return out
}

func (p *PolyAllocator) AddInput(port string, buf []float64) {
	if port == "notes" {
		p.notesIn.AddCable(buf) // virtual: no audio data, only ordering
	}
}

func (p *PolyAllocator) ClearInputs() { p.notesIn.Clear() }

func (p *PolyAllocator) ModuleType() string   { return "PolyAllocator" }
func (p *PolyAllocator) MermaidShape() string { return "{{%s}}" }

func (p *PolyAllocator) GetParams() map[string]any {
	return map[string]any{"voices": p.numVoices}
}

func (p *PolyAllocator) SetParams(map[string]any) {}

func (p *PolyAllocator) InputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalCV, true
}

func (p *PolyAllocator) OutputSignal(port string) (synth.SignalType, bool) {
	for i := 0; i < p.numVoices; i++ {
		if port == fmt.Sprintf("gate_%d", i) {
			return synth.SignalGate, true
		}
		if port == fmt.Sprintf("voct_%d", i) {
			return synth.SignalCV, true
		}
	}
	return synth.SignalCV, false
}

func (p *PolyAllocator) noteOnLocked(voct float64) {
	chosen := -1
	for i := range p.voices {
		if !p.voices[i].active {
			chosen = i
			break
		}
	}
	if chosen == -1 {
		// Steal the oldest active voice.
		chosen = 0
		for i := range p.voices {
			if p.voices[i].age < p.voices[chosen].age {
				chosen = i
			}
		}
	}
	p.age++
	p.voices[chosen] = voiceSlot{voct: voct, gate: 1.0, active: true, age: p.age}
}

func (p *PolyAllocator) noteOffLocked(voct float64) {
	oldest := -1
	for i := range p.voices {
		v := &p.voices[i]
		if v.active && math.Abs(v.voct-voct) < 1e-6 {
			if oldest == -1 || v.age < p.voices[oldest].age {
				oldest = i
			}
		}
	}
	if oldest >= 0 {
		p.voices[oldest].gate = 0.0
		p.voices[oldest].active = false
	}
}

// NoteOn assigns voct to a free voice, stealing the oldest if all are busy.
func (p *PolyAllocator) NoteOn(voct float64) {
	p.mu.Lock()
	p.noteOnLocked(voct)
	p.mu.Unlock()
}

// NoteOff releases the voice playing voct.
func (p *PolyAllocator) NoteOff(voct float64) {
	p.mu.Lock()
	p.noteOffLocked(voct)
	p.mu.Unlock()
}

// NoteOffAll releases every voice.
func (p *PolyAllocator) NoteOffAll() {
	p.mu.Lock()
	for i := range p.voices {
		p.voices[i].gate = 0.0
		p.voices[i].active = false
	}
	p.mu.Unlock()
}

// PlayChord releases all voices and assigns every note in the chord.
func (p *PolyAllocator) PlayChord(notes []float64) {
	p.mu.Lock()
	for i := range p.voices {
		p.voices[i].gate = 0.0
		p.voices[i].active = false
	}
	for _, n := range notes {
		p.noteOnLocked(n)
	}
	p.mu.Unlock()
}

func (p *PolyAllocator) Process(numSamples int) {
	p.mu.Lock()
	for i := 0; i < p.numVoices; i++ {
		vo := p.voices[i].voct
		ga := p.voices[i].gate
		voct := p.voctOuts[i]
		gate := p.gateOuts[i]
		for s := 0; s < numSamples; s++ {
			voct[s] = vo
			gate[s] = ga
		}
	}
	p.mu.Unlock()
}

// SeqMode selects how ChordSequencer plays its progression.
type SeqMode int

const (
	// ModeChord triggers whole chords at each chord boundary.
	ModeChord SeqMode = iota
	// ModeArp plays chord tones one at a time in 16th notes.
	ModeArp
	// ModeArpDown plays chord tones descending in 16th notes.
	ModeArpDown
)

// ChordSequencer drives a PolyAllocator with a chord progression. It has no
// audio output; connect its virtual "notes" output to the allocator's "notes"
// input to enforce processing order.
type ChordSequencer struct {
	id     string
	bpm    *synth.Knob
	beats  *synth.Knob
	chords atomic.Pointer[[][]float64]
	mode   atomic.Int32
	target atomic.Pointer[PolyAllocator]

	chordIdx int
	arpIdx   int
	pos      int // samples elapsed in the current chord
}

// NewChordSequencer creates a chord sequencer at bpm. Each chord lasts
// beatsPerChord beats (4 = one 4/4 bar).
func NewChordSequencer(id string, bpm float64, chords [][]float64, mode SeqMode, beatsPerChord float64) *ChordSequencer {
	cs := &ChordSequencer{
		id:       id,
		bpm:      synth.NewKnob(bpm, 20.0, 300.0),
		beats:    synth.NewKnob(beatsPerChord, 1.0, 16.0),
		chordIdx: -1,
	}
	cs.SetChords(chords)
	cs.SetMode(mode)
	return cs
}

func (cs *ChordSequencer) ID() string                      { return cs.id }
func (cs *ChordSequencer) GetOutput(port string) []float64 { return nil }

func (cs *ChordSequencer) InputPorts() []string  { return nil }
func (cs *ChordSequencer) OutputPorts() []string { return []string{"notes"} }

func (cs *ChordSequencer) ModuleType() string   { return "ChordSequencer" }
func (cs *ChordSequencer) MermaidShape() string { return "{{%s}}" }

func (cs *ChordSequencer) SetTarget(a *PolyAllocator) { cs.target.Store(a) }
func (cs *ChordSequencer) Target() *PolyAllocator     { return cs.target.Load() }
func (cs *ChordSequencer) SetMode(m SeqMode)          { cs.mode.Store(int32(m)) }
func (cs *ChordSequencer) GetMode() SeqMode           { return SeqMode(cs.mode.Load()) }
func (cs *ChordSequencer) SetBPM(bpm float64)         { cs.bpm.Set(bpm) }

func (cs *ChordSequencer) SetChords(chords [][]float64) {
	cp := make([][]float64, len(chords))
	for i := range chords {
		cp[i] = append([]float64(nil), chords[i]...)
	}
	cs.chords.Store(&cp)
}

func (cs *ChordSequencer) Chords() [][]float64 {
	p := cs.chords.Load()
	if p == nil {
		return nil
	}
	out := make([][]float64, len(*p))
	for i := range *p {
		out[i] = append([]float64(nil), (*p)[i]...)
	}
	return out
}

func (cs *ChordSequencer) GetParams() map[string]any {
	params := map[string]any{
		"bpm":    cs.bpm.Get(),
		"beats":  cs.beats.Get(),
		"chords": cs.Chords(),
		"mode":   int(cs.GetMode()),
	}
	if t := cs.target.Load(); t != nil {
		params["target"] = t.ID()
	}
	return params
}

func (cs *ChordSequencer) SetParams(p map[string]any) {
	cs.bpm.Set(paramFloat(p, "bpm", cs.bpm.Get()))
	cs.beats.Set(paramFloat(p, "beats", cs.beats.Get()))
	if chords := paramFloatMatrix(p, "chords", nil); chords != nil {
		cs.SetChords(chords)
	}
	cs.SetMode(SeqMode(paramInt(p, "mode", int(cs.GetMode()))))
}

func (cs *ChordSequencer) ParamRange(key string) (float64, float64, bool) {
	if lo, hi, ok := rangeOf(cs.bpm, key, "bpm"); ok {
		return lo, hi, true
	}
	return rangeOf(cs.beats, key, "beats")
}

// LinkPreset resolves the allocator referenced by a saved preset.
func (cs *ChordSequencer) LinkPreset(resolve func(id string) synth.Module, targetID string) error {
	m := resolve(targetID)
	if m == nil {
		return fmt.Errorf("chord sequencer target %q not found", targetID)
	}
	a, ok := m.(*PolyAllocator)
	if !ok {
		return fmt.Errorf("chord sequencer target %q is not a PolyAllocator", targetID)
	}
	cs.SetTarget(a)
	return nil
}

func (cs *ChordSequencer) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalCV, true
}

func (cs *ChordSequencer) Process(numSamples int) {
	target := cs.target.Load()
	if target == nil {
		return
	}
	p := cs.chords.Load()
	if p == nil || len(*p) == 0 {
		return
	}
	chords := *p
	bpm := cs.bpm.Get()
	beats := cs.beats.Get()
	chordSamples := int(math.Round(beats * 60.0 / bpm * SampleRate))
	if chordSamples < 16 {
		chordSamples = 16
	}
	stepSamples := int(math.Round(60.0 / bpm * SampleRate / 4.0)) // 16th note
	if stepSamples < 1 {
		stepSamples = 1
	}
	mode := cs.GetMode()

	for i := 0; i < numSamples; i++ {
		if cs.pos == 0 {
			cs.chordIdx = (cs.chordIdx + 1) % len(chords)
			cs.arpIdx = 0
			chord := chords[cs.chordIdx]
			switch mode {
			case ModeChord:
				target.PlayChord(chord)
			case ModeArp, ModeArpDown:
				cs.triggerArp(target, chord, mode)
			}
		} else if (mode == ModeArp || mode == ModeArpDown) && cs.pos%stepSamples == 0 {
			cs.triggerArp(target, chords[cs.chordIdx], mode)
		}
		cs.pos++
		if cs.pos >= chordSamples {
			cs.pos = 0
		}
	}
}

func (cs *ChordSequencer) triggerArp(target *PolyAllocator, chord []float64, mode SeqMode) {
	if len(chord) == 0 {
		return
	}
	var idx int
	if mode == ModeArpDown {
		idx = len(chord) - 1 - (cs.arpIdx % len(chord))
	} else {
		idx = cs.arpIdx % len(chord)
	}
	cs.arpIdx++
	target.NoteOffAll()
	target.NoteOn(chord[idx])
}

// VoiceOut describes one voice's audio output produced by BuildPolySynth.
type VoiceOut struct {
	Module synth.Module
	Port   string
}

// VoiceBuilder wires one voice subgraph. It receives the allocator and the
// port names ("voct_<i>", "gate_<i>") it should connect to, and returns the
// module/port that produces the voice's audio output.
type VoiceBuilder func(pb *synth.PatchBay, alloc *PolyAllocator, idx int, voctPort, gatePort string) (out synth.Module, outPort string, err error)

// BuildPolySynth stamps out one voice subgraph per allocator voice using
// builder and returns the per-voice audio outputs.
func BuildPolySynth(pb *synth.PatchBay, alloc *PolyAllocator, builder VoiceBuilder) ([]VoiceOut, error) {
	if pb == nil || alloc == nil || builder == nil {
		return nil, errors.New("modules: BuildPolySynth requires patch bay, allocator and builder")
	}
	outs := make([]VoiceOut, alloc.NumVoices())
	for i := 0; i < alloc.NumVoices(); i++ {
		voctPort := fmt.Sprintf("voct_%d", i)
		gatePort := fmt.Sprintf("gate_%d", i)
		m, p, err := builder(pb, alloc, i, voctPort, gatePort)
		if err != nil {
			return nil, err
		}
		if m == nil {
			return nil, fmt.Errorf("modules: voice %d builder returned nil module", i)
		}
		outs[i] = VoiceOut{Module: m, Port: p}
	}
	return outs, nil
}
