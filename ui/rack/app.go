// Package rack implements the native Ebitengine modular synthesizer rack:
// draggable modules, click-drag patching, parameter knobs, a toolbar, JSON
// preset loading/saving and three Kage GPU scopes (waveform, 64-band spectrum
// and stereo Lissajous goniometer).
package rack

import (
	"fmt"
	"strings"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/inpututil"

	"github.com/schmidh/go-synthesizer/synth"
	"github.com/schmidh/go-synthesizer/synth/patches"
)

// Window and layout dimensions.
const (
	WindowW   = 1280
	WindowH   = 800
	ScopeH    = 150
	ToolbarH  = 44
	RackY     = ScopeH + ToolbarH
	statusTTL = 2.5
)

// Options configures a rack window session.
type Options struct {
	PatchName  string
	PresetPath string
	AutoPlay   bool
}

// Button is a clickable toolbar or palette button in logical screen space.
type Button struct {
	Label  string
	Action string
	X, Y   float32
	W, H   float32
	Active bool
}

// App is the Ebitengine game implementing the rack GUI.
type App struct {
	pb    *synth.PatchBay
	tap   *synth.ScopeTap
	audio *AudioEngine

	waveShader *ebiten.Shader
	specShader *ebiten.Shader
	lissShader *ebiten.Shader
	shaderErr  error

	camX, camY float32
	zoom       float32

	scene      *Scene
	sceneRev   uint64
	sceneDirty bool

	selected     string
	draggingNode string
	dragOffX     float32
	dragOffY     float32
	dragMoved    bool

	draggingKnob  *Knob
	knobStartY    int
	knobStartNorm float32

	draggingCable bool
	cableJack     Jack
	cablePos      Point

	panning        bool
	panButton      ebiten.MouseButton
	panStartMouseX int
	panStartMouseY int
	panStartCamX   float32
	panStartCamY   float32

	paletteOpen    bool
	paletteX       float32
	paletteY       float32
	paletteW       float32
	paletteH       float32
	buttons        []Button
	paletteButtons []Button

	statusMsg   string
	statusTimer float64

	patchName  string
	presetPath string
	autoPlay   bool
	autoPlayed bool

	snapshot synth.ScopeSnapshot
	waveBuf  [512]float32
	bandsBuf [64]float32
	leftBuf  [256]float32
	rightBuf [256]float32
	time     float32
}

// NewApp constructs the rack application around an existing patch bay.
func NewApp(pb *synth.PatchBay, opts Options) *App {
	if pb == nil {
		pb = synth.NewPatchBay()
	}
	if opts.PresetPath == "" {
		opts.PresetPath = "patch_preset.json"
	}
	EnsureLayout(pb)
	_ = pb.Compile()
	tap := synth.NewScopeTap("__gui_scope")
	a := &App{
		pb:         pb,
		tap:        tap,
		audio:      NewAudioEngine(tap),
		zoom:       1,
		patchName:  opts.PatchName,
		presetPath: opts.PresetPath,
		autoPlay:   opts.AutoPlay,
		sceneDirty: true,
	}
	a.waveShader, a.specShader, a.lissShader, a.shaderErr = compileShaders()
	a.scene = BuildScene(pb)
	a.sceneRev = pb.Revision()
	if a.shaderErr != nil {
		a.setStatus("Shader error: " + a.shaderErr.Error())
	}
	return a
}

// Run opens the rack window and runs the Ebitengine main loop.
func Run(pb *synth.PatchBay, opts Options) error {
	app := NewApp(pb, opts)
	ebiten.SetWindowSize(WindowW, WindowH)
	ebiten.SetWindowTitle("Go Synthesizer Rack")
	ebiten.SetTPS(60)
	err := ebiten.RunGame(app)
	app.audio.Close()
	return err
}

// Layout implements ebiten.Game with a fixed logical resolution.
func (a *App) Layout(outsideWidth, outsideHeight int) (int, int) {
	return WindowW, WindowH
}

func (a *App) ensureScene() {
	rev := a.pb.Revision()
	if a.scene == nil || a.sceneDirty || rev != a.sceneRev {
		a.scene = BuildScene(a.pb)
		a.sceneRev = rev
		a.sceneDirty = false
	}
}

func (a *App) screenToCanvas(p Point) Point {
	return Point{
		X: a.camX + p.X/a.zoom,
		Y: a.camY + (p.Y-RackY)/a.zoom,
	}
}

func (a *App) canvasToScreen(p Point) Point {
	return Point{
		X: (p.X - a.camX) * a.zoom,
		Y: RackY + (p.Y-a.camY)*a.zoom,
	}
}

func (a *App) setStatus(msg string) {
	a.statusMsg = msg
	a.statusTimer = statusTTL
}

func (a *App) zoomAt(p Point, delta float32) {
	canvas := a.screenToCanvas(p)
	newZoom := a.zoom * (1 + delta*0.12)
	if newZoom < 0.35 {
		newZoom = 0.35
	} else if newZoom > 2.5 {
		newZoom = 2.5
	}
	a.zoom = newZoom
	a.camX = canvas.X - p.X/newZoom
	a.camY = canvas.Y - (p.Y-RackY)/newZoom
}

func (a *App) startPan(btn ebiten.MouseButton, mx, my int) {
	a.panning = true
	a.panButton = btn
	a.panStartMouseX = mx
	a.panStartMouseY = my
	a.panStartCamX = a.camX
	a.panStartCamY = a.camY
}

func (a *App) fitView() {
	a.ensureScene()
	if len(a.scene.Nodes) == 0 {
		a.camX, a.camY, a.zoom = 0, 0, 1
		return
	}
	minX, minY := a.scene.Nodes[0].X, a.scene.Nodes[0].Y
	maxX, maxY := minX+a.scene.Nodes[0].W, minY+a.scene.Nodes[0].H
	for _, n := range a.scene.Nodes[1:] {
		if n.X < minX {
			minX = n.X
		}
		if n.Y < minY {
			minY = n.Y
		}
		if n.X+n.W > maxX {
			maxX = n.X + n.W
		}
		if n.Y+n.H > maxY {
			maxY = n.Y + n.H
		}
	}
	rackW := float32(WindowW)
	rackH := float32(WindowH - RackY)
	margin := float32(50)
	cw, ch := maxX-minX, maxY-minY
	z := float32(1)
	if cw > 0 && rackW-2*margin > 0 {
		z = (rackW - 2*margin) / cw
	}
	if ch > 0 && rackH-2*margin > 0 {
		zy := (rackH - 2*margin) / ch
		if zy < z {
			z = zy
		}
	}
	if z < 0.35 {
		z = 0.35
	} else if z > 1.5 {
		z = 1.5
	}
	a.zoom = z
	a.camX = minX - (rackW-cw*z)/(2*z)
	a.camY = minY - (rackH-ch*z)/(2*z)
}

func (a *App) togglePlay() {
	if a.audio.Playing() {
		a.audio.Stop()
		a.setStatus("Paused")
		return
	}
	a.startAudio()
}

func (a *App) startAudio() {
	out := FindStereoOut(a.pb)
	if out == nil {
		a.setStatus("No AudioOut module in patch")
		return
	}
	if err := a.audio.Play(a.pb, out); err != nil {
		a.setStatus("Audio unavailable: " + err.Error())
		return
	}
	a.setStatus("Playing")
}

func (a *App) restartAudioIfPlaying(wasPlaying bool) {
	if !wasPlaying {
		return
	}
	a.audio.Stop()
	if FindStereoOut(a.pb) != nil {
		a.startAudio()
	}
}

func (a *App) switchPatch(name string) {
	built, _, err := patches.Build(name)
	if err != nil {
		a.setStatus(err.Error())
		return
	}
	preset, err := built.SavePreset()
	if err != nil {
		a.setStatus(err.Error())
		return
	}
	wasPlaying := a.audio.Playing()
	if wasPlaying {
		a.audio.Stop()
	}
	if err := a.pb.LoadPreset(preset); err != nil {
		a.setStatus(err.Error())
		a.restartAudioIfPlaying(wasPlaying)
		return
	}
	EnsureLayout(a.pb)
	_ = a.pb.Compile()
	a.patchName = name
	a.selected = ""
	a.paletteOpen = false
	a.draggingCable = false
	a.draggingNode = ""
	a.draggingKnob = nil
	a.camX, a.camY, a.zoom = 0, 0, 1
	a.sceneDirty = true
	if wasPlaying {
		a.startAudio()
	} else {
		a.setStatus("Loaded patch " + name)
	}
}

func (a *App) savePreset() {
	if err := a.pb.SaveFile(a.presetPath); err != nil {
		a.setStatus("Save failed: " + err.Error())
		return
	}
	a.setStatus("Saved " + a.presetPath)
}

func (a *App) loadPreset() {
	wasPlaying := a.audio.Playing()
	if wasPlaying {
		a.audio.Stop()
	}
	if err := a.pb.LoadFile(a.presetPath); err != nil {
		a.setStatus("Load failed: " + err.Error())
		a.restartAudioIfPlaying(wasPlaying)
		return
	}
	EnsureLayout(a.pb)
	_ = a.pb.Compile()
	a.patchName = "preset"
	a.selected = ""
	a.paletteOpen = false
	a.draggingCable = false
	a.draggingNode = ""
	a.draggingKnob = nil
	a.sceneDirty = true
	if wasPlaying {
		a.startAudio()
	} else {
		a.setStatus("Loaded " + a.presetPath)
	}
}

func (a *App) deleteModule(id string) {
	if id == "" {
		return
	}
	wasPlaying := a.audio.Playing()
	if err := a.pb.Remove(id); err != nil {
		a.setStatus(err.Error())
		return
	}
	if a.selected == id {
		a.selected = ""
	}
	_ = a.pb.Compile()
	a.sceneDirty = true
	a.setStatus("Removed " + id)
	a.restartAudioIfPlaying(wasPlaying)
}

func (a *App) disconnectJack(j Jack) {
	conns := a.pb.Connections()
	removed := 0
	for _, c := range conns {
		match := false
		if j.IsOutput {
			match = c.FromID == j.ModuleID && c.FromPort == j.Port
		} else {
			match = c.ToID == j.ModuleID && c.ToPort == j.Port
		}
		if match {
			if err := a.pb.Disconnect(c); err == nil {
				removed++
			}
		}
	}
	if removed > 0 {
		_ = a.pb.Compile()
		a.sceneDirty = true
		a.setStatus(fmt.Sprintf("Unplugged %d cable(s) from %s.%s", removed, j.ModuleID, j.Port))
	}
}

func (a *App) spawnModule(typeName string) {
	a.ensureScene()
	center := a.screenToCanvas(Point{X: WindowW / 2, Y: (RackY + WindowH) / 2})
	spot := a.scene.FreeSpot(center.X, center.Y)
	m, err := a.pb.Spawn(typeName, "", float64(spot.X), float64(spot.Y))
	if err != nil {
		a.setStatus(err.Error())
		return
	}
	_ = a.pb.Compile()
	a.selected = m.ID()
	a.paletteOpen = false
	a.sceneDirty = true
	a.setStatus("Added " + typeName + " (" + m.ID() + ")")
}

func (a *App) setKnobNorm(k Knob, norm float32) {
	if norm < 0 {
		norm = 0
	} else if norm > 1 {
		norm = 1
	}
	m, ok := a.pb.Module(k.ModuleID)
	if !ok {
		return
	}
	sm, ok := m.(synth.StatefulModule)
	if !ok {
		return
	}
	val := k.Min + float64(norm)*(k.Max-k.Min)
	sm.SetParams(map[string]any{k.Key: val})
	if a.scene != nil {
		for i := range a.scene.Knobs {
			if a.scene.Knobs[i].ModuleID == k.ModuleID && a.scene.Knobs[i].Key == k.Key {
				a.scene.Knobs[i].Norm = norm
				a.scene.Knobs[i].Value = val
				break
			}
		}
	}
}

func (a *App) doAction(action string) {
	switch {
	case action == "play":
		a.togglePlay()
	case strings.HasPrefix(action, "patch:"):
		a.switchPatch(strings.TrimPrefix(action, "patch:"))
	case action == "save":
		a.savePreset()
	case action == "load":
		a.loadPreset()
	case action == "mermaid":
		fmt.Print(a.pb.ToMermaid())
		a.setStatus("Mermaid diagram printed to terminal")
	case action == "add":
		a.paletteOpen = !a.paletteOpen
		if a.paletteOpen {
			a.layoutPalette()
		}
	case strings.HasPrefix(action, "spawn:"):
		a.spawnModule(strings.TrimPrefix(action, "spawn:"))
	case action == "fit":
		a.fitView()
		a.setStatus("Fit view to patch")
	}
}

func (a *App) layoutButtons() {
	btns := a.buttons[:0]
	x := float32(8)
	y := float32(ScopeH + 7)
	h := float32(30)
	add := func(label, action string, active bool) {
		w := textW(label) + 16
		btns = append(btns, Button{Label: label, Action: action, X: x, Y: y, W: w, H: h, Active: active})
		x += w + 6
	}
	for _, name := range patches.Names() {
		label := name
		if len(label) > 0 {
			label = strings.ToUpper(label[:1]) + label[1:]
		}
		add(label, "patch:"+name, a.patchName == name)
	}
	if a.audio.Playing() {
		add("Stop", "play", true)
	} else {
		add("Play", "play", false)
	}
	add("Save", "save", false)
	add("Load", "load", false)
	add("Mermaid", "mermaid", false)
	if a.paletteOpen {
		add("Close", "add", true)
	} else {
		add("+ Add", "add", false)
	}
	add("Fit", "fit", false)
	a.buttons = btns
}

func (a *App) layoutPalette() {
	types := a.pb.Registry().SortedTypes()
	const cols = 2
	const btnW = 136
	const btnH = 24
	const gap = 4
	a.paletteX = 10
	a.paletteY = RackY + 10
	a.paletteW = float32(cols*btnW + (cols-1)*gap + 16)
	rows := (len(types) + cols - 1) / cols
	a.paletteH = float32(rows*(btnH+gap) + 26)
	btns := a.paletteButtons[:0]
	for i, t := range types {
		r := i / cols
		c := i % cols
		btns = append(btns, Button{
			Label:  t,
			Action: "spawn:" + t,
			X:      a.paletteX + 8 + float32(c)*(btnW+gap),
			Y:      a.paletteY + 22 + float32(r)*(btnH+gap),
			W:      btnW,
			H:      btnH,
		})
	}
	a.paletteButtons = btns
}

func (a *App) inPalette(p Point) bool {
	return a.paletteOpen &&
		p.X >= a.paletteX && p.X <= a.paletteX+a.paletteW &&
		p.Y >= a.paletteY && p.Y <= a.paletteY+a.paletteH
}

func buttonAt(btns []Button, p Point) (Button, bool) {
	for i := len(btns) - 1; i >= 0; i-- {
		b := btns[i]
		if p.X >= b.X && p.X <= b.X+b.W && p.Y >= b.Y && p.Y <= b.Y+b.H {
			return b, true
		}
	}
	return Button{}, false
}

func (a *App) hitDelete(n NodeBox, cp Point) bool {
	if n.Type == "AudioOut" {
		return false
	}
	return cp.X >= n.X+n.W-20 && cp.X <= n.X+n.W-4 &&
		cp.Y >= n.Y+5 && cp.Y <= n.Y+21
}

func (a *App) handleKeys() {
	if inpututil.IsKeyJustPressed(ebiten.KeySpace) {
		a.togglePlay()
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyM) {
		a.doAction("mermaid")
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyS) {
		a.doAction("save")
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyL) {
		a.doAction("load")
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyF) {
		a.doAction("fit")
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyTab) {
		a.doAction("add")
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyDelete) || inpututil.IsKeyJustPressed(ebiten.KeyBackspace) {
		if a.selected != "" {
			a.deleteModule(a.selected)
		}
	}
	if inpututil.IsKeyJustPressed(ebiten.KeyEscape) {
		a.draggingCable = false
		a.draggingKnob = nil
		a.draggingNode = ""
		a.panning = false
		a.selected = ""
		a.paletteOpen = false
	}
}

// Update implements ebiten.Game.
func (a *App) Update() error {
	a.time += 1.0 / 60.0
	if a.statusTimer > 0 {
		a.statusTimer -= 1.0 / 60.0
		if a.statusTimer <= 0 {
			a.statusMsg = ""
		}
	}
	if a.autoPlay && !a.autoPlayed {
		a.autoPlayed = true
		a.startAudio()
	}

	a.ensureScene()
	mx, my := ebiten.CursorPosition()
	mp := Point{X: float32(mx), Y: float32(my)}
	inRack := mx >= 0 && mx <= WindowW && my >= RackY && my <= WindowH
	cp := a.screenToCanvas(mp)

	a.handleKeys()
	a.ensureScene()
	a.layoutButtons()
	if a.paletteOpen {
		a.layoutPalette()
	}

	if inRack && !a.inPalette(mp) {
		if _, wy := ebiten.Wheel(); wy != 0 {
			a.zoomAt(mp, float32(wy))
			cp = a.screenToCanvas(mp)
		}
	}

	// Toolbar / palette clicks.
	if inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonLeft) {
		if my < RackY {
			if btn, ok := buttonAt(a.buttons, mp); ok {
				a.doAction(btn.Action)
				return nil
			}
			return nil
		}
		if a.inPalette(mp) {
			if btn, ok := buttonAt(a.paletteButtons, mp); ok {
				a.doAction(btn.Action)
			}
			return nil
		}
	}

	// Pan with middle mouse anywhere in the rack, or right mouse on the
	// background (right clicking a jack unplugs it instead).
	if inRack && !a.inPalette(mp) {
		if inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonMiddle) {
			a.startPan(ebiten.MouseButtonMiddle, mx, my)
		}
		if inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonRight) {
			if jack, ok := a.scene.JackAt(cp, 10/a.zoom); ok {
				a.disconnectJack(jack)
			} else {
				a.startPan(ebiten.MouseButtonRight, mx, my)
			}
		}
	}
	if a.panning {
		if !ebiten.IsMouseButtonPressed(a.panButton) {
			a.panning = false
		} else {
			a.camX = a.panStartCamX - float32(mx-a.panStartMouseX)/a.zoom
			a.camY = a.panStartCamY - float32(my-a.panStartMouseY)/a.zoom
			cp = a.screenToCanvas(mp)
		}
	}

	// Left press: start a cable, grab a knob, drag a module or pan the canvas.
	if inpututil.IsMouseButtonJustPressed(ebiten.MouseButtonLeft) && inRack && !a.inPalette(mp) {
		if jack, ok := a.scene.JackAt(cp, 10/a.zoom); ok {
			a.draggingCable = true
			a.cableJack = jack
			a.cablePos = cp
			a.selected = jack.ModuleID
		} else if ki, ok := a.scene.KnobAt(cp, (KnobRadius+4)/a.zoom); ok {
			k := a.scene.Knobs[ki]
			a.draggingKnob = &k
			a.knobStartY = my
			a.knobStartNorm = k.Norm
			a.selected = k.ModuleID
		} else if ni, ok := a.scene.NodeAt(cp); ok {
			n := a.scene.Nodes[ni]
			if a.hitDelete(n, cp) {
				a.deleteModule(n.ID)
			} else {
				a.selected = n.ID
				a.draggingNode = n.ID
				a.dragOffX = cp.X - n.X
				a.dragOffY = cp.Y - n.Y
				a.dragMoved = false
			}
		} else {
			a.selected = ""
			a.startPan(ebiten.MouseButtonLeft, mx, my)
		}
	}

	if ebiten.IsMouseButtonPressed(ebiten.MouseButtonLeft) {
		if a.draggingCable {
			a.cablePos = cp
		} else if a.draggingKnob != nil {
			dy := float32(a.knobStartY - my)
			a.setKnobNorm(*a.draggingKnob, a.knobStartNorm+dy/150)
		} else if a.draggingNode != "" {
			if n, ok := a.scene.Node(a.draggingNode); ok {
				nx := cp.X - a.dragOffX
				ny := cp.Y - a.dragOffY
				if !a.dragMoved && (abs32(nx-n.X) > 2 || abs32(ny-n.Y) > 2) {
					a.dragMoved = true
				}
				if a.dragMoved {
					_ = a.pb.SetPosition(a.draggingNode, float64(nx), float64(ny))
					a.sceneDirty = true
				}
			}
		}
	}

	if inpututil.IsMouseButtonJustReleased(ebiten.MouseButtonLeft) {
		if a.draggingCable {
			if target, ok := a.scene.JackAt(cp, 12/a.zoom); ok && target.IsOutput != a.cableJack.IsOutput {
				var from, to Jack
				if a.cableJack.IsOutput {
					from, to = a.cableJack, target
				} else {
					from, to = target, a.cableJack
				}
				if err := a.pb.Connect(from.ModuleID, from.Port, to.ModuleID, to.Port); err != nil {
					a.setStatus(err.Error())
				} else {
					_ = a.pb.Compile()
					a.sceneDirty = true
					a.setStatus(fmt.Sprintf("Patched %s.%s -> %s.%s", from.ModuleID, from.Port, to.ModuleID, to.Port))
				}
			}
			a.draggingCable = false
		}
		a.draggingKnob = nil
		a.draggingNode = ""
		if a.panning && a.panButton == ebiten.MouseButtonLeft {
			a.panning = false
		}
	}
	return nil
}

func abs32(v float32) float32 {
	if v < 0 {
		return -v
	}
	return v
}
