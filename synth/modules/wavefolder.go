package modules

import (
	"math"

	"github.com/schmidh/go-synthesizer/synth"
)

// Wavefolder is a 2x oversampled West Coast wavefolder and asymmetric
// overdrive. It exposes a sine folder ("fold") and a tanh saturation
// ("drive"); both outputs are always computed.
type Wavefolder struct {
	id        string
	drive     *synth.Knob
	symmetry  *synth.Knob
	lastIn    float64
	lastDrive float64
	lastSym   float64

	inPort  synth.InputPort
	driveCV synth.InputPort
	symCV   synth.InputPort

	foldOut  []float64
	driveOut []float64
}

// NewWavefolder creates a wavefolder with a base drive and symmetry bias.
func NewWavefolder(id string, drive, symmetry float64) *Wavefolder {
	w := &Wavefolder{
		id:        id,
		drive:     synth.NewKnob(drive, 0.1, 12.0),
		symmetry:  synth.NewKnob(symmetry, -1.0, 1.0),
		foldOut:   make([]float64, BlockSize),
		driveOut:  make([]float64, BlockSize),
		lastDrive: drive,
		lastSym:   symmetry,
	}
	return w
}

func (w *Wavefolder) ID() string { return w.id }

func (w *Wavefolder) GetOutput(port string) []float64 {
	switch port {
	case "drive", "overdrive":
		return w.driveOut
	case "fold", "out":
		return w.foldOut
	}
	return nil
}

func (w *Wavefolder) InputPorts() []string  { return []string{"in", "drive", "sym"} }
func (w *Wavefolder) OutputPorts() []string { return []string{"fold", "drive"} }

func (w *Wavefolder) AddInput(port string, buf []float64) {
	switch port {
	case "in", "audio":
		w.inPort.AddCable(buf)
	case "drive", "fold", "cv":
		w.driveCV.AddCable(buf)
	case "sym", "symmetry":
		w.symCV.AddCable(buf)
	}
}

func (w *Wavefolder) ClearInputs() {
	w.inPort.Clear()
	w.driveCV.Clear()
	w.symCV.Clear()
}

func (w *Wavefolder) ModuleType() string   { return "Wavefolder" }
func (w *Wavefolder) MermaidShape() string { return "[/%s\\]" }

func (w *Wavefolder) GetParams() map[string]any {
	return map[string]any{"drive": w.drive.Get(), "symmetry": w.symmetry.Get()}
}

func (w *Wavefolder) SetParams(p map[string]any) {
	w.drive.Set(paramFloat(p, "drive", w.drive.Get()))
	w.symmetry.Set(paramFloat(p, "symmetry", w.symmetry.Get()))
}

func (w *Wavefolder) ParamRange(key string) (float64, float64, bool) {
	if lo, hi, ok := rangeOf(w.drive, key, "drive"); ok {
		return lo, hi, true
	}
	return rangeOf(w.symmetry, key, "symmetry")
}

func (w *Wavefolder) SetDrive(d float64)    { w.drive.Set(d) }
func (w *Wavefolder) SetSymmetry(s float64) { w.symmetry.Set(s) }

func (w *Wavefolder) InputSignal(port string) (synth.SignalType, bool) {
	switch port {
	case "in":
		return synth.SignalAudio, true
	case "drive", "sym":
		return synth.SignalCV, true
	}
	return synth.SignalAudio, false
}

func (w *Wavefolder) OutputSignal(port string) (synth.SignalType, bool) {
	return synth.SignalAudio, true
}

func (w *Wavefolder) Process(numSamples int) {
	baseDrive := w.drive.Get()
	baseSym := w.symmetry.Get()
	halfPi := math.Pi * 0.5

	for i := 0; i < numSamples; i++ {
		in := w.inPort.Sum(i, 0.0)
		curDrive := baseDrive + w.driveCV.Sum(i, 0.0)*3.0
		if curDrive < 0.1 {
			curDrive = 0.1
		}
		curSym := clamp(baseSym+w.symCV.Sum(i, 0.0)*0.5, -1.0, 1.0)

		// Two oversampled substeps with linear interpolation of input and CV.
		var foldSum, driveSum float64
		for s := 1; s <= 2; s++ {
			t := float64(s) * 0.5
			x := w.lastIn + (in-w.lastIn)*t
			d := w.lastDrive + (curDrive-w.lastDrive)*t
			sym := w.lastSym + (curSym-w.lastSym)*t
			biased := x*d + sym
			foldSum += math.Sin(biased*halfPi) - math.Sin(sym*halfPi)
			driveSum += math.Tanh(biased) - math.Tanh(sym)
		}
		w.lastIn = in
		w.lastDrive = curDrive
		w.lastSym = curSym
		w.foldOut[i] = foldSum * 0.5
		w.driveOut[i] = driveSum * 0.5
	}
}
