package midi

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/schmidh/go-synthesizer/synth"
)

// moduleIDsOfType returns the sorted IDs of modules whose ModuleType is in types.
func moduleIDsOfType(pb *synth.PatchBay, types ...string) []string {
	want := make(map[string]bool, len(types))
	for _, t := range types {
		want[t] = true
	}
	var ids []string
	for _, m := range pb.Modules() {
		if sm, ok := m.(synth.StatefulModule); ok && want[sm.ModuleType()] {
			ids = append(ids, m.ID())
		}
	}
	sort.Strings(ids)
	return ids
}

// BindPatchControls binds the standard hardware CC numbers to every matching
// module in the patch:
//
//	CC 74 -> SVFilter cutoff (exponential 40 Hz..8000 Hz)
//	CC 71 -> SVFilter resonance (0..0.92)
//	CC 1  -> Wavefolder drive (1..7)
//	CC 7  -> AudioOut master gain (0..1.5)
func BindPatchControls(pb *synth.PatchBay, ctrl *Controller) {
	filters := moduleIDsOfType(pb, "SVFilter")
	folders := moduleIDsOfType(pb, "Wavefolder")
	outs := moduleIDsOfType(pb, "AudioOut")

	maxCutoff := 7000.0
	if len(filters) > 0 {
		if m, ok := pb.Module(filters[0]); ok {
			if pr, ok := m.(synth.ParamRanger); ok {
				if _, hi, ok := pr.ParamRange("cutoff"); ok {
					maxCutoff = hi
				}
			}
		}
	}
	ctrl.BindCC(74, "Filter Cutoff", 40.0, maxCutoff, true, func(hz float64) {
		for _, id := range filters {
			if m, ok := pb.Module(id); ok {
				if sm, ok := m.(synth.StatefulModule); ok {
					sm.SetParams(map[string]any{"cutoff": hz})
				}
			}
		}
	})
	ctrl.BindCC(71, "Resonance", 0.0, 0.92, false, func(res float64) {
		for _, id := range filters {
			if m, ok := pb.Module(id); ok {
				if sm, ok := m.(synth.StatefulModule); ok {
					sm.SetParams(map[string]any{"resonance": res})
				}
			}
		}
	})
	ctrl.BindCC(1, "Wavefold Drive", 1.0, 7.0, false, func(drv float64) {
		for _, id := range folders {
			if m, ok := pb.Module(id); ok {
				if sm, ok := m.(synth.StatefulModule); ok {
					sm.SetParams(map[string]any{"drive": drv})
				}
			}
		}
	})
	ctrl.BindCC(7, "Master Gain", 0.0, 1.5, false, func(g float64) {
		for _, id := range outs {
			if m, ok := pb.Module(id); ok {
				if sm, ok := m.(synth.StatefulModule); ok {
					sm.SetParams(map[string]any{"gain": g})
				}
			}
		}
	})
}

func suffixOf(id string) string {
	if i := strings.LastIndex(id, "_"); i >= 0 && i+1 < len(id) {
		return id[i+1:]
	}
	return ""
}

func pickMatch(candidates []string, suffix string) string {
	if suffix != "" {
		for _, id := range candidates {
			if suffixOf(id) == suffix {
				return id
			}
		}
	}
	if len(candidates) == 1 {
		return candidates[0]
	}
	return ""
}

// BindWaveformScene maps a CC to live waveform routing across every
// PolyBLEPOsc/SVFilter voice pair:
//
//	0 -> Sawtooth -> filter
//	1 -> Pulse/Square -> filter
//	>=2 -> Triangle -> Wavefolder -> filter (or Triangle -> filter if no folder)
//
// For a single-voice patch (like "acid") the sole filter and wavefolder are
// used; for multi-voice patches (like "pad") modules are paired by ID suffix
// (VCO_1 with VCF_1, and so on).
func BindWaveformScene(pb *synth.PatchBay, ctrl *Controller, cc uint8) {
	oscs := moduleIDsOfType(pb, "PolyBLEPOsc")
	vcfs := moduleIDsOfType(pb, "SVFilter")
	folders := moduleIDsOfType(pb, "Wavefolder")
	ctrl.BindScene(cc, "Voice Waveform Routing", func(val uint8) {
		type voice struct{ osc, vcf, folder string }
		var voices []voice
		for _, osc := range oscs {
			suf := suffixOf(osc)
			vcf := pickMatch(vcfs, suf)
			if vcf == "" {
				continue
			}
			voices = append(voices, voice{osc: osc, vcf: vcf, folder: pickMatch(folders, suf)})
		}
		if len(voices) == 0 {
			return
		}
		err := pb.BatchPatch(func(p *synth.PatchEditor) error {
			for _, v := range voices {
				disc := func(fromID, fromPort, toID, toPort string) {
					_ = p.Disconnect(synth.Connection{FromID: fromID, FromPort: fromPort, ToID: toID, ToPort: toPort})
				}
				disc(v.osc, "saw", v.vcf, "in")
				disc(v.osc, "pulse", v.vcf, "in")
				disc(v.osc, "tri", v.vcf, "in")
				if v.folder != "" {
					disc(v.osc, "tri", v.folder, "in")
					disc(v.folder, "fold", v.vcf, "in")
				}
				var err error
				switch val {
				case 0:
					err = p.Connect(v.osc, "saw", v.vcf, "in")
				case 1:
					err = p.Connect(v.osc, "pulse", v.vcf, "in")
				default:
					if v.folder != "" {
						if err = p.Connect(v.osc, "tri", v.folder, "in"); err == nil {
							err = p.Connect(v.folder, "fold", v.vcf, "in")
						}
					} else {
						err = p.Connect(v.osc, "tri", v.vcf, "in")
					}
				}
				if err != nil {
					return err
				}
			}
			return nil
		})
		_ = err
	})
}

// BindDelayScene maps a CC to a stereo delay bypass switch: value 0 routes the
// delay's source directly to its destinations, any other value restores the
// delay.
func BindDelayScene(pb *synth.PatchBay, ctrl *Controller, cc uint8) {
	delayIDs := moduleIDsOfType(pb, "StereoPingPongDelay")
	if len(delayIDs) == 0 {
		return
	}
	delayID := delayIDs[0]
	var (
		bypassed bool
		source   synth.Connection
		targets  []synth.Connection
	)
	ctrl.BindScene(cc, "Stereo Delay Bypass", func(val uint8) {
		conns := pb.Connections()
		if val == 0 {
			if bypassed {
				return
			}
			var src synth.Connection
			found := false
			var tgts []synth.Connection
			for _, conn := range conns {
				if conn.ToID == delayID && conn.ToPort == "mono" {
					src = conn
					found = true
				}
				if conn.FromID == delayID && (conn.FromPort == "left" || conn.FromPort == "right") {
					tgts = append(tgts, conn)
				}
			}
			if !found {
				return
			}
			outIDs := moduleIDsOfType(pb, "AudioOut")
			err := pb.BatchPatch(func(p *synth.PatchEditor) error {
				_ = p.Disconnect(src)
				for _, t := range tgts {
					_ = p.Disconnect(t)
				}
				if len(tgts) == 0 {
					if len(outIDs) == 0 {
						return fmt.Errorf("no AudioOut for delay bypass")
					}
					return p.Connect(src.FromID, src.FromPort, outIDs[0], "mono")
				}
				for _, t := range tgts {
					if err := p.Connect(src.FromID, src.FromPort, t.ToID, t.ToPort); err != nil {
						return err
					}
				}
				return nil
			})
			if err == nil {
				bypassed = true
				source = src
				targets = tgts
			}
			return
		}
		if !bypassed || source.FromID == "" {
			return
		}
		outIDs := moduleIDsOfType(pb, "AudioOut")
		err := pb.BatchPatch(func(p *synth.PatchEditor) error {
			for _, t := range targets {
				_ = p.Disconnect(synth.Connection{FromID: source.FromID, FromPort: source.FromPort, ToID: t.ToID, ToPort: t.ToPort})
			}
			if len(targets) == 0 && len(outIDs) > 0 {
				_ = p.Disconnect(synth.Connection{FromID: source.FromID, FromPort: source.FromPort, ToID: outIDs[0], ToPort: "mono"})
			}
			if err := p.Connect(source.FromID, source.FromPort, delayID, "mono"); err != nil {
				return err
			}
			for _, t := range targets {
				if err := p.Connect(delayID, t.FromPort, t.ToID, t.ToPort); err != nil {
					return err
				}
			}
			return nil
		})
		if err == nil {
			bypassed = false
		}
	})
}

// BindPatchDefaults wires the standard Strudel/Hardware MIDI map for pb:
// CC 74/71/1/7 parameter sweeps, CC 102 waveform scene and CC 103 delay scene.
func BindPatchDefaults(pb *synth.PatchBay, ctrl *Controller) {
	BindPatchControls(pb, ctrl)
	BindWaveformScene(pb, ctrl, 102)
	BindDelayScene(pb, ctrl, 103)
}

// SyncDelayToClock keeps every StereoPingPongDelay in pb synced to bpm from
// getBPM (e.g. a MIDIClockModule). beatMultiplier 0.75 is a dotted eighth.
// It returns immediately; the goroutine stops when stop is closed.
func SyncDelayToClock(pb *synth.PatchBay, getBPM func() float64, beatMultiplier float64, stop <-chan struct{}) {
	delayIDs := moduleIDsOfType(pb, "StereoPingPongDelay")
	if len(delayIDs) == 0 {
		return
	}
	go func() {
		ticker := time.NewTicker(100 * time.Millisecond)
		defer ticker.Stop()
		for {
			select {
			case <-stop:
				return
			case <-ticker.C:
				bpm := getBPM()
				if bpm <= 0 {
					continue
				}
				seconds := (60.0 / bpm) * beatMultiplier
				for _, id := range delayIDs {
					if m, ok := pb.Module(id); ok {
						if sm, ok := m.(synth.StatefulModule); ok {
							sm.SetParams(map[string]any{"time": seconds})
						}
					}
				}
			}
		}
	}()
}
