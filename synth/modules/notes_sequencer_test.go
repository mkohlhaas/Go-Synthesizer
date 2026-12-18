package modules

import (
	"math"
	"testing"
)

func almost(a, b float64) bool { return math.Abs(a-b) < 1e-9 }

func TestNoteToVOct(t *testing.T) {
	cases := []struct {
		note string
		want float64
	}{
		{"A4", 0},
		{"C4", -0.75},
		{"F#3", -1.25},
		{"Bb2", -23.0 / 12.0},
		{"B#3", -0.75},        // B#3 == C4
		{"Cb4", -10.0 / 12.0}, // Cb4 == B3
		{"E#4", -4.0 / 12.0},
		{"Fb4", -5.0 / 12.0},
		{"A", 0},  // default octave 4
		{"a4", 0}, // lowercase
		{"C5", 0.25},
		{"C-1", -5.75},
		{"F♯3", -1.25},
		{"B♭2", -23.0 / 12.0},
	}
	for _, c := range cases {
		got, err := NoteToVOct(c.note)
		if err != nil {
			t.Errorf("NoteToVOct(%q) error: %v", c.note, err)
			continue
		}
		if !almost(got, c.want) {
			t.Errorf("NoteToVOct(%q) = %v, want %v", c.note, got, c.want)
		}
	}

	for _, bad := range []string{"", "   ", "H4", "Cx4", "A4x", "1", "#4"} {
		if _, err := NoteToVOct(bad); err == nil {
			t.Errorf("NoteToVOct(%q) succeeded, want error", bad)
		}
	}

	if got := VOctToFreq(0); !almost(got, 440) {
		t.Errorf("VOctToFreq(0) = %v, want 440", got)
	}
	if got := VOctToFreq(1); !almost(got, 880) {
		t.Errorf("VOctToFreq(1) = %v, want 880", got)
	}
	if got := FreqToVOct(220); !almost(got, -1) {
		t.Errorf("FreqToVOct(220) = %v, want -1", got)
	}
}

func TestChordToVOct(t *testing.T) {
	am7, err := ChordToVOct("Am7")
	if err != nil {
		t.Fatal(err)
	}
	root, _ := NoteToVOct("A3")
	want := []float64{root, root + 3.0/12, root + 7.0/12, root + 10.0/12}
	if len(am7) != len(want) {
		t.Fatalf("Am7 len = %d, want %d", len(am7), len(want))
	}
	for i := range want {
		if !almost(am7[i], want[i]) {
			t.Errorf("Am7[%d] = %v, want %v", i, am7[i], want[i])
		}
	}

	fsharp, err := ChordToVOct("F#m7/3")
	if err != nil {
		t.Fatal(err)
	}
	rootFS, _ := NoteToVOct("F#3")
	if !almost(fsharp[0], rootFS) || !almost(fsharp[3], rootFS+10.0/12) {
		t.Errorf("F#m7/3 = %v, want root %v + m7", fsharp, rootFS)
	}

	cmaj9, err := ChordToVOct("Cmaj9")
	if err != nil {
		t.Fatal(err)
	}
	rootC, _ := NoteToVOct("C3")
	if len(cmaj9) != 5 || !almost(cmaj9[4], rootC+14.0/12) {
		t.Errorf("Cmaj9 = %v, want 5 notes ending at %v", cmaj9, rootC+14.0/12)
	}

	for _, bad := range []string{"", "Hm7", "Cmystery", "Am7/x", "Cmaj7/"} {
		if _, err := ChordToVOct(bad); err == nil {
			t.Errorf("ChordToVOct(%q) succeeded, want error", bad)
		}
	}

	prog := Progression("Am7", "Fmaj7", "Cmaj9", "G6")
	if len(prog) != 4 || len(prog[0]) != 4 || len(prog[2]) != 5 {
		t.Errorf("Progression shape unexpected: %d chords", len(prog))
	}
}

func TestGenerateEuclidean(t *testing.T) {
	render := func(p []bool) string {
		out := make([]byte, len(p))
		for i, v := range p {
			if v {
				out[i] = 'x'
			} else {
				out[i] = '.'
			}
		}
		return string(out)
	}
	cases := []struct {
		hits, steps, rot int
		want             string
	}{
		{3, 8, 0, "x..x..x."},
		{5, 8, 0, "x.x.xx.x"},
		{3, 8, 1, ".x..x..x"},
		{4, 16, 0, "x...x...x...x..."},
		{0, 4, 0, "...."},
		{4, 4, 0, "xxxx"},
		{9, 8, 0, "xxxxxxxx"},
	}
	for _, c := range cases {
		got := render(GenerateEuclidean(c.hits, c.steps, c.rot))
		if got != c.want {
			t.Errorf("E(%d,%d) rot %d = %q, want %q", c.hits, c.steps, c.rot, got, c.want)
		}
	}
	if len(GenerateEuclidean(3, 0, 0)) != 0 {
		t.Error("steps=0 should return empty pattern")
	}
}

func TestEuclideanSeqTiming(t *testing.T) {
	e := NewEuclideanSeq("e", 120, 3, 8, 0)
	e.SetGateLength(0.4)
	var rises []int
	prev := 0.0
	const total = 44100 // 1 second = 8 sixteenth steps at 120 BPM
	for n := 0; n < total; n++ {
		e.Process(1)
		g := e.gateOut[0]
		if g > 0.5 && prev <= 0.5 {
			rises = append(rises, n)
		}
		prev = g
	}
	if len(rises) != 3 {
		t.Fatalf("gate rising edges = %v, want 3 (at steps 0,3,6)", rises)
	}
	step := 5512.5
	want := []int{0, int(3 * step), int(6 * step)}
	for i, w := range want {
		if diff := rises[i] - w; diff < -3 || diff > 3 {
			t.Errorf("rise %d at %d, want ~%d", i, rises[i], w)
		}
	}
}

func TestEuclideanSeqExternalClock(t *testing.T) {
	e := NewEuclideanSeq("e", 120, 4, 4, 0)
	// Clock buffer: one rising edge every 16 samples inside a 64-sample block.
	clk := make([]float64, BlockSize)
	for i := range clk {
		if i%16 < 8 {
			clk[i] = 1
		}
	}
	e.AddInput("clock", clk)
	e.Process(BlockSize)
	// Pattern is xxxx so gate follows the clock high phases.
	for i := 0; i < BlockSize; i++ {
		want := 0.0
		if i%16 < 8 {
			want = 1.0
		}
		if e.gateOut[i] != want {
			t.Fatalf("gateOut[%d] = %v, want %v", i, e.gateOut[i], want)
		}
	}
}

func TestClockDivMult(t *testing.T) {
	c := NewClockDivMult("c")
	clk := make([]float64, BlockSize)
	for i := range clk {
		if i < 32 {
			clk[i] = 1
		}
	}
	c.AddInput("clock", clk)

	// Block 1: tickCount becomes 1 -> div2/div3/div4/div8 all fire.
	c.Process(BlockSize)
	if c.div2Out[0] != 1 || c.div3Out[0] != 1 || c.div4Out[0] != 1 || c.div8Out[0] != 1 {
		t.Fatalf("first tick divisions = %v %v %v %v, want all 1", c.div2Out[0], c.div3Out[0], c.div4Out[0], c.div8Out[0])
	}
	// Block 2: tickCount=2 -> div2 does not fire, div3/div4/div8 do not either.
	c.Process(BlockSize)
	if c.div2Out[0] != 0 || c.div3Out[0] != 0 || c.div4Out[0] != 0 || c.div8Out[0] != 0 {
		t.Fatalf("second tick divisions = %v %v %v %v, want all 0", c.div2Out[0], c.div3Out[0], c.div4Out[0], c.div8Out[0])
	}
	// Block 3: tickCount=3 -> div2 fires, div3/div4/div8 don't.
	c.Process(BlockSize)
	if c.div2Out[0] != 1 || c.div3Out[0] != 0 || c.div4Out[0] != 0 {
		t.Fatalf("third tick divisions = %v %v %v, want 1 0 0", c.div2Out[0], c.div3Out[0], c.div4Out[0])
	}
	// Block 4: tickCount=4 -> only div3's next firing is at 7; nothing fires.
	c.Process(BlockSize)
	if c.div4Out[0] != 0 || c.div2Out[0] != 0 {
		t.Fatalf("fourth tick div4=%v div2=%v, want 0 0", c.div4Out[0], c.div2Out[0])
	}
	// Block 5: tickCount=5 -> div2 and div4 fire.
	c.Process(BlockSize)
	if c.div4Out[0] != 1 || c.div2Out[0] != 1 {
		t.Fatalf("fifth tick div4=%v div2=%v, want 1 1", c.div4Out[0], c.div2Out[0])
	}
	// After two ticks the period is 64 samples; mult2 fires 0..15 and 32..47.
	if c.mult2Out[0] != 1 || c.mult2Out[15] != 1 || c.mult2Out[16] != 0 || c.mult2Out[31] != 0 || c.mult2Out[32] != 1 {
		t.Fatalf("mult2 waveform unexpected at 0,15,16,31,32: %v %v %v %v %v",
			c.mult2Out[0], c.mult2Out[15], c.mult2Out[16], c.mult2Out[31], c.mult2Out[32])
	}
}

func TestStepSequencer(t *testing.T) {
	s := NewStepSequencer("s", 120, []float64{0, 1, 2, 3})
	s.SetGateLength(0.5)
	if s.cvOut[0] != 0 {
		// nothing processed yet
	}
	s.Process(1)
	if s.cvOut[0] != 0 || s.trigOut[0] != 1 || s.gateOut[0] != 1 {
		t.Fatalf("first sample cv=%v trig=%v gate=%v, want 0 1 1", s.cvOut[0], s.trigOut[0], s.gateOut[0])
	}
	// After one step (5512.5 samples) the pitch advances to 1.
	for i := 0; i < 5513; i++ {
		s.Process(1)
	}
	if s.cvOut[0] != 1 {
		t.Fatalf("after one step cv = %v, want 1", s.cvOut[0])
	}
	// External clock advances on rising edges.
	s2 := NewStepSequencer("s2", 120, []float64{10, 20, 30})
	clk := make([]float64, BlockSize)
	clk[0], clk[8] = 1, 1
	s2.AddInput("clock", clk)
	s2.Process(BlockSize)
	// First rising edge at sample 0 -> step 0 (cv 10); second at sample 8 -> step 1 (cv 20).
	if s2.cvOut[0] != 10 || s2.cvOut[8] != 20 {
		t.Fatalf("external clock cv = %v/%v, want 10/20", s2.cvOut[0], s2.cvOut[8])
	}
	if s2.trigOut[0] != 1 || s2.trigOut[8] != 1 || s2.trigOut[1] != 0 {
		t.Fatalf("external clock trig = %v/%v/%v, want 1/1/0", s2.trigOut[0], s2.trigOut[8], s2.trigOut[1])
	}
}
