# Go Modular Synthesizer

A graph-based modular synthesizer written in Go: block-processed DSP modules,
arbitrary "cable-free" patching, Mermaid signal-flow export, JSON presets, WAV
rendering, live `oto/v3` audio, a native Ebitengine rack GUI with Kage GPU
scopes, a browser patchbay, a raw-terminal live controller and MIDI / Strudel
integration.

## Packages

| Package | Purpose |
| --- | --- |
| `synth` | Engine: `PatchBay` graph + Kahn topological sort with feedback cycle breaking, `InputPort` summing, lock-free `Knob`, `ScopeTap` (512-sample ring + 64-band FFT spectrum), Mermaid export, JSON presets, WAV render, live `SynthReader` |
| `synth/modules` | DSP modules: PolyBLEP/Sine oscillators, 2x oversampled SVF / wavefolder, ADSR, VCA, ping-pong delay, Freeverb, noise, sample & hold, attenuverter, slew limiter, step/Euclidean/chord sequencers, clock divider, poly allocator, audio out, scope tap, MIDI clock bridge |
| `synth/patches` | Four demo patches: `acid`, `pad`, `pluck`, `perc` |
| `ui/rack` | Native Ebitengine GUI: draggable modules, click-drag patching, parameter knobs, palette, toolbar and three Kage scopes (waveform, spectrum, Lissajous) |
| `ui/web` | Browser UI: live Mermaid graph, click-to-patch jacks, parameter sliders, module spawn/delete, presets, live scope and an HTTP bridge for Strudel |
| `ui/terminal` | Raw-terminal live keyboard controller |
| `ui/midi` | MIDI controller mapper: CC bindings, discrete CC scene repatching, notes into `PolyAllocator`, clock sync |
| `cmd/synth` | CLI entry point |

## Quick start

```bash
go test -race ./...
go build -o bin/synth ./cmd/synth
```

### Headless

```bash
./bin/synth -list
./bin/synth -patch acid -mermaid
./bin/synth -patch acid -wav acid.wav -dur 8
./bin/synth -patch acid -save acid.json
./bin/synth -load acid.json -play -dur 10
```

### Native GUI (Ebitengine + Kage scopes)

```bash
./bin/synth -gui -patch acid
./bin/synth -gui -load acid.json
```

- Left-drag a module header to move it; drag a knob vertically to change it.
- Drag from jack to jack to patch; right-click a jack to unplug all its cables.
- Middle-drag (or left-drag background) to pan; wheel to zoom.
- Keys: `Space` play/pause, `S` save, `L` load, `M` print Mermaid, `F` fit view,
  `Tab` module palette, `Delete`/`Backspace` remove selected, `Esc` cancel.

### Browser UI

```bash
./bin/synth -web :8080 -patch acid
# open http://localhost:8080
```

Serves the interactive patchbay, live scope and HTTP MIDI bridge. The preset
file used by Save/Load defaults to `patch_preset.json` (`-preset` to change).

### Terminal controller

```bash
./bin/synth -term -patch acid
```

Keys: `1` saw, `2` pulse, `3` wavefolded triangle, `d` toggle stereo delay,
`[` / `]` filter cutoff down/up, `m` print Mermaid, `s` save, `l` load,
`q` or `Ctrl+C` quit.

### MIDI and Strudel.cc

```bash
./bin/synth -play -patch pad -midi                 # first available MIDI input
./bin/synth -play -patch pluck -midi -midi-clock   # + MIDI clock (0xF8) sync
./bin/synth -web :8080 -patch acid -midi           # hardware MIDI + browser UI
```

Standard MIDI map (`ui/midi.BindPatchDefaults`):

- Notes (key 69 = A4 = 0 V/Oct) -> `PolyAllocator` (when present).
- CC 74 -> filter cutoff (exponential, 40 Hz..max), CC 71 -> resonance,
  CC 1 -> wavefolder drive, CC 7 -> master gain.
- CC 102 -> waveform scene: `0` saw, `1` pulse, `2` wavefolded triangle.
- CC 103 -> stereo delay: `0` bypass, `>= 1` active.

With `-midi-clock`, a `StrudelClock` (`MIDIClockModule`) is added to the patch,
its `pulse` output drives the first `EuclideanSeq` if present, and delays sync
to the smoothed tempo (dotted eighth). In Strudel:

```js
setcps(0.55)
note("<[a2,c3,e3] [f2,a2,c3]>").struct("x*4").midi()
ccn(102).ccv("<0 1 2 1>/127").midi()
ccn(103).ccv("<0 0 0 1>/127").midi()
ccn(74).ccv(sine.range(0.15, 0.85).slow(4)).midi()
```

Without a virtual MIDI bus, use the web server's HTTP bridge:

- `GET /api/midi/cc?cc=74&val=100`
- `GET /api/midi/cc?cc=102&val=0|1|2`
- `GET /api/midi/cc?cc=103&val=0|1`
- `GET /api/midi/note?key=60&vel=100` (`vel=0` or `off=1` releases)
- `GET /api/midi/clock?event=tick|start|stop`

## License

No license file is included in this repository.
