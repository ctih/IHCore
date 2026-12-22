package driver

import "sync"

// Mock is an in-memory OutputDriver + InputSource: it records outputs the engine
// drives and lets a caller inject input events. Useful for tests and for a
// "virtual hardware" dev mode (run the full logic with no controller attached).
type Mock struct {
	mu      sync.Mutex
	outputs map[Key]bool
	levels  map[Key]int
	ch      chan InputEvent
}

// NewMock creates a mock driver with a buffered input channel.
func NewMock() *Mock {
	return &Mock{
		outputs: map[Key]bool{},
		levels:  map[Key]int{},
		ch:      make(chan InputEvent, 64),
	}
}

func (m *Mock) SetOutput(p Point, on bool) error {
	m.mu.Lock()
	m.outputs[p.Key()] = on
	m.mu.Unlock()
	return nil
}

func (m *Mock) SetLevel(p Point, level int) error {
	m.mu.Lock()
	m.levels[p.Key()] = level
	m.mu.Unlock()
	return nil
}

// Output reports the last on/off value the engine drove to a point.
func (m *Mock) Output(p Point) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.outputs[p.Key()]
}

// Level reports the last level the engine drove to a dimming point.
func (m *Mock) Level(p Point) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.levels[p.Key()]
}

// Inputs returns the input-event channel.
func (m *Mock) Inputs() <-chan InputEvent { return m.ch }

// Press injects an on/off input event (a button or sensor edge).
func (m *Mock) Press(p Point, on bool) { m.ch <- InputEvent{Point: p, On: on} }

// Dim injects a dimming input event at the given level.
func (m *Mock) Dim(p Point, level int) { m.ch <- InputEvent{Point: p, On: level > 0, Level: level} }

// Close closes the input channel.
func (m *Mock) Close() error {
	close(m.ch)
	return nil
}
