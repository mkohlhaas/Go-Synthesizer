package rack

import (
	"errors"
	"sync"
	"time"

	"github.com/ebitengine/oto/v3"

	"github.com/schmidh/go-synthesizer/synth"
)

// AudioEngine owns the oto playback context for the GUI. It taps the rendered
// stereo stream into a ScopeTap so the Kage visualisers stay in sync with what
// is actually heard.
type AudioEngine struct {
	mu      sync.Mutex
	ctx     *oto.Context
	player  *oto.Player
	tap     *synth.ScopeTap
	playing bool
}

// NewAudioEngine creates an audio engine that feeds tap.
func NewAudioEngine(tap *synth.ScopeTap) *AudioEngine {
	return &AudioEngine{tap: tap}
}

func (a *AudioEngine) ensureContextLocked() error {
	if a.ctx != nil {
		return nil
	}
	ctx, ready, err := oto.NewContext(&oto.NewContextOptions{
		SampleRate:      int(synth.SampleRate),
		ChannelCount:    2,
		Format:          oto.FormatSignedInt16LE,
		BufferSize:      60 * time.Millisecond,
		ApplicationName: "go-synthesizer",
	})
	if err != nil {
		return err
	}
	<-ready
	if err := ctx.Err(); err != nil {
		return err
	}
	a.ctx = ctx
	return nil
}

// Play starts (or restarts) rendering pb into out.
func (a *AudioEngine) Play(pb *synth.PatchBay, out synth.StereoOut) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopLocked()
	if out == nil {
		return errors.New("no AudioOut module in patch")
	}
	if err := a.ensureContextLocked(); err != nil {
		return err
	}
	reader := synth.NewSynthReader(pb, out)
	tap := a.tap
	if tap != nil {
		reader.OnBlock = func(left, right []float64) {
			tap.PushStereo(left, right)
		}
	}
	p := a.ctx.NewPlayer(reader)
	p.Play()
	a.player = p
	a.playing = true
	return nil
}

func (a *AudioEngine) stopLocked() {
	if a.player != nil {
		a.player.PauseAndStopReading()
		_ = a.player.Close()
		a.player = nil
	}
	a.playing = false
}

// Stop pauses playback and closes the current player.
func (a *AudioEngine) Stop() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopLocked()
}

// Playing reports whether the engine is currently playing.
func (a *AudioEngine) Playing() bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.playing
}

// Close stops playback and releases the current player.
func (a *AudioEngine) Close() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.stopLocked()
	a.ctx = nil
}
