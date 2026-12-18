package modules

import (
	"fmt"
	"math"
	"strconv"
	"strings"
)

var naturalSemitone = map[byte]int{
	'C': 0, 'D': 2, 'E': 4, 'F': 5, 'G': 7, 'A': 9, 'B': 11,
}

// NoteToVOct converts a note name such as "A4", "F#3" or "Bb2" to 1V/Octave
// relative to A4 = 440 Hz = 0.0 V. Accidentals are octave-aware, so B#3 is
// C4 and Cb4 is B3. The octave defaults to 4 when omitted.
func NoteToVOct(note string) (float64, error) {
	s := strings.TrimSpace(note)
	if s == "" {
		return 0, fmt.Errorf("empty note string")
	}
	s = strings.ReplaceAll(s, "♯", "#")
	s = strings.ReplaceAll(s, "♭", "b")

	letter := s[0]
	if letter >= 'a' && letter <= 'z' {
		letter -= 'a' - 'A'
	}
	semi, ok := naturalSemitone[letter]
	if !ok {
		return 0, fmt.Errorf("invalid note root %q in %q", string(letter), note)
	}

	idx := 1
	for idx < len(s) && (s[idx] == '#' || s[idx] == 'b') {
		if s[idx] == '#' {
			semi++
		} else {
			semi--
		}
		idx++
	}

	octave := 4
	if idx < len(s) {
		rest := s[idx:]
		o, err := strconv.Atoi(rest)
		if err != nil {
			return 0, fmt.Errorf("invalid octave in note %q: %w", note, err)
		}
		octave = o
	}

	midiNote := (octave+1)*12 + semi
	return float64(midiNote-69) / 12.0, nil
}

// MustNotes converts note names to 1V/Oct, panicking on a typo. Use it when
// building patches where a bad note name is a programming error.
func MustNotes(notes ...string) []float64 {
	out := make([]float64, len(notes))
	for i, n := range notes {
		v, err := NoteToVOct(n)
		if err != nil {
			panic(err)
		}
		out[i] = v
	}
	return out
}

// NotesToVOct converts note names to 1V/Oct, returning the first error.
func NotesToVOct(notes ...string) ([]float64, error) {
	out := make([]float64, len(notes))
	for i, n := range notes {
		v, err := NoteToVOct(n)
		if err != nil {
			return nil, err
		}
		out[i] = v
	}
	return out, nil
}

// VOctToFreq converts a 1V/Oct value to Hz relative to A4 = 440 Hz.
func VOctToFreq(v float64) float64 {
	return 440.0 * math.Pow(2.0, v)
}

// FreqToVOct converts Hz to 1V/Oct relative to A4 = 440 Hz.
func FreqToVOct(hz float64) float64 {
	if hz <= 0 {
		return 0
	}
	return math.Log2(hz / 440.0)
}

var chordFormulas = map[string][]int{
	"":     {0, 4, 7},
	"maj":  {0, 4, 7},
	"m":    {0, 3, 7},
	"min":  {0, 3, 7},
	"dim":  {0, 3, 6},
	"aug":  {0, 4, 8},
	"sus2": {0, 2, 7},
	"sus4": {0, 5, 7},
	"6":    {0, 4, 7, 9},
	"m6":   {0, 3, 7, 9},
	"7":    {0, 4, 7, 10},
	"maj7": {0, 4, 7, 11},
	"m7":   {0, 3, 7, 10},
	"m7b5": {0, 3, 6, 10},
	"dim7": {0, 3, 6, 9},
	"9":    {0, 4, 7, 10, 14},
	"maj9": {0, 4, 7, 11, 14},
	"m9":   {0, 3, 7, 10, 14},
	"add9": {0, 4, 7, 14},
}

func normalizeQuality(q string) string {
	switch q {
	case "M":
		return "maj"
	case "M7":
		return "maj7"
	case "M9":
		return "maj9"
	case "min", "-":
		return "m"
	case "Δ", "∆":
		return "maj7"
	case "°", "o":
		return "dim"
	case "ø":
		return "m7b5"
	case "+":
		return "aug"
	}
	return q
}

// ChordToVOct parses chord symbols like "Am7", "Fmaj7", "Cmaj9" or "F#m7/3"
// (explicit octave 3) into a slice of 1V/Oct values. The default octave is 3.
func ChordToVOct(symbol string) ([]float64, error) {
	s := strings.TrimSpace(symbol)
	if s == "" {
		return nil, fmt.Errorf("empty chord symbol")
	}
	s = strings.ReplaceAll(s, "♯", "#")
	s = strings.ReplaceAll(s, "♭", "b")

	octave := 3
	if slash := strings.LastIndexByte(s, '/'); slash != -1 {
		oct, err := strconv.Atoi(s[slash+1:])
		if err != nil {
			return nil, fmt.Errorf("invalid octave in chord %q: %w", symbol, err)
		}
		octave = oct
		s = s[:slash]
	}
	if s == "" {
		return nil, fmt.Errorf("empty chord symbol")
	}

	letter := s[0]
	if letter >= 'a' && letter <= 'z' {
		letter -= 'a' - 'A'
	}
	root := string(letter)
	idx := 1
	for idx < len(s) && (s[idx] == '#' || s[idx] == 'b') {
		root += string(s[idx])
		idx++
	}
	if _, ok := naturalSemitone[letter]; !ok {
		return nil, fmt.Errorf("invalid chord root %q in %q", root, symbol)
	}

	quality := normalizeQuality(s[idx:])
	intervals, ok := chordFormulas[quality]
	if !ok {
		return nil, fmt.Errorf("unknown chord quality %q in %q", s[idx:], symbol)
	}
	rootVOct, err := NoteToVOct(fmt.Sprintf("%s%d", root, octave))
	if err != nil {
		return nil, err
	}
	notes := make([]float64, len(intervals))
	for i, semitones := range intervals {
		notes[i] = rootVOct + float64(semitones)/12.0
	}
	return notes, nil
}

// Progression converts chord symbols to a 2D slice ready for ChordSequencer.
// It panics on an invalid symbol; use ChordToVOct when handling user input.
func Progression(chords ...string) [][]float64 {
	prog := make([][]float64, len(chords))
	for i, c := range chords {
		notes, err := ChordToVOct(c)
		if err != nil {
			panic(err)
		}
		prog[i] = notes
	}
	return prog
}
