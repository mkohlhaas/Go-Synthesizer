// Package midi maps USB/virtual MIDI controllers and Strudel.cc WebMIDI output
// onto the Go synthesizer: CC knobs, discrete CC scene repatching, MIDI notes
// into a PolyAllocator and real-time clock (0xF8/0xFA/0xFC) into a
// MIDIClockModule.
package midi

import (
	"fmt"
	"math"
	"sync"

	gomidi "gitlab.com/gomidi/midi/v2"
	_ "gitlab.com/gomidi/midi/v2/drivers/rtmididrv" // registers the rtmidi driver
)

// CCBinding maps a 0..127 MIDI CC value onto a target range and callback.
type CCBinding struct {
	Name   string
	Min    float64
	Max    float64
	Exp    bool // exponential curve, natural for frequency (Min must be > 0)
	Target func(val float64)
}

// SceneBinding triggers discrete repatching logic when a CC's value changes.
type SceneBinding struct {
	Name      string
	LastValue int // previous value (-1 initially) so repeated CC ticks are ignored
	OnChange  func(val uint8)
}

// NoteHandler receives note-on/off as 1V/Oct values. *modules.PolyAllocator
// implements this interface.
type NoteHandler interface {
	NoteOn(voct float64)
	NoteOff(voct float64)
}

// ClockHandler receives MIDI real-time clock events.
// *modules.MIDIClockModule implements this interface.
type ClockHandler interface {
	OnMIDITick()
	OnMIDIStart()
	OnMIDIStop()
}

// Controller routes incoming MIDI messages to bindings, scenes, notes and clock.
type Controller struct {
	mu       sync.RWMutex
	alloc    NoteHandler
	clock    ClockHandler
	bindings map[uint8]CCBinding
	scenes   map[uint8]*SceneBinding
	stopFn   func()
}

// NewController creates a controller optionally sending notes to alloc.
func NewController(alloc NoteHandler) *Controller {
	return &Controller{
		alloc:    alloc,
		bindings: make(map[uint8]CCBinding),
		scenes:   make(map[uint8]*SceneBinding),
	}
}

// SetNoteHandler replaces the note target.
func (c *Controller) SetNoteHandler(alloc NoteHandler) {
	c.mu.Lock()
	c.alloc = alloc
	c.mu.Unlock()
}

// SetClockModule attaches a MIDIClockModule to receive 0xF8/0xFA/0xFC.
func (c *Controller) SetClockModule(clk ClockHandler) {
	c.mu.Lock()
	c.clock = clk
	c.mu.Unlock()
}

// BindCC maps a hardware knob's CC number (0..127) onto a synth parameter.
func (c *Controller) BindCC(cc uint8, name string, minVal, maxVal float64, exponential bool, setter func(float64)) {
	c.mu.Lock()
	c.bindings[cc] = CCBinding{
		Name:   name,
		Min:    minVal,
		Max:    maxVal,
		Exp:    exponential,
		Target: setter,
	}
	c.mu.Unlock()
}

// BindScene maps a MIDI CC number to discrete repatching logic, deduplicating
// consecutive identical values.
func (c *Controller) BindScene(cc uint8, name string, handler func(val uint8)) {
	c.mu.Lock()
	c.scenes[cc] = &SceneBinding{
		Name:      name,
		LastValue: -1,
		OnChange:  handler,
	}
	c.mu.Unlock()
}

// HandleCC processes one control-change message.
func (c *Controller) HandleCC(cc, val uint8) {
	if val > 127 {
		val = 127
	}
	c.mu.Lock()
	if scene, ok := c.scenes[cc]; ok {
		if int(val) != scene.LastValue {
			scene.LastValue = int(val)
			handler := scene.OnChange
			c.mu.Unlock()
			if handler != nil {
				handler(val)
			}
			return
		}
		c.mu.Unlock()
		return
	}
	b, ok := c.bindings[cc]
	c.mu.Unlock()
	if !ok || b.Target == nil {
		return
	}
	norm := float64(val) / 127.0
	var scaled float64
	if b.Exp && b.Min > 0 {
		scaled = b.Min * math.Pow(b.Max/b.Min, norm)
	} else {
		scaled = b.Min + norm*(b.Max-b.Min)
	}
	b.Target(scaled)
}

// HandleNoteOn triggers a note (MIDI key 69 = A4 = 0 V/Oct).
func (c *Controller) HandleNoteOn(key, velocity uint8) {
	if velocity == 0 {
		c.HandleNoteOff(key)
		return
	}
	c.mu.RLock()
	alloc := c.alloc
	c.mu.RUnlock()
	if alloc != nil {
		alloc.NoteOn(float64(int(key)-69) / 12.0)
	}
}

// HandleNoteOff releases a note.
func (c *Controller) HandleNoteOff(key uint8) {
	c.mu.RLock()
	alloc := c.alloc
	c.mu.RUnlock()
	if alloc != nil {
		alloc.NoteOff(float64(int(key)-69) / 12.0)
	}
}

// HandleClock forwards a MIDI timing clock tick (0xF8).
func (c *Controller) HandleClock() {
	c.mu.RLock()
	clk := c.clock
	c.mu.RUnlock()
	if clk != nil {
		clk.OnMIDITick()
	}
}

// HandleStart forwards MIDI Start (0xFA).
func (c *Controller) HandleStart() {
	c.mu.RLock()
	clk := c.clock
	c.mu.RUnlock()
	if clk != nil {
		clk.OnMIDIStart()
	}
}

// HandleStop forwards MIDI Stop (0xFC).
func (c *Controller) HandleStop() {
	c.mu.RLock()
	clk := c.clock
	c.mu.RUnlock()
	if clk != nil {
		clk.OnMIDIStop()
	}
}

// HandleMessage dispatches a parsed gomidi message.
func (c *Controller) HandleMessage(msg gomidi.Message) {
	var ch, key, vel, cc, val uint8
	switch {
	case msg.Is(gomidi.TimingClockMsg):
		c.HandleClock()
	case msg.Is(gomidi.StartMsg):
		c.HandleStart()
	case msg.Is(gomidi.StopMsg):
		c.HandleStop()
	case msg.GetNoteStart(&ch, &key, &vel):
		c.HandleNoteOn(key, vel)
	case msg.GetNoteEnd(&ch, &key):
		c.HandleNoteOff(key)
	case msg.GetControlChange(&ch, &cc, &val):
		c.HandleCC(cc, val)
	}
}

// HandleRawByte parses a stream of raw MIDI bytes (used by the HTTP/Strudel
// bridge). Only channel voice messages and the real-time clock bytes are
// handled; other system messages are ignored.
func (c *Controller) HandleRawBytes(data []byte) {
	for i := 0; i < len(data); i++ {
		status := data[i]
		if status < 0x80 {
			continue // stray data byte
		}
		switch status {
		case 0xF8:
			c.HandleClock()
		case 0xFA:
			c.HandleStart()
		case 0xFC:
			c.HandleStop()
		}
		if status >= 0xF0 {
			continue
		}
		kind := status & 0xF0
		need := 2
		if kind == 0xC0 || kind == 0xD0 {
			need = 1
		}
		if i+need >= len(data) {
			return
		}
		var d1, d2 byte
		d1 = data[i+1]
		if need == 2 {
			d2 = data[i+2]
		}
		i += need
		switch kind {
		case 0x80:
			c.HandleNoteOff(d1 & 0x7F)
		case 0x90:
			c.HandleNoteOn(d1&0x7F, d2&0x7F)
		case 0xB0:
			c.HandleCC(d1&0x7F, d2&0x7F)
		}
	}
}

// ListPorts returns the names of available MIDI input ports.
func ListPorts() []string {
	ports := gomidi.GetInPorts()
	out := make([]string, 0, len(ports))
	for _, p := range ports {
		out = append(out, p.String())
	}
	return out
}

// Start opens the first MIDI input port (or one matching portFilter) and
// listens live until Close is called.
func (c *Controller) Start(portFilter string) error {
	ports := gomidi.GetInPorts()
	if len(ports) == 0 {
		return fmt.Errorf("no MIDI input devices found")
	}
	selected := ports[0]
	if portFilter != "" {
		found, err := gomidi.FindInPort(portFilter)
		if err != nil {
			return fmt.Errorf("MIDI port %q not found (available: %v): %w", portFilter, ports, err)
		}
		selected = found
	}
	stop, err := gomidi.ListenTo(selected, func(msg gomidi.Message, _ int32) {
		c.HandleMessage(msg)
	}, gomidi.UseActiveSense(), gomidi.UseTimeCode())
	if err != nil {
		return err
	}
	c.mu.Lock()
	c.stopFn = stop
	c.mu.Unlock()
	return nil
}

// Close stops the MIDI listener and releases the driver.
func (c *Controller) Close() {
	c.mu.Lock()
	stop := c.stopFn
	c.stopFn = nil
	c.mu.Unlock()
	if stop != nil {
		stop()
	}
	gomidi.CloseDriver()
}
