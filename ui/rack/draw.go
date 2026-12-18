package rack

import (
	"fmt"
	"image/color"
	"math"

	"github.com/hajimehoshi/ebiten/v2"
	"github.com/hajimehoshi/ebiten/v2/ebitenutil"
	"github.com/hajimehoshi/ebiten/v2/vector"

	"github.com/schmidh/go-synthesizer/synth"
)

var (
	colBackground = color.NRGBA{R: 14, G: 16, B: 20, A: 255}
	colRack       = color.NRGBA{R: 18, G: 21, B: 26, A: 255}
	colGrid       = color.NRGBA{R: 255, G: 255, B: 255, A: 14}
	colNodeBody   = color.NRGBA{R: 30, G: 34, B: 41, A: 255}
	colNodeBorder = color.NRGBA{R: 62, G: 70, B: 82, A: 255}
	colSelected   = color.NRGBA{R: 110, G: 231, B: 255, A: 255}
	colText       = color.NRGBA{R: 225, G: 232, B: 242, A: 255}
	colTextDim    = color.NRGBA{R: 155, G: 166, B: 184, A: 255}
	colToolbar    = color.NRGBA{R: 22, G: 25, B: 31, A: 255}
	colButton     = color.NRGBA{R: 42, G: 48, B: 59, A: 255}
	colButtonOn   = color.NRGBA{R: 52, G: 118, B: 184, A: 255}
	colButtonEdge = color.NRGBA{R: 84, G: 94, B: 112, A: 255}
	colPanel      = color.NRGBA{R: 24, G: 28, B: 34, A: 246}
	colAudio      = color.NRGBA{R: 74, G: 222, B: 128, A: 255}
	colCV         = color.NRGBA{R: 96, G: 165, B: 250, A: 255}
	colGate       = color.NRGBA{R: 251, G: 146, B: 60, A: 255}
	colKnobBody   = color.NRGBA{R: 44, G: 50, B: 61, A: 255}
	colKnobRim    = color.NRGBA{R: 96, G: 108, B: 126, A: 255}
	colKnobInd    = color.NRGBA{R: 120, G: 235, B: 255, A: 255}
)

func signalColor(t synth.SignalType) color.NRGBA {
	switch t {
	case synth.SignalCV:
		return colCV
	case synth.SignalGate:
		return colGate
	default:
		return colAudio
	}
}

func groupColor(group string) color.NRGBA {
	if group == "" {
		return color.NRGBA{R: 58, G: 64, B: 74, A: 255}
	}
	palette := []color.NRGBA{
		{R: 52, G: 84, B: 120, A: 255},
		{R: 100, G: 62, B: 110, A: 255},
		{R: 54, G: 104, B: 86, A: 255},
		{R: 120, G: 86, B: 54, A: 255},
		{R: 84, G: 74, B: 130, A: 255},
		{R: 110, G: 58, B: 64, A: 255},
		{R: 52, G: 96, B: 108, A: 255},
	}
	var h uint32 = 2166136261
	for i := 0; i < len(group); i++ {
		h ^= uint32(group[i])
		h *= 16777619
	}
	return palette[int(h%uint32(len(palette)))]
}

func textW(s string) float32 { return float32(len(s)) * 6 }

func truncate(s string, maxChars int) string {
	if maxChars <= 0 {
		return ""
	}
	if len(s) <= maxChars {
		return s
	}
	if maxChars == 1 {
		return s[:1]
	}
	return s[:maxChars-1] + "."
}

// Draw implements ebiten.Game.
func (a *App) Draw(screen *ebiten.Image) {
	a.ensureScene()
	screen.Fill(colBackground)
	vector.DrawFilledRect(screen, 0, RackY, WindowW, WindowH-RackY, colRack, false)
	a.drawGrid(screen)
	a.drawCables(screen)
	a.drawNodes(screen)
	a.drawCablePreview(screen)
	if a.paletteOpen {
		a.drawPalette(screen)
	}
	a.drawScopes(screen)
	a.drawToolbar(screen)
	a.drawStatus(screen)
}

func (a *App) drawGrid(screen *ebiten.Image) {
	step := float32(40)
	for step*a.zoom < 20 {
		step *= 2
	}
	startX := float32(math.Floor(float64(a.camX/step))) * step
	startY := float32(math.Floor(float64(a.camY/step))) * step
	for cx := startX; ; cx += step {
		sx := (cx - a.camX) * a.zoom
		if sx > WindowW {
			break
		}
		if sx >= 0 {
			vector.StrokeLine(screen, sx, RackY, sx, WindowH, 1, colGrid, false)
		}
	}
	for cy := startY; ; cy += step {
		sy := RackY + (cy-a.camY)*a.zoom
		if sy > WindowH {
			break
		}
		if sy >= RackY {
			vector.StrokeLine(screen, 0, sy, WindowW, sy, 1, colGrid, false)
		}
	}
}

func (a *App) drawCables(screen *ebiten.Image) {
	conns := a.pb.Connections()
	flags := a.pb.FeedbackFlags()
	width := 3 * a.zoom
	if width < 1.5 {
		width = 1.5
	} else if width > 4.5 {
		width = 4.5
	}
	const segs = 24
	for ci, c := range conns {
		from, ok1 := a.scene.OutJack(c.FromID, c.FromPort)
		to, ok2 := a.scene.InJack(c.ToID, c.ToPort)
		if !ok1 || !ok2 {
			continue
		}
		p0 := a.canvasToScreen(from.Pos)
		clr := signalColor(from.Signal)
		fb := ci < len(flags) && flags[ci]
		prev := p0
		for i := 1; i <= segs; i++ {
			t := float32(i) / segs
			cur := a.canvasToScreen(CablePoint(from.Pos, to.Pos, t))
			if !fb || i%2 == 1 {
				// Draw a dark outline first for contrast, then the cable.
				vector.StrokeLine(screen, prev.X, prev.Y, cur.X, cur.Y, width+2, color.NRGBA{R: 8, G: 10, B: 14, A: 220}, true)
			}
			prev = cur
		}
		prev = p0
		for i := 1; i <= segs; i++ {
			t := float32(i) / segs
			cur := a.canvasToScreen(CablePoint(from.Pos, to.Pos, t))
			if !fb || i%2 == 1 {
				vector.StrokeLine(screen, prev.X, prev.Y, cur.X, cur.Y, width, clr, true)
			}
			prev = cur
		}
	}
}

func (a *App) drawNodes(screen *ebiten.Image) {
	cx, cy := ebiten.CursorPosition()
	hover := Point{X: float32(cx), Y: float32(cy)}
	for _, n := range a.scene.Nodes {
		sp := a.canvasToScreen(Point{X: n.X, Y: n.Y})
		w := n.W * a.zoom
		h := n.H * a.zoom
		if sp.X+w < 0 || sp.X > WindowW || sp.Y+h < RackY || sp.Y > WindowH {
			continue
		}
		headerH := NodeHeaderH * a.zoom
		// Drop shadow.
		vector.DrawFilledRect(screen, sp.X+4, sp.Y+4, w, h, color.NRGBA{R: 0, G: 0, B: 0, A: 90}, false)
		// Body and header.
		vector.DrawFilledRect(screen, sp.X, sp.Y, w, h, colNodeBody, false)
		hc := groupColor(n.Group)
		vector.DrawFilledRect(screen, sp.X, sp.Y, w, headerH, hc, false)
		if a.selected == n.ID {
			vector.StrokeRect(screen, sp.X, sp.Y, w, h, 2.5, colSelected, true)
		} else {
			vector.StrokeRect(screen, sp.X, sp.Y, w, h, 1.5, colNodeBorder, true)
		}
		// Header title.
		maxChars := int((w - 30) / 6)
		title := truncate(n.ID, maxChars)
		ebitenutil.DebugPrintAt(screen, title, int(sp.X)+7, int(sp.Y)+5)
		// Delete button.
		if n.Type != "AudioOut" {
			dx := int(sp.X + w - 17)
			dy := int(sp.Y) + 5
			ebitenutil.DebugPrintAt(screen, "x", dx, dy)
		}
		// Jacks and labels.
		for _, ji := range n.Inputs {
			j := a.scene.Jacks[ji]
			a.drawJack(screen, j, hover)
			lx := int(sp.X + JackRadius*a.zoom + 5)
			ly := int(a.canvasToScreen(j.Pos).Y) - 4
			ebitenutil.DebugPrintAt(screen, j.Port, lx, ly)
		}
		for _, ji := range n.Outputs {
			j := a.scene.Jacks[ji]
			a.drawJack(screen, j, hover)
			jp := a.canvasToScreen(j.Pos)
			lx := int(jp.X-JackRadius*a.zoom-5) - int(textW(j.Port))
			ly := int(jp.Y) - 4
			ebitenutil.DebugPrintAt(screen, j.Port, lx, ly)
		}
		// Knobs.
		for _, ki := range n.Knobs {
			k := a.scene.Knobs[ki]
			kp := a.canvasToScreen(k.Pos)
			r := KnobRadius * a.zoom
			if r < 4 {
				r = 4
			} else if r > 22 {
				r = 22
			}
			vector.DrawFilledCircle(screen, kp.X, kp.Y, r, colKnobBody, true)
			vector.StrokeCircle(screen, kp.X, kp.Y, r, 1.5, colKnobRim, true)
			ang := (-135.0 + 270.0*float64(k.Norm)) * math.Pi / 180.0
			dx := float32(math.Sin(ang))
			dy := float32(-math.Cos(ang))
			vector.StrokeLine(screen, kp.X+dx*r*0.25, kp.Y+dy*r*0.25, kp.X+dx*r*0.85, kp.Y+dy*r*0.85, 2, colKnobInd, true)
			label := truncate(k.Key, 7)
			lx := int(kp.X) - int(textW(label))/2
			ly := int(kp.Y+r) + 2
			ebitenutil.DebugPrintAt(screen, label, lx, ly)
		}
	}
}

func (a *App) drawJack(screen *ebiten.Image, j Jack, hover Point) {
	jp := a.canvasToScreen(j.Pos)
	r := JackRadius * a.zoom
	if r < 3 {
		r = 3
	} else if r > 9 {
		r = 9
	}
	vector.DrawFilledCircle(screen, jp.X, jp.Y, r+2, color.NRGBA{R: 12, G: 14, B: 18, A: 255}, true)
	vector.DrawFilledCircle(screen, jp.X, jp.Y, r, signalColor(j.Signal), true)
	vector.DrawFilledCircle(screen, jp.X, jp.Y, r*0.42, color.NRGBA{R: 12, G: 14, B: 18, A: 255}, true)
	if distSq(hover, jp) <= (r+5)*(r+5) {
		vector.StrokeCircle(screen, jp.X, jp.Y, r+3, 1.5, colSelected, true)
	}
}

func (a *App) drawCablePreview(screen *ebiten.Image) {
	if !a.draggingCable {
		return
	}
	jackPos := a.cableJack.Pos
	if target, ok := a.scene.JackAt(a.cablePos, 12/a.zoom); ok && target.IsOutput != a.cableJack.IsOutput {
		jackPos = target.Pos
	}
	from := a.cableJack
	var p0, p1 Point
	if from.IsOutput {
		p0 = a.canvasToScreen(from.Pos)
		p1 = a.canvasToScreen(jackPos)
	} else {
		p0 = a.canvasToScreen(jackPos)
		p1 = a.canvasToScreen(from.Pos)
	}
	clr := signalColor(from.Signal)
	previewFrom, previewTo := from.Pos, jackPos
	if !from.IsOutput {
		previewFrom, previewTo = jackPos, from.Pos
	}
	const segs = 20
	prev := p0
	for i := 1; i <= segs; i++ {
		t := float32(i) / segs
		cur := a.canvasToScreen(CablePoint(previewFrom, previewTo, t))
		vector.StrokeLine(screen, prev.X, prev.Y, cur.X, cur.Y, 2.5, clr, true)
		prev = cur
	}
	vector.DrawFilledCircle(screen, p1.X, p1.Y, 4, clr, true)
}

func (a *App) drawPalette(screen *ebiten.Image) {
	vector.DrawFilledRect(screen, a.paletteX, a.paletteY, a.paletteW, a.paletteH, colPanel, false)
	vector.StrokeRect(screen, a.paletteX, a.paletteY, a.paletteW, a.paletteH, 1.5, colButtonEdge, false)
	ebitenutil.DebugPrintAt(screen, "ADD MODULE", int(a.paletteX)+8, int(a.paletteY)+5)
	cx, cy := ebiten.CursorPosition()
	hover := Point{X: float32(cx), Y: float32(cy)}
	for _, b := range a.paletteButtons {
		bg := colButton
		if distInRect(hover, b) {
			bg = colButtonOn
		}
		vector.DrawFilledRect(screen, b.X, b.Y, b.W, b.H, bg, false)
		vector.StrokeRect(screen, b.X, b.Y, b.W, b.H, 1, colButtonEdge, false)
		label := truncate(b.Label, int((b.W-8)/6))
		ebitenutil.DebugPrintAt(screen, label, int(b.X)+4, int(b.Y)+4)
	}
}

func distInRect(p Point, b Button) bool {
	return p.X >= b.X && p.X <= b.X+b.W && p.Y >= b.Y && p.Y <= b.Y+b.H
}

func (a *App) drawScopes(screen *ebiten.Image) {
	a.tap.SnapshotInto(&a.snapshot)
	for i := 0; i < 512; i++ {
		a.waveBuf[i] = float32(a.snapshot.Mono[i])
	}
	for i := 0; i < 64; i++ {
		a.bandsBuf[i] = float32(a.snapshot.Bands[i])
	}
	for i := 0; i < 256; i++ {
		a.leftBuf[i] = float32(0.5 * (a.snapshot.Left[2*i] + a.snapshot.Left[2*i+1]))
		a.rightBuf[i] = float32(0.5 * (a.snapshot.Right[2*i] + a.snapshot.Right[2*i+1]))
	}

	lissW := ScopeH
	rem := WindowW - lissW
	waveW := rem / 2
	specW := rem - waveW

	a.drawShaderPanel(screen, 0, waveW, a.waveShader, map[string]any{
		"Samples": a.waveBuf[:],
		"Time":    a.time,
	}, "WAVEFORM")
	a.drawShaderPanel(screen, waveW, specW, a.specShader, map[string]any{
		"Bands": a.bandsBuf[:],
	}, "SPECTRUM")
	a.drawShaderPanel(screen, waveW+specW, lissW, a.lissShader, map[string]any{
		"Left":  a.leftBuf[:],
		"Right": a.rightBuf[:],
	}, "LISSAJOUS")

	// Peak/RMS readout over the waveform corner.
	readout := fmt.Sprintf("L %.2f  R %.2f", a.snapshot.PeakL, a.snapshot.PeakR)
	ebitenutil.DebugPrintAt(screen, readout, 8, ScopeH-18)
}

func (a *App) drawShaderPanel(screen *ebiten.Image, x, w int, shader *ebiten.Shader, uniforms map[string]any, label string) {
	if shader == nil {
		vector.DrawFilledRect(screen, float32(x), 0, float32(w), ScopeH, color.NRGBA{R: 30, G: 34, B: 40, A: 255}, false)
		ebitenutil.DebugPrintAt(screen, "shader unavailable", x+8, ScopeH/2)
	} else {
		opts := &ebiten.DrawRectShaderOptions{}
		opts.Uniforms = uniforms
		opts.GeoM.Translate(float64(x), 0)
		screen.DrawRectShader(w, ScopeH, shader, opts)
	}
	ebitenutil.DebugPrintAt(screen, label, x+8, 6)
	vector.StrokeLine(screen, float32(x), 0, float32(x), ScopeH, 1, colNodeBorder, false)
}

func (a *App) drawToolbar(screen *ebiten.Image) {
	vector.DrawFilledRect(screen, 0, ScopeH, WindowW, ToolbarH, colToolbar, false)
	vector.StrokeLine(screen, 0, RackY, WindowW, RackY, 1.5, colNodeBorder, false)
	cx, cy := ebiten.CursorPosition()
	hover := Point{X: float32(cx), Y: float32(cy)}
	var right float32
	for _, b := range a.buttons {
		bg := colButton
		if b.Active {
			bg = colButtonOn
		} else if distInRect(hover, b) {
			bg = color.NRGBA{R: 58, G: 68, B: 84, A: 255}
		}
		vector.DrawFilledRect(screen, b.X, b.Y, b.W, b.H, bg, false)
		vector.StrokeRect(screen, b.X, b.Y, b.W, b.H, 1, colButtonEdge, false)
		tx := int(b.X + (b.W-textW(b.Label))/2)
		ty := int(b.Y + 10)
		ebitenutil.DebugPrintAt(screen, b.Label, tx, ty)
		if b.X+b.W > right {
			right = b.X + b.W
		}
	}
	hint := "Space play  S save  L load  M mermaid  F fit  Del remove  RMB jack unplug"
	hx := int(right) + 16
	if hx+int(textW(hint)) < WindowW-8 {
		ebitenutil.DebugPrintAt(screen, hint, hx, int(ScopeH+15))
	}
}

func (a *App) drawStatus(screen *ebiten.Image) {
	if a.statusMsg == "" || a.statusTimer <= 0 {
		return
	}
	alpha := uint8(255)
	if a.statusTimer < 0.5 {
		alpha = uint8(255 * a.statusTimer / 0.5)
	}
	msg := truncate(a.statusMsg, 110)
	w := textW(msg) + 20
	x := float32(12)
	y := float32(WindowH - 34)
	vector.DrawFilledRect(screen, x, y, w, 26, color.NRGBA{R: 20, G: 24, B: 30, A: alpha * 235 / 255}, false)
	vector.StrokeRect(screen, x, y, w, 26, 1, color.NRGBA{R: 84, G: 94, B: 112, A: alpha}, false)
	ebitenutil.DebugPrintAt(screen, msg, int(x)+10, int(y)+6)
}
