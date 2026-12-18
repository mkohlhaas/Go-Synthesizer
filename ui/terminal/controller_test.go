package terminal

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schmidh/go-synthesizer/synth"
	_ "github.com/schmidh/go-synthesizer/synth/modules"
	"github.com/schmidh/go-synthesizer/synth/patches"
)

func hasConnection(pb *synth.PatchBay, fromID, fromPort, toID, toPort string) bool {
	for _, c := range pb.Connections() {
		if c.FromID == fromID && c.FromPort == fromPort && c.ToID == toID && c.ToPort == toPort {
			return true
		}
	}
	return false
}

func TestWaveformSwitch(t *testing.T) {
	pb, _, err := patches.Build("acid")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ctrl := New(pb, Options{Out: &out})

	if ctrl.HandleKey('1') {
		t.Fatal("'1' should not quit")
	}
	if !hasConnection(pb, "VCO_1", "saw", "VCF_1", "in") {
		t.Fatal("saw not patched into VCF_1.in")
	}
	if hasConnection(pb, "VCO_1", "saw", "VCF_1", "in") == false || hasConnection(pb, "VCO_1", "pulse", "VCF_1", "in") {
		t.Fatal("unexpected waveform cables after '1'")
	}

	ctrl.HandleKey('2')
	if !hasConnection(pb, "VCO_1", "pulse", "VCF_1", "in") {
		t.Fatal("pulse not patched into VCF_1.in")
	}
	if hasConnection(pb, "VCO_1", "saw", "VCF_1", "in") {
		t.Fatal("saw still patched after '2'")
	}

	ctrl.HandleKey('3')
	if !hasConnection(pb, "VCO_1", "tri", "Drive_1", "in") || !hasConnection(pb, "Drive_1", "fold", "VCF_1", "in") {
		t.Fatal("wavefolded triangle path not patched after '3'")
	}
	if hasConnection(pb, "VCO_1", "pulse", "VCF_1", "in") {
		t.Fatal("pulse still patched after '3'")
	}
	if !strings.Contains(out.String(), "Patched") {
		t.Errorf("expected log output, got %q", out.String())
	}
}

func TestDelayBypassToggle(t *testing.T) {
	pb, _, err := patches.Build("acid")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ctrl := New(pb, Options{Out: &out})

	if !hasConnection(pb, "VCA_1", "out", "Delay_1", "mono") {
		t.Fatal("initial delay routing missing")
	}
	ctrl.HandleKey('d')
	if hasConnection(pb, "VCA_1", "out", "Delay_1", "mono") {
		t.Fatal("delay still fed after bypass")
	}
	if hasConnection(pb, "Delay_1", "left", "Reverb_1", "left") {
		t.Fatal("delay left still connected after bypass")
	}
	if !hasConnection(pb, "VCA_1", "out", "Reverb_1", "left") || !hasConnection(pb, "VCA_1", "out", "Reverb_1", "right") {
		t.Fatal("VCA not routed around delay into reverb")
	}
	if !ctrl.delayBypassed {
		t.Error("delayBypassed flag false")
	}

	ctrl.HandleKey('d')
	if !hasConnection(pb, "VCA_1", "out", "Delay_1", "mono") {
		t.Fatal("delay not restored after second toggle")
	}
	if !hasConnection(pb, "Delay_1", "left", "Reverb_1", "left") || !hasConnection(pb, "Delay_1", "right", "Reverb_1", "right") {
		t.Fatal("delay outputs not restored")
	}
	if hasConnection(pb, "VCA_1", "out", "Reverb_1", "left") {
		t.Fatal("bypass cable left behind")
	}
	if ctrl.delayBypassed {
		t.Error("delayBypassed flag true after restore")
	}
}

func TestCutoffSweepMermaidAndQuit(t *testing.T) {
	pb, _, err := patches.Build("acid")
	if err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	ctrl := New(pb, Options{Out: &out})
	initial := ctrl.cutoff
	ctrl.HandleKey(']')
	if ctrl.cutoff <= initial {
		t.Errorf("cutoff did not increase: %v -> %v", initial, ctrl.cutoff)
	}
	m, _ := pb.Module("VCF_1")
	if got := m.(synth.StatefulModule).GetParams()["cutoff"]; got != ctrl.cutoff {
		t.Errorf("VCF cutoff = %v, want %v", got, ctrl.cutoff)
	}
	up := ctrl.cutoff
	ctrl.HandleKey('[')
	if ctrl.cutoff >= up {
		t.Errorf("cutoff did not decrease: %v -> %v", up, ctrl.cutoff)
	}
	for i := 0; i < 40; i++ {
		ctrl.HandleKey('[')
	}
	if ctrl.cutoff < 40 {
		t.Errorf("cutoff = %v below lower clamp", ctrl.cutoff)
	}

	ctrl.HandleKey('m')
	if !strings.Contains(out.String(), "graph LR") {
		t.Errorf("mermaid output missing: %q", out.String())
	}
	if ctrl.HandleKey('q') != true {
		t.Error("'q' should quit")
	}
	if !ctrl.HandleKey(3) {
		t.Error("Ctrl+C should quit")
	}
}

func TestSaveLoadKeys(t *testing.T) {
	pb, _, err := patches.Build("acid")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "preset.json")
	var out bytes.Buffer
	ctrl := New(pb, Options{Out: &out, PresetPath: path})
	ctrl.HandleKey('s')
	if _, err := os.Stat(path); err != nil {
		t.Fatalf("preset not saved: %v", err)
	}
	// Mutate the patch, then load it back.
	ctrl.HandleKey('2')
	ctrl.HandleKey('l')
	if !hasConnection(pb, "VCO_1", "saw", "VCF_1", "in") {
		t.Fatal("loaded preset did not restore saw routing")
	}
	if !strings.Contains(out.String(), "Saved preset") || !strings.Contains(out.String(), "Loaded preset") {
		t.Errorf("missing save/load log: %q", out.String())
	}
}
