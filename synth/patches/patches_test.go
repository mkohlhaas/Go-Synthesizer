package patches

import (
	"bytes"
	"math"
	"strings"
	"testing"

	"github.com/schmidh/go-synthesizer/synth"
)

func renderEnergy(pb *synth.PatchBay, out synth.StereoOut, blocks int) (peak float64, nonFinite bool) {
	for b := 0; b < blocks; b++ {
		pb.ProcessBlock(synth.BlockSize)
		l, r := out.StereoOutput()
		for i := 0; i < synth.BlockSize; i++ {
			for _, v := range []float64{l[i], r[i]} {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					nonFinite = true
					continue
				}
				if a := math.Abs(v); a > peak {
					peak = a
				}
			}
		}
	}
	return peak, nonFinite
}

func TestDemoPatchesRenderAndRoundTrip(t *testing.T) {
	for _, name := range Names() {
		t.Run(name, func(t *testing.T) {
			pb, out, err := Build(name)
			if err != nil {
				t.Fatalf("Build(%q): %v", name, err)
			}
			if err := pb.Compile(); err != nil {
				t.Fatalf("Compile: %v", err)
			}
			peak, nonFinite := renderEnergy(pb, out, 1379) // 2 seconds
			if nonFinite {
				t.Fatalf("patch %q produced NaN/Inf", name)
			}
			if peak < 0.01 {
				t.Fatalf("patch %q is silent (peak %v)", name, peak)
			}

			mermaid := pb.ToMermaid()
			if !strings.Contains(mermaid, "graph LR") {
				t.Fatalf("patch %q Mermaid missing graph header:\n%s", name, mermaid)
			}
			if strings.Contains(mermaid, "NaN") {
				t.Fatalf("patch %q Mermaid contains NaN", name)
			}

			// Save -> JSON -> Load -> render again.
			preset, err := pb.SavePreset()
			if err != nil {
				t.Fatalf("SavePreset: %v", err)
			}
			var buf bytes.Buffer
			if err := pb.SaveJSON(&buf); err != nil {
				t.Fatalf("SaveJSON: %v", err)
			}
			loaded, err := synth.LoadJSON(bytes.NewReader(buf.Bytes()))
			if err != nil {
				t.Fatalf("LoadJSON: %v", err)
			}
			pb2 := synth.NewPatchBay()
			if err := pb2.LoadPreset(*loaded); err != nil {
				t.Fatalf("LoadPreset: %v", err)
			}
			if len(pb2.Modules()) != len(pb.Modules()) {
				t.Fatalf("module count after load = %d, want %d", len(pb2.Modules()), len(pb.Modules()))
			}
			if len(pb2.Connections()) != len(preset.Connections) {
				t.Fatalf("connection count after load = %d, want %d", len(pb2.Connections()), len(preset.Connections))
			}
			out2 := FindStereoOut(pb2)
			if out2 == nil {
				t.Fatal("loaded patch has no stereo output")
			}
			peak2, nonFinite2 := renderEnergy(pb2, out2, 200)
			if nonFinite2 {
				t.Fatalf("loaded patch %q produced NaN/Inf", name)
			}
			if peak2 < 0.01 {
				t.Fatalf("loaded patch %q is silent (peak %v)", name, peak2)
			}

			// Mermaid of the loaded patch must match the original (apart from
			// nothing: module/connection order is preserved).
			if got := pb2.ToMermaid(); got != mermaid {
				t.Fatalf("Mermaid changed after preset round-trip:\n--- before ---\n%s\n--- after ---\n%s", mermaid, got)
			}
		})
	}
}

func TestUnknownPatch(t *testing.T) {
	if _, _, err := Build("nope"); err == nil {
		t.Fatal("Build accepted unknown patch name")
	}
}
