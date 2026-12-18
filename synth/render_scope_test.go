package synth

import (
	"bytes"
	"encoding/binary"
	"io"
	"math"
	"testing"
)

type sineMod struct {
	id    string
	out   []float64
	phase float64
	freq  float64
	amp   float64
}

func (s *sineMod) ID() string { return s.id }
func (s *sineMod) Process(n int) {
	for i := 0; i < n; i++ {
		s.out[i] = s.amp * math.Sin(2*math.Pi*s.phase)
		s.phase += s.freq / SampleRate
		if s.phase >= 1 {
			s.phase -= 1
		}
	}
}
func (s *sineMod) GetOutput(port string) []float64 { return s.out }

func TestScopeTapSnapshotAndSpectrum(t *testing.T) {
	pb := NewPatchBayWithRegistry(NewRegistry())
	src := &sineMod{id: "Sine", out: make([]float64, BlockSize), freq: 1000, amp: 1.0}
	scope := NewScopeTap("Scope")
	if err := pb.Add(src); err != nil {
		t.Fatal(err)
	}
	if err := pb.Add(scope); err != nil {
		t.Fatal(err)
	}
	if err := pb.Connect("Sine", "out", "Scope", "mono"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 80; i++ {
		pb.ProcessBlock(BlockSize)
	}

	snap := scope.Snapshot()
	if len(snap.Left) != ScopeWindow || len(snap.Right) != ScopeWindow || len(snap.Mono) != ScopeWindow {
		t.Fatalf("snapshot lengths = %d/%d/%d", len(snap.Left), len(snap.Right), len(snap.Mono))
	}
	if math.Abs(snap.PeakL-1.0) > 0.02 || math.Abs(snap.PeakR-1.0) > 0.02 {
		t.Fatalf("peaks = %v/%v, want ~1", snap.PeakL, snap.PeakR)
	}
	if math.Abs(snap.RMSL-1.0/math.Sqrt2) > 0.05 {
		t.Fatalf("RMS = %v, want ~0.707", snap.RMSL)
	}

	// A 1 kHz sine should peak in the band containing 1 kHz.
	nyquist := SampleRate / 2
	wantBand := int(math.Log(1000.0/20.0) / math.Log(nyquist/20.0) * float64(SpectrumBands))
	best, bestVal := -1, -1.0
	for b, v := range snap.Bands {
		if v > bestVal {
			best, bestVal = b, v
		}
	}
	if best < wantBand-1 || best > wantBand+1 {
		t.Fatalf("spectrum peak at band %d, want near %d (bands %v)", best, wantBand, snap.Bands)
	}
	if bestVal < 0.7 {
		t.Fatalf("spectrum peak band value = %v, want > 0.7", bestVal)
	}
	if snap.Bands[0] > 0.3 || snap.Bands[SpectrumBands-1] > 0.3 {
		t.Fatalf("low/high bands unexpectedly hot: %v / %v", snap.Bands[0], snap.Bands[SpectrumBands-1])
	}

	// SnapshotInto reuses buffers.
	before := &snap.Left[0]
	var snap2 ScopeSnapshot
	snap2.Left = snap.Left
	snap2.Right = snap.Right
	snap2.Mono = snap.Mono
	scope.SnapshotInto(&snap2)
	if &snap2.Left[0] != before {
		t.Fatal("SnapshotInto reallocated an existing buffer")
	}
}

func TestScopeTapPushStereo(t *testing.T) {
	scope := NewScopeTap("Scope")
	left := make([]float64, BlockSize)
	right := make([]float64, BlockSize)
	for i := range left {
		left[i] = 0.5
		right[i] = -0.25
	}
	scope.PushStereo(left, right)
	snap := scope.Snapshot()
	last := ScopeWindow - 1
	if snap.Left[last] != 0.5 || snap.Right[last] != -0.25 || snap.Mono[last] != 0.125 {
		t.Fatalf("last sample = (%v,%v) mono=%v, want (0.5,-0.25) mono=0.125",
			snap.Left[last], snap.Right[last], snap.Mono[last])
	}
	if math.Abs(snap.PeakL-0.5) > 1e-9 || math.Abs(snap.PeakR-0.25) > 1e-9 {
		t.Fatalf("peaks = %v/%v, want 0.5/0.25", snap.PeakL, snap.PeakR)
	}
}

func TestScopeTapSilence(t *testing.T) {
	scope := NewScopeTap("Scope")
	scope.Process(BlockSize)
	snap := scope.Snapshot()
	if snap.PeakL != 0 || snap.RMSL != 0 {
		t.Fatalf("silent snapshot peak=%v rms=%v", snap.PeakL, snap.RMSL)
	}
	for b, v := range snap.Bands {
		if v != 0 {
			t.Fatalf("silent band %d = %v, want 0", b, v)
		}
	}
}

type stereoOutMod struct {
	id         string
	l, r       []float64
	valL, valR float64
}

func (s *stereoOutMod) ID() string { return s.id }
func (s *stereoOutMod) Process(n int) {
	for i := 0; i < n; i++ {
		s.l[i] = s.valL
		s.r[i] = s.valR
	}
}
func (s *stereoOutMod) GetOutput(port string) []float64 { return nil }
func (s *stereoOutMod) StereoOutput() ([]float64, []float64) {
	return s.l, s.r
}

func TestRenderToWAV(t *testing.T) {
	pb := NewPatchBayWithRegistry(NewRegistry())
	out := &stereoOutMod{
		id: "Out", l: make([]float64, BlockSize), r: make([]float64, BlockSize),
		valL: 0.5, valR: -0.5,
	}
	if err := pb.Add(out); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	if err := RenderToWAV(&buf, pb, out, 100); err != nil {
		t.Fatal(err)
	}
	data := buf.Bytes()
	if len(data) != 44+100*4 {
		t.Fatalf("WAV length = %d, want %d", len(data), 44+400)
	}
	if string(data[0:4]) != "RIFF" || string(data[8:12]) != "WAVE" || string(data[36:40]) != "data" {
		t.Fatalf("bad WAV header: %q", data[:44])
	}
	if got := binary.LittleEndian.Uint32(data[24:28]); got != uint32(SampleRate) {
		t.Fatalf("sample rate = %d, want %d", got, int(SampleRate))
	}
	if got := binary.LittleEndian.Uint16(data[22:24]); got != 2 {
		t.Fatalf("channels = %d, want 2", got)
	}
	if got := binary.LittleEndian.Uint32(data[40:44]); got != 400 {
		t.Fatalf("data size = %d, want 400", got)
	}
	l := int16(binary.LittleEndian.Uint16(data[44:46]))
	r := int16(binary.LittleEndian.Uint16(data[46:48]))
	if l != 16384 || r != -16384 {
		t.Fatalf("first frame = (%d,%d), want (16384,-16384)", l, r)
	}
}

func TestSynthReader(t *testing.T) {
	pb := NewPatchBayWithRegistry(NewRegistry())
	out := &stereoOutMod{
		id: "Out", l: make([]float64, BlockSize), r: make([]float64, BlockSize),
		valL: 1.0, valR: -1.0,
	}
	_ = pb.Add(out)
	reader := NewSynthReader(pb, out)
	buf := make([]byte, 16)
	n, err := io.ReadFull(reader, buf)
	if err != nil || n != 16 {
		t.Fatalf("ReadFull = %d, %v", n, err)
	}
	for i := 0; i < 4; i++ {
		l := int16(binary.LittleEndian.Uint16(buf[i*4:]))
		r := int16(binary.LittleEndian.Uint16(buf[i*4+2:]))
		if l != 32767 || r != -32768 {
			t.Fatalf("frame %d = (%d,%d), want (32767,-32768)", i, l, r)
		}
	}
	// A partial read across a block boundary must work.
	odd := make([]byte, 7)
	if n, err := io.ReadFull(reader, odd); err != nil || n != 7 {
		t.Fatalf("second ReadFull = %d, %v", n, err)
	}
}

func TestSynthReaderOnBlock(t *testing.T) {
	pb := NewPatchBayWithRegistry(NewRegistry())
	out := &stereoOutMod{
		id: "Out", l: make([]float64, BlockSize), r: make([]float64, BlockSize),
		valL: 0.25, valR: -0.5,
	}
	if err := pb.Add(out); err != nil {
		t.Fatal(err)
	}
	reader := NewSynthReader(pb, out)
	blocks := 0
	var gotL, gotR float64
	reader.OnBlock = func(l, r []float64) {
		blocks++
		if len(l) != BlockSize || len(r) != BlockSize {
			t.Errorf("OnBlock lengths = %d/%d, want %d", len(l), len(r), BlockSize)
		}
		gotL, gotR = l[len(l)-1], r[len(r)-1]
	}
	buf := make([]byte, 16)
	if _, err := io.ReadFull(reader, buf); err != nil {
		t.Fatalf("ReadFull: %v", err)
	}
	if blocks != 1 || gotL != 0.25 || gotR != -0.5 {
		t.Fatalf("OnBlock calls=%d last=(%v,%v), want 1 and (0.25,-0.5)", blocks, gotL, gotR)
	}
}

func TestFloatToPCM16(t *testing.T) {
	cases := []struct {
		in   float64
		want int16
	}{
		{0, 0}, {1, 32767}, {-1, -32768}, {2, 32767}, {-2, -32768},
		{math.NaN(), -32768}, {0.5, 16384}, {-0.5, -16384},
	}
	for _, c := range cases {
		if got := floatToPCM16(c.in); got != c.want {
			t.Errorf("floatToPCM16(%v) = %d, want %d", c.in, got, c.want)
		}
	}
}
