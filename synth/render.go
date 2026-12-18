package synth

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

// StereoOut is implemented by output modules that expose a stereo pair of
// buffers (for example modules.AudioOut).
type StereoOut interface {
	StereoOutput() (left, right []float64)
}

func writeWAVHeader(w io.Writer, numSamples int) error {
	const (
		numChannels   = 2
		bitsPerSample = 16
	)
	dataSize := uint32(numSamples * numChannels * bitsPerSample / 8)
	byteRate := uint32(SampleRate) * numChannels * bitsPerSample / 8
	blockAlign := uint16(numChannels * bitsPerSample / 8)

	var hdr [44]byte
	copy(hdr[0:4], "RIFF")
	binary.LittleEndian.PutUint32(hdr[4:8], 36+dataSize)
	copy(hdr[8:12], "WAVE")
	copy(hdr[12:16], "fmt ")
	binary.LittleEndian.PutUint32(hdr[16:20], 16) // PCM fmt chunk size
	binary.LittleEndian.PutUint16(hdr[20:22], 1)  // PCM format
	binary.LittleEndian.PutUint16(hdr[22:24], numChannels)
	binary.LittleEndian.PutUint32(hdr[24:28], uint32(SampleRate))
	binary.LittleEndian.PutUint32(hdr[28:32], byteRate)
	binary.LittleEndian.PutUint16(hdr[32:34], blockAlign)
	binary.LittleEndian.PutUint16(hdr[34:36], bitsPerSample)
	copy(hdr[36:40], "data")
	binary.LittleEndian.PutUint32(hdr[40:44], dataSize)
	_, err := w.Write(hdr[:])
	return err
}

func floatToPCM16(v float64) int16 {
	if math.IsNaN(v) || v <= -1 {
		return -32768
	}
	if v >= 1 {
		return 32767
	}
	return int16(math.Round(v * 32767.0))
}

// RenderToWAV renders numSamples frames of the patch to a 16-bit stereo WAV
// stream. It processes the graph in blocks, so it is safe to call on a patch
// that is not being played live. The patch is compiled automatically if
// needed.
func RenderToWAV(w io.Writer, pb *PatchBay, out StereoOut, numSamples int) error {
	if out == nil {
		return errors.New("synth: nil stereo output")
	}
	if numSamples < 0 {
		return errors.New("synth: negative sample count")
	}
	if err := writeWAVHeader(w, numSamples); err != nil {
		return err
	}
	buf := make([]byte, BlockSize*4)
	remaining := numSamples
	for remaining > 0 {
		n := remaining
		if n > BlockSize {
			n = BlockSize
		}
		pb.ProcessBlock(n)
		l, r := out.StereoOutput()
		if len(l) < n || len(r) < n {
			return fmt.Errorf("synth: stereo output buffers too short (%d/%d < %d)", len(l), len(r), n)
		}
		for i := 0; i < n; i++ {
			binary.LittleEndian.PutUint16(buf[i*4:], uint16(floatToPCM16(l[i])))
			binary.LittleEndian.PutUint16(buf[i*4+2:], uint16(floatToPCM16(r[i])))
		}
		if _, err := w.Write(buf[:n*4]); err != nil {
			return err
		}
		remaining -= n
	}
	return nil
}

// RenderToWAVFile renders the patch to a WAV file at path.
func RenderToWAVFile(path string, pb *PatchBay, out StereoOut, numSamples int) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	if err := RenderToWAV(f, pb, out, numSamples); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// RenderSeconds renders durationSec seconds of audio to a WAV stream.
func RenderSeconds(w io.Writer, pb *PatchBay, out StereoOut, durationSec float64) error {
	n := int(math.Round(durationSec * SampleRate))
	return RenderToWAV(w, pb, out, n)
}

// SynthReader adapts a patch bay to an io.Reader producing interleaved 16-bit
// stereo PCM, suitable for streaming playback through an audio library. Read
// never returns io.EOF; the synth runs until the reader is abandoned.
type SynthReader struct {
	pb     *PatchBay
	out    StereoOut
	buf    []byte
	off    int
	valid  int
	frames int // samples rendered into buf

	// OnBlock, when non-nil, is called with the freshly rendered stereo block
	// before it is encoded to PCM. It must not retain the slices or block for
	// long; typical uses are copying into a scope ring buffer. It is called
	// from the audio goroutine, so it must be safe for concurrent use with the
	// UI.
	OnBlock func(left, right []float64)
}

// NewSynthReader creates a streaming PCM reader with an internal block buffer.
func NewSynthReader(pb *PatchBay, out StereoOut) *SynthReader {
	return &SynthReader{
		pb:  pb,
		out: out,
		buf: make([]byte, BlockSize*4),
	}
}

// Read fills p with interleaved 16-bit stereo PCM. It only returns an error
// when the underlying output is invalid.
func (r *SynthReader) Read(p []byte) (int, error) {
	if r.out == nil {
		return 0, errors.New("synth: nil stereo output")
	}
	written := 0
	for written < len(p) {
		if r.off >= r.valid {
			r.pb.ProcessBlock(BlockSize)
			l, rr := r.out.StereoOutput()
			n := BlockSize
			if len(l) < n {
				n = len(l)
			}
			if len(rr) < n {
				n = len(rr)
			}
			if n <= 0 {
				return written, errors.New("synth: stereo output buffers are empty")
			}
			if r.OnBlock != nil {
				r.OnBlock(l[:n], rr[:n])
			}
			for i := 0; i < n; i++ {
				binary.LittleEndian.PutUint16(r.buf[i*4:], uint16(floatToPCM16(l[i])))
				binary.LittleEndian.PutUint16(r.buf[i*4+2:], uint16(floatToPCM16(rr[i])))
			}
			r.off = 0
			r.valid = n * 4
			r.frames += n
		}
		n := copy(p[written:], r.buf[r.off:r.valid])
		r.off += n
		written += n
	}
	return written, nil
}
