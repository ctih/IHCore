package driver

import "sync"

// Multi combines several bus drivers into one OutputDriver + InputSource for the
// runtime. Outputs are routed to the driver registered for the point's bus; input
// events from every source are fanned into a single channel. This is how the
// daemon presents the RF gateway and the wired SPI coprocessor to one engine.
type Multi struct {
	out  map[Bus]OutputDriver
	srcs []InputSource
	ch   chan InputEvent
	quit chan struct{}
	wg   sync.WaitGroup

	closeOnce sync.Once
}

// NewMulti creates an empty multiplexer.
func NewMulti() *Multi {
	return &Multi{out: map[Bus]OutputDriver{}, ch: make(chan InputEvent, 128), quit: make(chan struct{})}
}

// AddOutput registers the output driver for a bus.
func (m *Multi) AddOutput(bus Bus, d OutputDriver) { m.out[bus] = d }

// AddSource registers an input source to fan in.
func (m *Multi) AddSource(s InputSource) { m.srcs = append(m.srcs, s) }

// SetOutput routes to the driver for the point's bus (no-op if none registered).
func (m *Multi) SetOutput(p Point, on bool) error {
	if d := m.out[p.Bus]; d != nil {
		return d.SetOutput(p, on)
	}
	return nil
}

// SetLevel routes to the driver for the point's bus.
func (m *Multi) SetLevel(p Point, level int) error {
	if d := m.out[p.Bus]; d != nil {
		return d.SetLevel(p, level)
	}
	return nil
}

// Inputs returns the merged input channel.
func (m *Multi) Inputs() <-chan InputEvent { return m.ch }

// Run starts the fan-in goroutines. Call once after adding sources.
func (m *Multi) Run() {
	for _, s := range m.srcs {
		s := s
		m.wg.Add(1)
		go func() {
			defer m.wg.Done()
			for {
				select {
				case <-m.quit:
					return
				case ev, ok := <-s.Inputs():
					if !ok {
						return
					}
					select {
					case m.ch <- ev:
					case <-m.quit:
						return
					}
				}
			}
		}()
	}
}

// Close stops fan-in and closes every source. It is idempotent: on shutdown the
// runtime closes its input source (which is this Multi) AND the daemon closes the
// driver, so Close is reached twice; without the guard the second close(m.quit)
// panics ("close of closed channel") before the caller can disarm the watchdog.
func (m *Multi) Close() error {
	m.closeOnce.Do(func() {
		close(m.quit)
		for _, s := range m.srcs {
			_ = s.Close()
		}
		m.wg.Wait()
	})
	return nil
}
