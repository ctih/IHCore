package engine

// Starting up, as the stock software does it: the saved values are put back, the
// hardware's states are taken over (Initialise), outputs without a memory of their
// own get the start value from the project, the values are spread over the links
// without running anything, and only then do the power-up programs run.

// Initialise sets a value found in the hardware: observers are told, but no event
// fires and nothing follows from it. LinkValues or PowerUp spreads it.
func (e *Engine) Initialise(id int, v Value) {
	if r := e.resources[id]; r != nil && r.accepts(r, v) {
		r.initialise(e, v)
	}
}

func (r *Resource) initialise(e *Engine, v Value) {
	r.set(e, v)
	r.prev = v
	if r.indicator != nil {
		r.indicator.initialise(e, r.lit())
	}
}

// PowerUp makes the engine ready for real events. Call it once, after Restore and
// after the hardware's states were handed over with Initialise.
func (e *Engine) PowerUp() {
	for _, r := range e.sorted() {
		if r.pushStart && !e.KeepOutputs {
			r.value, r.prev = r.init, r.init
			for _, l := range r.listeners { // even if it is not new to us
				l.fn(r)
			}
		}
	}
	e.LinkValues()
	for _, a := range e.powerUp {
		a.Execute(e)
	}
	e.drain()
}

// LinkValues gives the function blocks the state of the hardware points they are
// linked to, and passes values on over the other links. Hardware points keep what
// they have and no programs run.
func (e *Engine) LinkValues() {
	all := e.sorted()
	for _, r := range all {
		if !r.physical {
			continue
		}
		for _, l := range [][]*Resource{r.targets, r.sources} {
			for _, o := range l {
				if !o.physical && o.accepts(r, r.value) {
					o.initialise(e, r.value)
				}
			}
		}
	}
	for _, r := range all {
		for _, t := range r.targets {
			if !t.physical && t.accepts(r, r.value) {
				t.initialise(e, r.value)
			}
		}
	}
}

// Saved returns the values to be kept over a restart: those the project marks for
// backup, the last known state of wireless outputs, and what scenes store.
func (e *Engine) Saved() map[int]Value {
	m := map[int]Value{}
	for id, r := range e.resources {
		if r.backup {
			m[id] = r.value
		}
	}
	for _, items := range e.scenes {
		for _, it := range items {
			m[it.id] = it.value
		}
	}
	return m
}

// Restore puts back what Saved returned, before PowerUp.
func (e *Engine) Restore(m map[int]Value) {
	for id, r := range e.resources {
		if v, ok := m[id]; ok && r.backup && r.accepts(r, v) {
			r.value, r.prev = v, v
			if r.indicator != nil {
				r.indicator.value, r.indicator.prev = r.lit(), r.lit()
			}
		}
	}
	for _, items := range e.scenes {
		for _, it := range items {
			if v, ok := m[it.id]; ok {
				it.value = v
			}
		}
	}
}

// TakeDirty reports whether a value to be kept changed since the last call.
func (e *Engine) TakeDirty() bool {
	d := e.dirty
	e.dirty = false
	return d
}

// MarkDirty makes the next TakeDirty report a change.
func (e *Engine) MarkDirty() { e.dirty = true }
