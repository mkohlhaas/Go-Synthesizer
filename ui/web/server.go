// Package web serves the interactive browser patchbay: a live Mermaid signal
// graph, click-to-patch jacks, draggable parameter knobs, runtime module
// spawning, JSON preset save/load and an optional audio scope.
package web

import (
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strconv"
	"sync"

	"github.com/schmidh/go-synthesizer/synth"
	"github.com/schmidh/go-synthesizer/synth/patches"
)

//go:embed visualizer.html
var visualizerHTML []byte

// Options configures a web server.
type Options struct {
	// PresetPath is the file used by /api/save and /api/load.
	PresetPath string
	// Tap, when non-nil, enables /api/scope for the browser oscilloscope.
	Tap *synth.ScopeTap
	// PatchName is the currently loaded demo patch name (optional).
	PatchName string

	// Optional MIDI bridge callbacks driven by /api/midi/*. Strudel patterns
	// can call these endpoints directly instead of using a virtual MIDI bus.
	OnCC      func(cc, val uint8)
	OnNoteOn  func(key, vel uint8)
	OnNoteOff func(key uint8)
	OnClock   func(event string)
}

// ModuleInfoDTO is the browser view of one module.
type ModuleInfoDTO struct {
	ID      string                `json:"id"`
	Type    string                `json:"type"`
	Group   string                `json:"group,omitempty"`
	Inputs  []string              `json:"inputs,omitempty"`
	Outputs []string              `json:"outputs,omitempty"`
	Params  map[string]any        `json:"params,omitempty"`
	Ranges  map[string][2]float64 `json:"ranges,omitempty"`
}

// RackStateDTO is returned by /api/state and all mutating endpoints.
type RackStateDTO struct {
	Revision       uint64             `json:"revision"`
	Mermaid        string             `json:"mermaid"`
	Modules        []ModuleInfoDTO    `json:"modules"`
	Connections    []synth.Connection `json:"connections"`
	AvailableTypes []string           `json:"availableTypes"`
	Patches        []string           `json:"patches"`
	PatchName      string             `json:"patchName,omitempty"`
	PresetPath     string             `json:"presetPath"`
}

// ScopeDTO is returned by /api/scope.
type ScopeDTO struct {
	Left  []float64 `json:"left"`
	Right []float64 `json:"right"`
	Bands []float64 `json:"bands"`
	PeakL float64   `json:"peakL"`
	PeakR float64   `json:"peakR"`
	RMSL  float64   `json:"rmsL"`
	RMSR  float64   `json:"rmsR"`
}

// Server exposes a PatchBay over HTTP.
type Server struct {
	pb   *synth.PatchBay
	opts Options
	mux  *http.ServeMux

	mu        sync.Mutex
	patchName string
	snapshot  synth.ScopeSnapshot
	scopeBuf  ScopeDTO
}

// New creates a web server around pb.
func New(pb *synth.PatchBay, opts Options) *Server {
	if pb == nil {
		pb = synth.NewPatchBay()
	}
	if opts.PresetPath == "" {
		opts.PresetPath = "patch_preset.json"
	}
	s := &Server{
		pb:        pb,
		opts:      opts,
		mux:       http.NewServeMux(),
		patchName: opts.PatchName,
	}
	s.routes()
	return s
}

// Handler returns the HTTP handler (useful with httptest).
func (s *Server) Handler() http.Handler { return s.mux }

func (s *Server) routes() {
	s.mux.HandleFunc("/", s.handleIndex)
	s.mux.HandleFunc("/api/state", s.handleState)
	s.mux.HandleFunc("/api/connect", s.handleConnect)
	s.mux.HandleFunc("/api/disconnect", s.handleDisconnect)
	s.mux.HandleFunc("/api/spawn", s.handleSpawn)
	s.mux.HandleFunc("/api/remove", s.handleRemove)
	s.mux.HandleFunc("/api/param", s.handleParam)
	s.mux.HandleFunc("/api/save", s.handleSave)
	s.mux.HandleFunc("/api/load", s.handleLoad)
	s.mux.HandleFunc("/api/patch", s.handlePatch)
	s.mux.HandleFunc("/api/scope", s.handleScope)
	s.mux.HandleFunc("/api/midi/cc", s.handleMIDICC)
	s.mux.HandleFunc("/api/midi/note", s.handleMIDINote)
	s.mux.HandleFunc("/api/midi/clock", s.handleMIDIClock)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(visualizerHTML)
}

// State snapshots the current patch for the browser UI.
func (s *Server) State() RackStateDTO {
	s.mu.Lock()
	patchName := s.patchName
	s.mu.Unlock()

	state := RackStateDTO{
		Revision:       s.pb.Revision(),
		Mermaid:        s.pb.ToMermaid(),
		Connections:    s.pb.Connections(),
		AvailableTypes: s.pb.Registry().SortedTypes(),
		Patches:        patches.Names(),
		PatchName:      patchName,
		PresetPath:     s.opts.PresetPath,
	}
	for _, m := range s.pb.Modules() {
		info := ModuleInfoDTO{
			ID:    m.ID(),
			Type:  moduleType(m),
			Group: s.pb.Group(m.ID()),
		}
		if pd, ok := m.(synth.PortDescriber); ok {
			info.Inputs = pd.InputPorts()
			info.Outputs = pd.OutputPorts()
		}
		if sm, ok := m.(synth.StatefulModule); ok {
			info.Params = sm.GetParams()
		}
		if pr, ok := m.(synth.ParamRanger); ok && len(info.Params) > 0 {
			info.Ranges = make(map[string][2]float64)
			keys := make([]string, 0, len(info.Params))
			for k := range info.Params {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				if lo, hi, ok := pr.ParamRange(k); ok {
					info.Ranges[k] = [2]float64{lo, hi}
				}
			}
		}
		state.Modules = append(state.Modules, info)
	}
	return state
}

func moduleType(m synth.Module) string {
	if sm, ok := m.(synth.StatefulModule); ok {
		if t := sm.ModuleType(); t != "" {
			return t
		}
	}
	return fmt.Sprintf("%T", m)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func decodeJSON(r *http.Request, v any) error {
	if r.Body == nil {
		return errors.New("empty request body")
	}
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 1<<20))
	return dec.Decode(v)
}

func (s *Server) handleState(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.State())
}

func (s *Server) handleConnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	var c synth.Connection
	if err := decodeJSON(r, &c); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.pb.Connect(c.FromID, c.FromPort, c.ToID, c.ToPort); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.State())
}

func (s *Server) handleDisconnect(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	var c synth.Connection
	if err := decodeJSON(r, &c); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if err := s.pb.Disconnect(c); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.State())
}

func (s *Server) handleSpawn(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	var req struct {
		Type  string  `json:"type"`
		Group string  `json:"group"`
		X     float64 `json:"x"`
		Y     float64 `json:"y"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Type == "" {
		writeError(w, http.StatusBadRequest, errors.New("module type is required"))
		return
	}
	m, err := s.pb.Spawn(req.Type, "", req.X, req.Y)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	if req.Group != "" {
		if err := s.pb.SetGroup(m.ID(), req.Group); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	writeJSON(w, http.StatusOK, s.State())
}

func (s *Server) handleRemove(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" {
		writeError(w, http.StatusBadRequest, errors.New("id query parameter is required"))
		return
	}
	if m, ok := s.pb.Module(id); ok {
		if sm, ok := m.(synth.StatefulModule); ok && sm.ModuleType() == "AudioOut" {
			writeError(w, http.StatusBadRequest, fmt.Errorf("module %q is the master output and cannot be removed", id))
			return
		}
	}
	if err := s.pb.Remove(id); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, s.State())
}

func (s *Server) handleParam(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	var req struct {
		ModuleID string  `json:"moduleId"`
		Key      string  `json:"key"`
		Value    float64 `json:"value"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	m, ok := s.pb.Module(req.ModuleID)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Errorf("unknown module %q", req.ModuleID))
		return
	}
	sm, ok := m.(synth.StatefulModule)
	if !ok {
		writeError(w, http.StatusBadRequest, fmt.Errorf("module %q is not stateful", req.ModuleID))
		return
	}
	if pr, ok := m.(synth.ParamRanger); ok {
		if lo, hi, ok := pr.ParamRange(req.Key); ok && (req.Value < lo || req.Value > hi) {
			writeError(w, http.StatusBadRequest, fmt.Errorf("value %v out of range [%v, %v]", req.Value, lo, hi))
			return
		}
	}
	sm.SetParams(map[string]any{req.Key: req.Value})
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "moduleId": req.ModuleID, "key": req.Key, "value": req.Value})
}

func (s *Server) handleSave(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	if err := s.pb.SaveFile(s.opts.PresetPath); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"saved": s.opts.PresetPath})
}

func (s *Server) handleLoad(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	if err := s.pb.LoadFile(s.opts.PresetPath); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.mu.Lock()
	s.patchName = "preset"
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, s.State())
}

func (s *Server) handlePatch(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeError(w, http.StatusMethodNotAllowed, errors.New("POST required"))
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := decodeJSON(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	built, _, err := patches.Build(req.Name)
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	preset, err := built.SavePreset()
	if err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	if err := s.pb.LoadPreset(preset); err != nil {
		writeError(w, http.StatusInternalServerError, err)
		return
	}
	s.mu.Lock()
	s.patchName = req.Name
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, s.State())
}

func (s *Server) handleScope(w http.ResponseWriter, r *http.Request) {
	if s.opts.Tap == nil {
		writeError(w, http.StatusNotFound, errors.New("no scope tap configured"))
		return
	}
	s.mu.Lock()
	s.opts.Tap.SnapshotInto(&s.snapshot)
	snap := &s.snapshot
	const n = 256
	if cap(s.scopeBuf.Left) < n {
		s.scopeBuf.Left = make([]float64, n)
		s.scopeBuf.Right = make([]float64, n)
	} else {
		s.scopeBuf.Left = s.scopeBuf.Left[:n]
		s.scopeBuf.Right = s.scopeBuf.Right[:n]
	}
	for i := 0; i < n; i++ {
		s.scopeBuf.Left[i] = 0.5 * (snap.Left[2*i] + snap.Left[2*i+1])
		s.scopeBuf.Right[i] = 0.5 * (snap.Right[2*i] + snap.Right[2*i+1])
	}
	if cap(s.scopeBuf.Bands) < synth.SpectrumBands {
		s.scopeBuf.Bands = make([]float64, synth.SpectrumBands)
	} else {
		s.scopeBuf.Bands = s.scopeBuf.Bands[:synth.SpectrumBands]
	}
	copy(s.scopeBuf.Bands, snap.Bands[:])
	s.scopeBuf.PeakL = snap.PeakL
	s.scopeBuf.PeakR = snap.PeakR
	s.scopeBuf.RMSL = snap.RMSL
	s.scopeBuf.RMSR = snap.RMSR
	out := s.scopeBuf
	s.mu.Unlock()
	writeJSON(w, http.StatusOK, out)
}

func queryUint8(r *http.Request, name string) (uint8, error) {
	raw := r.URL.Query().Get(name)
	if raw == "" {
		return 0, fmt.Errorf("missing %q query parameter", name)
	}
	v, err := strconv.Atoi(raw)
	if err != nil || v < 0 || v > 127 {
		return 0, fmt.Errorf("%q must be an integer in 0..127", name)
	}
	return uint8(v), nil
}

// handleMIDICC is the HTTP/Strudel bridge for control-change messages:
// /api/midi/cc?cc=102&val=1
func (s *Server) handleMIDICC(w http.ResponseWriter, r *http.Request) {
	if s.opts.OnCC == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("MIDI bridge not configured"))
		return
	}
	cc, err := queryUint8(r, "cc")
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	val, err := queryUint8(r, "val")
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	s.opts.OnCC(cc, val)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "cc": cc, "val": val})
}

// handleMIDINote triggers/releases a note via HTTP:
// /api/midi/note?key=60&vel=100 (vel=0 or off=1 releases the note).
func (s *Server) handleMIDINote(w http.ResponseWriter, r *http.Request) {
	if s.opts.OnNoteOn == nil && s.opts.OnNoteOff == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("MIDI bridge not configured"))
		return
	}
	key, err := queryUint8(r, "key")
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	vel := uint8(100)
	if raw := r.URL.Query().Get("vel"); raw != "" {
		vel, err = queryUint8(r, "vel")
		if err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	off := r.URL.Query().Get("off") == "1" || vel == 0
	if off {
		if s.opts.OnNoteOff != nil {
			s.opts.OnNoteOff(key)
		}
	} else if s.opts.OnNoteOn != nil {
		s.opts.OnNoteOn(key, vel)
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "key": key, "vel": vel, "off": off})
}

// handleMIDIClock forwards MIDI clock events via HTTP:
// /api/midi/clock?event=tick|start|stop
func (s *Server) handleMIDIClock(w http.ResponseWriter, r *http.Request) {
	if s.opts.OnClock == nil {
		writeError(w, http.StatusServiceUnavailable, errors.New("MIDI bridge not configured"))
		return
	}
	event := r.URL.Query().Get("event")
	if event == "" {
		event = "tick"
	}
	switch event {
	case "tick", "start", "stop":
	default:
		writeError(w, http.StatusBadRequest, fmt.Errorf("unknown clock event %q", event))
		return
	}
	s.opts.OnClock(event)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "event": event})
}
