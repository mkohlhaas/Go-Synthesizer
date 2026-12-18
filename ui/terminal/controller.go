// Package terminal implements the raw-terminal live keyboard controller for a
// running PatchBay: single keypresses swap oscillator waveforms, toggle the
// stereo delay, sweep filter cutoff, print the Mermaid graph and save/load
// presets without interrupting the audio thread.
package terminal

import (
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"golang.org/x/term"

	"github.com/schmidh/go-synthesizer/synth"
)

// Options configures a terminal controller session.
type Options struct {
	PatchName  string
	PresetPath string
	Out        io.Writer
}

// Controller handles individual keypresses. It is separated from Run so the
// key logic can be unit-tested without a TTY.
type Controller struct {
	pb         *synth.PatchBay
	presetPath string
	out        io.Writer

	cutoff float64

	delayBypassed bool
	delaySource   synth.Connection
	delayTargets  []synth.Connection
}

// New creates a controller around pb.
func New(pb *synth.PatchBay, opts Options) *Controller {
	if pb == nil {
		pb = synth.NewPatchBay()
	}
	if opts.PresetPath == "" {
		opts.PresetPath = "patch_preset.json"
	}
	if opts.Out == nil {
		opts.Out = os.Stdout
	}
	c := &Controller{
		pb:         pb,
		presetPath: opts.PresetPath,
		out:        opts.Out,
		cutoff:     450,
	}
	if hz := c.currentCutoff(); hz > 0 {
		c.cutoff = hz
	}
	return c
}

func (c *Controller) logf(format string, args ...any) {
	msg := fmt.Sprintf(format, args...)
	msg = strings.ReplaceAll(msg, "\n", "\r\n")
	fmt.Fprintln(c.out, msg)
}

// Banner prints the controller help text.
func (c *Controller) Banner() {
	c.logf("=== Live Modular Synth Controller ===")
	c.logf("[1] Sawtooth   [2] Square   [3] Wavefolded Triangle")
	c.logf("[d] Toggle Stereo Delay     [[] / []] Filter Cutoff -/+")
	c.logf("[m] Print Mermaid Diagram   [s] Save preset   [l] Load preset")
	c.logf("[q] Quit")
}

// HandleKey processes one raw keypress and reports whether the session should end.
func (c *Controller) HandleKey(key byte) bool {
	switch key {
	case '1', '2', '3':
		c.selectWaveform(key)
	case 'd', 'D':
		c.toggleDelay()
	case '[':
		c.sweepCutoff(0.8)
	case ']':
		c.sweepCutoff(1.25)
	case 'm', 'M':
		c.logf("--- Current Live Mermaid Patch ---")
		c.logf("%s", strings.TrimRight(c.pb.ToMermaid(), "\n"))
	case 's', 'S':
		if err := c.pb.SaveFile(c.presetPath); err != nil {
			c.logf("Save failed: %v", err)
		} else {
			c.logf("Saved preset to %s", c.presetPath)
		}
	case 'l', 'L':
		if err := c.pb.LoadFile(c.presetPath); err != nil {
			c.logf("Load failed: %v", err)
		} else {
			c.logf("Loaded preset from %s", c.presetPath)
		}
	case 'q', 'Q', 3:
		c.logf("Shutting down synth...")
		return true
	}
	return false
}

func (c *Controller) modulesOfType(types ...string) []synth.Module {
	want := make(map[string]bool, len(types))
	for _, t := range types {
		want[t] = true
	}
	var out []synth.Module
	for _, m := range c.pb.Modules() {
		if sm, ok := m.(synth.StatefulModule); ok && want[sm.ModuleType()] {
			out = append(out, m)
		}
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].ID() < out[j].ID() })
	return out
}

func (c *Controller) firstOfType(types ...string) synth.Module {
	ms := c.modulesOfType(types...)
	if len(ms) == 0 {
		return nil
	}
	return ms[0]
}

func (c *Controller) currentCutoff() float64 {
	for _, m := range c.modulesOfType("SVFilter") {
		if sm, ok := m.(synth.StatefulModule); ok {
			if v, ok := sm.GetParams()["cutoff"].(float64); ok {
				return v
			}
		}
	}
	return 0
}

func (c *Controller) selectWaveform(key byte) {
	osc := c.firstOfType("PolyBLEPOsc")
	vcf := c.firstOfType("SVFilter")
	if osc == nil || vcf == nil {
		c.logf("Waveform swap needs a PolyBLEPOsc and an SVFilter in the patch")
		return
	}
	folder := c.firstOfType("Wavefolder")
	oscID, vcfID := osc.ID(), vcf.ID()
	folderID := ""
	if folder != nil {
		folderID = folder.ID()
	}

	var mode string
	err := c.pb.BatchPatch(func(p *synth.PatchEditor) error {
		disconnect := func(fromID, fromPort, toID, toPort string) {
			_ = p.Disconnect(synth.Connection{FromID: fromID, FromPort: fromPort, ToID: toID, ToPort: toPort})
		}
		disconnect(oscID, "saw", vcfID, "in")
		disconnect(oscID, "pulse", vcfID, "in")
		disconnect(oscID, "tri", vcfID, "in")
		if folderID != "" {
			disconnect(oscID, "tri", folderID, "in")
			disconnect(folderID, "fold", vcfID, "in")
		}
		switch key {
		case '1':
			mode = "SAW"
			return p.Connect(oscID, "saw", vcfID, "in")
		case '2':
			mode = "PULSE"
			return p.Connect(oscID, "pulse", vcfID, "in")
		default:
			if folderID == "" {
				mode = "TRI"
				return p.Connect(oscID, "tri", vcfID, "in")
			}
			mode = "TRI -> Wavefolder"
			if err := p.Connect(oscID, "tri", folderID, "in"); err != nil {
				return err
			}
			return p.Connect(folderID, "fold", vcfID, "in")
		}
	})
	if err != nil {
		c.logf("Patch failed: %v", err)
		return
	}
	c.logf("-> Patched: [%s: %s] ==> [%s]", oscID, mode, vcfID)
}

func (c *Controller) toggleDelay() {
	delay := c.firstOfType("StereoPingPongDelay")
	if delay == nil {
		c.logf("No StereoPingPongDelay module in the patch")
		return
	}
	delayID := delay.ID()
	conns := c.pb.Connections()

	if !c.delayBypassed {
		// Find the cable feeding delay.mono and the cables leaving delay.left/right.
		var source synth.Connection
		haveSource := false
		var targets []synth.Connection
		for _, conn := range conns {
			if conn.ToID == delayID && conn.ToPort == "mono" {
				source = conn
				haveSource = true
			}
			if conn.FromID == delayID && (conn.FromPort == "left" || conn.FromPort == "right") {
				targets = append(targets, conn)
			}
		}
		if !haveSource {
			c.logf("Delay is not patched (no cable into %s.mono)", delayID)
			return
		}
		out := c.firstOfType("AudioOut")
		err := c.pb.BatchPatch(func(p *synth.PatchEditor) error {
			_ = p.Disconnect(source)
			for _, t := range targets {
				_ = p.Disconnect(t)
			}
			if len(targets) == 0 {
				if out == nil {
					return fmt.Errorf("no AudioOut to bypass into")
				}
				return p.Connect(source.FromID, source.FromPort, out.ID(), "mono")
			}
			for _, t := range targets {
				if err := p.Connect(source.FromID, source.FromPort, t.ToID, t.ToPort); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			c.logf("Patch failed: %v", err)
			return
		}
		c.delaySource = source
		c.delayTargets = targets
		c.delayBypassed = true
		c.logf("-> Stereo Ping-Pong Delay: BYPASSED")
		return
	}

	// Re-enable the delay using the remembered routing.
	err := c.pb.BatchPatch(func(p *synth.PatchEditor) error {
		if c.delaySource.FromID == "" {
			return fmt.Errorf("missing delay source")
		}
		for _, t := range c.delayTargets {
			_ = p.Disconnect(synth.Connection{FromID: c.delaySource.FromID, FromPort: c.delaySource.FromPort, ToID: t.ToID, ToPort: t.ToPort})
		}
		if len(c.delayTargets) == 0 {
			if out := c.firstOfType("AudioOut"); out != nil {
				_ = p.Disconnect(synth.Connection{FromID: c.delaySource.FromID, FromPort: c.delaySource.FromPort, ToID: out.ID(), ToPort: "mono"})
			}
		}
		if err := p.Connect(c.delaySource.FromID, c.delaySource.FromPort, delayID, "mono"); err != nil {
			return err
		}
		for _, t := range c.delayTargets {
			if err := p.Connect(delayID, t.FromPort, t.ToID, t.ToPort); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		c.logf("Patch failed: %v", err)
		return
	}
	c.delayBypassed = false
	c.logf("-> Stereo Ping-Pong Delay: ON")
}

func (c *Controller) sweepCutoff(mult float64) {
	filters := c.modulesOfType("SVFilter")
	if len(filters) == 0 {
		c.logf("No SVFilter module in the patch")
		return
	}
	next := c.cutoff * mult
	if next < 40 {
		next = 40
	} else if next > 12000 {
		next = 12000
	}
	c.cutoff = next
	for _, m := range filters {
		if sm, ok := m.(synth.StatefulModule); ok {
			sm.SetParams(map[string]any{"cutoff": next})
		}
	}
	c.logf("-> Filter Cutoff: %.0f Hz", next)
}

// Run puts stdin into raw mode and reads single keypresses until 'q' or Ctrl+C.
func Run(pb *synth.PatchBay, opts Options) error {
	fd := int(os.Stdin.Fd())
	oldState, err := term.MakeRaw(fd)
	if err != nil {
		return fmt.Errorf("set raw terminal mode: %w", err)
	}
	defer term.Restore(fd, oldState)

	ctrl := New(pb, opts)
	ctrl.Banner()
	buf := make([]byte, 1)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil {
			return err
		}
		if n == 0 {
			continue
		}
		if ctrl.HandleKey(buf[0]) {
			return nil
		}
	}
}
