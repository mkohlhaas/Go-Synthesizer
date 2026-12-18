package web

import (
	"bytes"
	"encoding/json"
	"math"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/schmidh/go-synthesizer/synth"
	_ "github.com/schmidh/go-synthesizer/synth/modules"
	"github.com/schmidh/go-synthesizer/synth/patches"
)

func newTestServer(t *testing.T, tap *synth.ScopeTap) (*Server, *httptest.Server, *synth.PatchBay) {
	t.Helper()
	pb, _, err := patches.Build("acid")
	if err != nil {
		t.Fatalf("build acid: %v", err)
	}
	dir := t.TempDir()
	srv := New(pb, Options{
		PresetPath: filepath.Join(dir, "preset.json"),
		Tap:        tap,
		PatchName:  "acid",
	})
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts, pb
}

func postJSON(t *testing.T, url string, body any) *http.Response {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.Post(url, "application/json", bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	return resp
}

func decodeState(t *testing.T, resp *http.Response) RackStateDTO {
	t.Helper()
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, want 200", resp.StatusCode)
	}
	var st RackStateDTO
	if err := json.NewDecoder(resp.Body).Decode(&st); err != nil {
		t.Fatal(err)
	}
	return st
}

func TestIndexAndState(t *testing.T) {
	_, ts, _ := newTestServer(t, nil)
	resp, err := http.Get(ts.URL + "/")
	if err != nil {
		t.Fatal(err)
	}
	body := new(bytes.Buffer)
	_, _ = body.ReadFrom(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != 200 || !strings.Contains(body.String(), "Go Modular Synthesizer") {
		t.Fatalf("index status=%d body=%q", resp.StatusCode, body.String()[:min(len(body.String()), 80)])
	}

	resp, err = http.Get(ts.URL + "/api/state")
	if err != nil {
		t.Fatal(err)
	}
	st := decodeState(t, resp)
	if st.PatchName != "acid" || len(st.Modules) == 0 || len(st.Connections) == 0 {
		t.Fatalf("unexpected state: patch=%q modules=%d conns=%d", st.PatchName, len(st.Modules), len(st.Connections))
	}
	if !strings.Contains(st.Mermaid, "graph LR") {
		t.Errorf("mermaid missing graph header: %q", st.Mermaid)
	}
	foundFilter := false
	for _, m := range st.Modules {
		if m.ID == "VCF_1" {
			foundFilter = true
			if m.Type != "SVFilter" {
				t.Errorf("VCF_1 type = %q, want SVFilter", m.Type)
			}
			if _, ok := m.Ranges["cutoff"]; !ok {
				t.Errorf("VCF_1 missing cutoff range: %v", m.Ranges)
			}
		}
	}
	if !foundFilter {
		t.Error("VCF_1 missing from state modules")
	}
	if len(st.Patches) != 4 {
		t.Errorf("patches = %v, want 4 demo patches", st.Patches)
	}
}

func TestConnectDisconnectAndParam(t *testing.T) {
	_, ts, pb := newTestServer(t, nil)
	before := len(pb.Connections())

	resp := postJSON(t, ts.URL+"/api/connect", synth.Connection{
		FromID: "VCO_1", FromPort: "pulse", ToID: "VCF_1", ToPort: "in",
	})
	st := decodeState(t, resp)
	if len(st.Connections) != before+1 {
		t.Fatalf("connections = %d, want %d", len(st.Connections), before+1)
	}

	resp = postJSON(t, ts.URL+"/api/disconnect", synth.Connection{
		FromID: "VCO_1", FromPort: "pulse", ToID: "VCF_1", ToPort: "in",
	})
	st = decodeState(t, resp)
	if len(st.Connections) != before {
		t.Fatalf("connections after disconnect = %d, want %d", len(st.Connections), before)
	}

	resp = postJSON(t, ts.URL+"/api/param", map[string]any{
		"moduleId": "VCF_1", "key": "cutoff", "value": 777.0,
	})
	if resp.StatusCode != 200 {
		t.Fatalf("param status = %d", resp.StatusCode)
	}
	resp.Body.Close()
	m, _ := pb.Module("VCF_1")
	sm := m.(synth.StatefulModule)
	if got := sm.GetParams()["cutoff"]; got != 777.0 {
		t.Errorf("cutoff = %v, want 777", got)
	}

	// Out-of-range values are rejected.
	resp = postJSON(t, ts.URL+"/api/param", map[string]any{
		"moduleId": "VCF_1", "key": "cutoff", "value": 1e9,
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("out-of-range param status = %d, want 400", resp.StatusCode)
	}
	resp.Body.Close()

	// Invalid connection is rejected.
	resp = postJSON(t, ts.URL+"/api/connect", synth.Connection{
		FromID: "VCO_1", FromPort: "nope", ToID: "VCF_1", ToPort: "in",
	})
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad connect status = %d, want 400", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestSpawnRemoveAndPatchSwitch(t *testing.T) {
	_, ts, pb := newTestServer(t, nil)
	before := len(pb.IDs())
	resp := postJSON(t, ts.URL+"/api/spawn", map[string]any{"type": "SVFilter", "x": 40.0, "y": 60.0})
	st := decodeState(t, resp)
	if len(st.Modules) != before+1 {
		t.Fatalf("modules after spawn = %d, want %d", len(st.Modules), before+1)
	}
	var spawned string
	for _, m := range st.Modules {
		if m.ID != "VCF_1" && m.Type == "SVFilter" {
			spawned = m.ID
		}
	}
	if spawned == "" {
		t.Fatal("spawned SVFilter not found")
	}

	resp, err := http.Post(ts.URL+"/api/remove?id="+spawned, "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	st = decodeState(t, resp)
	if len(st.Modules) != before {
		t.Fatalf("modules after remove = %d, want %d", len(st.Modules), before)
	}

	// AudioOut cannot be removed.
	resp, err = http.Post(ts.URL+"/api/remove?id=Speakers", "application/json", nil)
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("remove AudioOut status = %d, want 400", resp.StatusCode)
	}
	resp.Body.Close()

	// Switch to the pad patch.
	resp = postJSON(t, ts.URL+"/api/patch", map[string]any{"name": "pad"})
	st = decodeState(t, resp)
	if st.PatchName != "pad" {
		t.Errorf("patchName = %q, want pad", st.PatchName)
	}
	hasChords := false
	for _, m := range st.Modules {
		if m.ID == "Chords" {
			hasChords = true
		}
	}
	if !hasChords {
		t.Error("pad patch missing Chords module")
	}
}

func TestSaveLoadPreset(t *testing.T) {
	_, ts, _ := newTestServer(t, nil)
	resp := postJSON(t, ts.URL+"/api/save", map[string]any{})
	if resp.StatusCode != 200 {
		t.Fatalf("save status = %d", resp.StatusCode)
	}
	resp.Body.Close()

	resp = postJSON(t, ts.URL+"/api/patch", map[string]any{"name": "pluck"})
	resp.Body.Close()

	resp = postJSON(t, ts.URL+"/api/load", map[string]any{})
	st := decodeState(t, resp)
	if st.PatchName != "preset" {
		t.Errorf("patchName after load = %q, want preset", st.PatchName)
	}
	found := false
	for _, m := range st.Modules {
		if m.ID == "VCF_1" {
			found = true
		}
		if m.ID == "PluckSeq" {
			t.Error("pluck module survived preset load of acid preset")
		}
	}
	if !found {
		t.Error("loaded preset missing VCF_1 from acid")
	}
}

func TestScopeEndpoint(t *testing.T) {
	tap := synth.NewScopeTap("test")
	_, ts, _ := newTestServer(t, tap)
	// No samples yet: still returns arrays.
	resp, err := http.Get(ts.URL + "/api/scope")
	if err != nil {
		t.Fatal(err)
	}
	var sc ScopeDTO
	if err := json.NewDecoder(resp.Body).Decode(&sc); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if len(sc.Left) != 256 || len(sc.Right) != 256 || len(sc.Bands) != synth.SpectrumBands {
		t.Fatalf("scope lengths = %d/%d/%d", len(sc.Left), len(sc.Right), len(sc.Bands))
	}

	left := make([]float64, synth.BlockSize)
	right := make([]float64, synth.BlockSize)
	for i := range left {
		left[i] = 0.5
		right[i] = -0.25
	}
	tap.PushStereo(left, right)
	resp, err = http.Get(ts.URL + "/api/scope")
	if err != nil {
		t.Fatal(err)
	}
	if err := json.NewDecoder(resp.Body).Decode(&sc); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if math.Abs(sc.PeakL-0.5) > 0.01 || math.Abs(sc.PeakR-0.25) > 0.01 {
		t.Errorf("peaks = %v/%v, want magnitudes 0.5/0.25", sc.PeakL, sc.PeakR)
	}

	// Without a tap the endpoint is 404.
	_, ts2, _ := newTestServer(t, nil)
	resp, err = http.Get(ts2.URL + "/api/scope")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusNotFound {
		t.Errorf("scope without tap status = %d, want 404", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestMethodNotAllowed(t *testing.T) {
	_, ts, _ := newTestServer(t, nil)
	resp, err := http.Get(ts.URL + "/api/connect")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("GET /api/connect status = %d, want 405", resp.StatusCode)
	}
	resp.Body.Close()
}

func TestMIDIBridgeEndpoints(t *testing.T) {
	pb, _, err := patches.Build("acid")
	if err != nil {
		t.Fatal(err)
	}
	var (
		gotCC    [2]uint8
		ccCalls  int
		gotKey   uint8
		gotVel   uint8
		onCalls  int
		offKey   uint8
		offCalls int
		clockEv  string
	)
	srv := New(pb, Options{
		PresetPath: filepath.Join(t.TempDir(), "preset.json"),
		OnCC: func(cc, val uint8) {
			gotCC = [2]uint8{cc, val}
			ccCalls++
		},
		OnNoteOn: func(key, vel uint8) {
			gotKey, gotVel = key, vel
			onCalls++
		},
		OnNoteOff: func(key uint8) {
			offKey = key
			offCalls++
		},
		OnClock: func(ev string) { clockEv = ev },
	})
	ts := httptest.NewServer(srv.Handler())
	defer ts.Close()

	get := func(path string) *http.Response {
		resp, err := http.Get(ts.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		return resp
	}

	resp := get("/api/midi/cc?cc=102&val=2")
	if resp.StatusCode != 200 {
		t.Fatalf("cc status = %d", resp.StatusCode)
	}
	resp.Body.Close()
	if ccCalls != 1 || gotCC != [2]uint8{102, 2} {
		t.Errorf("OnCC = %d calls %v", ccCalls, gotCC)
	}

	resp = get("/api/midi/cc?cc=999&val=1")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("invalid cc status = %d, want 400", resp.StatusCode)
	}
	resp.Body.Close()

	resp = get("/api/midi/note?key=60&vel=100")
	resp.Body.Close()
	if onCalls != 1 || gotKey != 60 || gotVel != 100 {
		t.Errorf("OnNoteOn = %d calls key=%d vel=%d", onCalls, gotKey, gotVel)
	}
	resp = get("/api/midi/note?key=60&vel=0")
	resp.Body.Close()
	if offCalls != 1 || offKey != 60 {
		t.Errorf("OnNoteOff = %d calls key=%d", offCalls, offKey)
	}

	for _, ev := range []string{"tick", "start", "stop"} {
		resp = get("/api/midi/clock?event=" + ev)
		resp.Body.Close()
		if clockEv != ev {
			t.Errorf("clock event = %q, want %q", clockEv, ev)
		}
	}
	resp = get("/api/midi/clock?event=bogus")
	if resp.StatusCode != http.StatusBadRequest {
		t.Errorf("bad clock event status = %d, want 400", resp.StatusCode)
	}
	resp.Body.Close()

	// Without callbacks the bridge reports 503.
	_, ts2, _ := newTestServer(t, nil)
	resp, err = http.Get(ts2.URL + "/api/midi/cc?cc=1&val=1")
	if err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("unconfigured bridge status = %d, want 503", resp.StatusCode)
	}
	resp.Body.Close()
}
