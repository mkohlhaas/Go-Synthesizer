package synth

// Module is any node in the patch graph. Modules write their results into
// preallocated output buffers which other modules read through InputPort.
type Module interface {
	// ID is the unique module name, used in presets and Mermaid diagrams.
	ID() string
	// Process fills the module's output buffers for numSamples frames.
	Process(numSamples int)
	// GetOutput returns the buffer behind an output port name.
	GetOutput(port string) []float64
}

// InputModule is a module with at least one input jack.
type InputModule interface {
	Module
	// AddInput plugs a producer buffer into an input port.
	AddInput(port string, buffer []float64)
	// ClearInputs unplugs every cable, used when the graph is rewired.
	ClearInputs()
}

// PortDescriber advertises a module's jack names so UIs and validation can
// reject typos instead of silently producing silence.
type PortDescriber interface {
	InputPorts() []string
	OutputPorts() []string
}

// StatefulModule can serialise its parameters into a preset.
type StatefulModule interface {
	Module
	ModuleType() string
	GetParams() map[string]any
	SetParams(params map[string]any)
}

// ParamRanger exposes the bounds of a numeric parameter so UIs can render and
// drag knobs without hard coding ranges.
type ParamRanger interface {
	ParamRange(key string) (min, max float64, ok bool)
}

// SignalType classifies a cable for Mermaid styling.
type SignalType int

const (
	// SignalAudio is an audio rate connection (thick green edge).
	SignalAudio SignalType = iota
	// SignalCV is a control voltage connection (blue edge).
	SignalCV
	// SignalGate is a gate, trigger or clock connection (dotted orange edge).
	SignalGate
)

func (s SignalType) String() string {
	switch s {
	case SignalCV:
		return "cv"
	case SignalGate:
		return "gate"
	default:
		return "audio"
	}
}

// SignalTyper lets a module declare what a port carries. Modules that do not
// implement it fall back to a heuristic on the port names.
type SignalTyper interface {
	InputSignal(port string) (SignalType, bool)
	OutputSignal(port string) (SignalType, bool)
}

// MermaidShaper lets a module pick its node shape. The returned format string
// must contain exactly one %s, which receives the node's label; the node ID is
// prepended by the exporter. For example "((%s))" renders as id((label)).
type MermaidShaper interface {
	MermaidShape() string
}

// Connection records a virtual patch cable. It is the single source of truth
// for both audio routing and the Mermaid export.
type Connection struct {
	FromID   string `json:"FromID"`
	FromPort string `json:"FromPort"`
	ToID     string `json:"ToID"`
	ToPort   string `json:"ToPort"`
}
