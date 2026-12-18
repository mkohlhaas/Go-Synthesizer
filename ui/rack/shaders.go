package rack

import (
	_ "embed"

	"github.com/hajimehoshi/ebiten/v2"
)

//go:embed waveform.kage
var waveformShaderSrc []byte

//go:embed spectrum.kage
var spectrumShaderSrc []byte

//go:embed lissajous.kage
var lissajousShaderSrc []byte

// ShaderSources returns the embedded Kage source for the three scopes.
func ShaderSources() (waveform, spectrum, lissajous []byte) {
	return waveformShaderSrc, spectrumShaderSrc, lissajousShaderSrc
}

// compileShaders compiles all three visualizer shaders.
func compileShaders() (wave, spec, liss *ebiten.Shader, err error) {
	if wave, err = ebiten.NewShader(waveformShaderSrc); err != nil {
		return nil, nil, nil, err
	}
	if spec, err = ebiten.NewShader(spectrumShaderSrc); err != nil {
		return nil, nil, nil, err
	}
	if liss, err = ebiten.NewShader(lissajousShaderSrc); err != nil {
		return nil, nil, nil, err
	}
	return wave, spec, liss, nil
}
