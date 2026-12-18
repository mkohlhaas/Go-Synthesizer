// Command synth builds and runs the demo patches of the Go modular
// synthesizer: it can print the Mermaid graph, render a WAV file, play audio
// live and save/load JSON presets.
package main

import (
	"flag"
	"fmt"
	"net/http"
	"os"
	"time"

	"github.com/ebitengine/oto/v3"

	"github.com/schmidh/go-synthesizer/synth"
	_ "github.com/schmidh/go-synthesizer/synth/modules"
	"github.com/schmidh/go-synthesizer/synth/patches"
	"github.com/schmidh/go-synthesizer/ui/midi"
	"github.com/schmidh/go-synthesizer/ui/rack"
	"github.com/schmidh/go-synthesizer/ui/terminal"
	"github.com/schmidh/go-synthesizer/ui/web"
)

func playLive(pb *synth.PatchBay, out synth.StereoOut, duration time.Duration) error {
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
	player := ctx.NewPlayer(synth.NewSynthReader(pb, out))
	player.Play()
	if duration <= 0 {
		select {}
	}
	time.Sleep(duration)
	player.Pause()
	return nil
}

// startBackgroundAudio streams pb through the default audio device and feeds
// tap for scopes. When no audio device is available it falls back to a
// real-time software clock so scopes and the browser UI still animate. The
// returned stop function shuts the stream down.
func startBackgroundAudio(pb *synth.PatchBay, out synth.StereoOut, tap *synth.ScopeTap) func() {
	reader := synth.NewSynthReader(pb, out)
	if tap != nil {
		reader.OnBlock = func(l, r []float64) { tap.PushStereo(l, r) }
	}
	ctx, ready, err := oto.NewContext(&oto.NewContextOptions{
		SampleRate:      int(synth.SampleRate),
		ChannelCount:    2,
		Format:          oto.FormatSignedInt16LE,
		BufferSize:      60 * time.Millisecond,
		ApplicationName: "go-synthesizer",
	})
	if err == nil {
		select {
		case <-ready:
		case <-time.After(3 * time.Second):
		}
		if ctx.Err() == nil {
			player := ctx.NewPlayer(reader)
			player.Play()
			return func() {
				player.PauseAndStopReading()
				player.Close()
			}
		}
	}
	done := make(chan struct{})
	go func() {
		blockSecs := float64(synth.BlockSize) / float64(synth.SampleRate)
		period := time.Duration(blockSecs * float64(time.Second))
		ticker := time.NewTicker(period)
		defer ticker.Stop()
		for {
			select {
			case <-done:
				return
			case <-ticker.C:
				pb.ProcessBlock(synth.BlockSize)
				l, r := out.StereoOutput()
				if tap != nil {
					tap.PushStereo(l, r)
				}
			}
		}
	}()
	return func() { close(done) }
}

func main() {
	patchName := flag.String("patch", "acid", "demo patch: acid, pad, pluck, perc")
	wavPath := flag.String("wav", "", "render to a 16-bit stereo WAV file")
	dur := flag.Float64("dur", 8, "duration in seconds")
	play := flag.Bool("play", false, "play live through the default audio device")
	mermaid := flag.Bool("mermaid", false, "print the Mermaid graph")
	savePath := flag.String("save", "", "save the patch as a JSON preset")
	loadPath := flag.String("load", "", "load a JSON preset instead of a demo patch")
	list := flag.Bool("list", false, "list demo patches")
	gui := flag.Bool("gui", false, "open the native Ebitengine rack GUI")
	webAddr := flag.String("web", "", "serve the browser patchbay UI on this address (e.g. :8080)")
	termCtl := flag.Bool("term", false, "run the raw-terminal live keyboard controller")
	midiOn := flag.Bool("midi", false, "listen to a MIDI input device (notes, CC knobs, scenes, clock)")
	midiPort := flag.String("midi-port", "", "MIDI input port name filter (empty = first available)")
	midiClock := flag.Bool("midi-clock", false, "add a StrudelClock MIDIClockModule driven by MIDI real-time clock")
	presetPath := flag.String("preset", "patch_preset.json", "preset file used by the GUI/web/terminal Save and Load actions")
	flag.Parse()

	if *list {
		for _, n := range patches.Names() {
			fmt.Println(n)
		}
		return
	}

	var pb *synth.PatchBay
	var out synth.StereoOut
	var err error

	if *loadPath != "" {
		pb = synth.NewPatchBay()
		if err := pb.LoadFile(*loadPath); err != nil {
			fmt.Fprintf(os.Stderr, "load preset: %v\n", err)
			os.Exit(1)
		}
		out = patches.FindStereoOut(pb)
		if out == nil {
			fmt.Fprintln(os.Stderr, "load preset: no AudioOut module found")
			os.Exit(1)
		}
	} else {
		pb, out, err = patches.Build(*patchName)
		if err != nil {
			fmt.Fprintf(os.Stderr, "build patch: %v\n", err)
			os.Exit(1)
		}
	}

	var midiCtrl *midi.Controller
	var midiStop chan struct{}
	if *midiOn || *webAddr != "" {
		var noteHandler midi.NoteHandler
		for _, m := range pb.Modules() {
			if nh, ok := m.(midi.NoteHandler); ok {
				noteHandler = nh
				break
			}
		}
		midiCtrl = midi.NewController(noteHandler)
		midi.BindPatchDefaults(pb, midiCtrl)
		if *midiOn && *midiClock {
			if m, err := pb.Spawn("MIDIClockModule", "StrudelClock", 0, 0); err != nil {
				fmt.Fprintf(os.Stderr, "midi clock: %v\n", err)
			} else {
				if clk, ok := m.(midi.ClockHandler); ok {
					midiCtrl.SetClockModule(clk)
				}
				if prov, ok := m.(interface{ GetBPM() float64 }); ok {
					midiStop = make(chan struct{})
					midi.SyncDelayToClock(pb, prov.GetBPM, 0.75, midiStop)
				}
				for _, mod := range pb.Modules() {
					if sm, ok := mod.(synth.StatefulModule); ok && sm.ModuleType() == "EuclideanSeq" {
						_ = pb.Connect("StrudelClock", "pulse", mod.ID(), "clock")
						break
					}
				}
			}
		}
		if *midiOn {
			if err := midiCtrl.Start(*midiPort); err != nil {
				fmt.Fprintf(os.Stderr, "MIDI warning: %v\n", err)
			} else {
				fmt.Fprintf(os.Stderr, "MIDI input connected (filter %q)\n", *midiPort)
			}
		}
		_ = pb.Compile()
	}
	defer func() {
		if midiCtrl != nil {
			midiCtrl.Close()
		}
		if midiStop != nil {
			close(midiStop)
		}
	}()

	if *gui {
		opts := rack.Options{
			PatchName:  *patchName,
			PresetPath: *presetPath,
			AutoPlay:   true,
		}
		if *loadPath != "" {
			opts.PatchName = "preset"
		}
		if err := rack.Run(pb, opts); err != nil {
			fmt.Fprintf(os.Stderr, "gui: %v\n", err)
			os.Exit(1)
		}
		return
	}

	patchLabel := *patchName
	if *loadPath != "" {
		patchLabel = "preset"
	}

	if *webAddr != "" {
		tap := synth.NewScopeTap("__web_scope")
		opts := web.Options{
			Tap:        tap,
			PatchName:  patchLabel,
			PresetPath: *presetPath,
		}
		if midiCtrl != nil {
			opts.OnCC = midiCtrl.HandleCC
			opts.OnNoteOn = midiCtrl.HandleNoteOn
			opts.OnNoteOff = midiCtrl.HandleNoteOff
			opts.OnClock = func(ev string) {
				switch ev {
				case "tick":
					midiCtrl.HandleClock()
				case "start":
					midiCtrl.HandleStart()
				case "stop":
					midiCtrl.HandleStop()
				}
			}
		}
		srv := web.New(pb, opts)
		stop := startBackgroundAudio(pb, out, tap)
		fmt.Fprintf(os.Stderr, "web UI listening on http://localhost%s\n", *webAddr)
		err := http.ListenAndServe(*webAddr, srv.Handler())
		stop()
		if err != nil {
			fmt.Fprintf(os.Stderr, "web: %v\n", err)
			os.Exit(1)
		}
		return
	}

	if *termCtl {
		stop := startBackgroundAudio(pb, out, nil)
		err := terminal.Run(pb, terminal.Options{
			PatchName:  patchLabel,
			PresetPath: *presetPath,
		})
		stop()
		if err != nil {
			fmt.Fprintf(os.Stderr, "terminal: %v\n", err)
			os.Exit(1)
		}
		return
	}

	didSomething := false
	if *mermaid {
		didSomething = true
		fmt.Print(pb.ToMermaid())
	}
	if *savePath != "" {
		didSomething = true
		if err := pb.SaveFile(*savePath); err != nil {
			fmt.Fprintf(os.Stderr, "save preset: %v\n", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "saved preset to %s\n", *savePath)
	}
	if *wavPath != "" {
		didSomething = true
		n := int(*dur * synth.SampleRate)
		if err := synth.RenderToWAVFile(*wavPath, pb, out, n); err != nil {
			fmt.Fprintf(os.Stderr, "render wav: %v\n", err)
			os.Exit(1)
		}
		fmt.Fprintf(os.Stderr, "rendered %d samples (%.1fs) to %s\n", n, *dur, *wavPath)
	}
	if *play || !didSomething {
		if err := playLive(pb, out, time.Duration(*dur*float64(time.Second))); err != nil {
			fmt.Fprintf(os.Stderr, "play: %v\n", err)
			os.Exit(1)
		}
	}
}
