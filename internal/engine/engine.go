// Package engine is the native reimplementation of the IHC logic/interpreter
// engine (see memory ihc-logic-engine): a deterministic, event-driven value-
// propagation graph. Resources hold values and are wired by "follow" links;
// changing one resource propagates along its links (with link-token cycle
// protection) and fires events whose conditions are met, which run actions
// that assign other resources, re-entering propagation. A hardware point also
// hands its value back to the function outputs that feed it, so a function knows
// the lamp was switched by something else.
//
// This file is the CORE: resources, links, propagation, the request path, and
// the Boolean per-type method codes (lights/relays/binary inputs — the common
// case). Other resource kinds plug into the same perform/eval/eventSatisfied
// dispatch: Timer (timer.go) and the calendar kinds Time/Date/Weekday
// (calendar.go, driven by the engine's wall clock and time scheduler).
package engine

import (
	"sort"
	"sync/atomic"
	"time"
)

// Value is a resource's runtime value. Boolean uses On/Off; numeric kinds use
// the integer directly (timer counts, enum id, light level 0-100, …).
type Value int64

const (
	Off Value = 0
	On  Value = 1
)

// Scene action values (SceneActionValue in the Java runtime). A SceneResource
// holds one of these; it is a command marker, not a datum tested by fb-logic.
const (
	SceneRecall   Value = 10
	SceneStore    Value = 20
	SceneIncrease Value = 50
	SceneDecrease Value = 60
	SceneStop     Value = 70
)

// Kind selects a resource's per-type method semantics.
type Kind int

const (
	Boolean Kind = iota
	Timer
	Integer
	Enum
	LightLevel
	Counter
	Flag
	Scene
	Time
	Date
	Weekday
	Holiday // BinaryResource driven by the holiday calendar; behaves like Boolean
	Decimal // temperature, humidity and other numbers with decimals, in 1/100
	Other
)

// Action runs when an event fires; it typically assigns other resources.
type Action interface {
	Execute(e *Engine)
}

// Condition evaluates to a bool for ConditionalAction / case switching.
type Condition interface {
	Eval(e *Engine) bool
}

// Event is one {method, operand, action} rule on a resource.
type Event struct {
	ID      int // of the line in the project
	Method  int
	Operand *Resource // optional operand resource (for methods 30/40)
	Action  Action
	running bool // its action is being executed (re-entrancy guard)
}

// run executes the event's action, unless that is what is going on already.
func (ev *Event) run(e *Engine) {
	if ev.running || ev.Action == nil {
		return
	}
	ev.running = true
	e.saw(ev.ID)
	ev.Action.Execute(e)
	ev.running = false
}

func (e *Engine) saw(id int) {
	if e.Watch != nil && id != 0 {
		e.Watch(id)
	}
}

// Resource is a runtime value holder, link source, and link target.
type Resource struct {
	ID    int
	Kind  Kind
	value Value
	prev  Value
	init  Value

	targets []*Resource // downstream "follow" link targets
	sources []*Resource // upstream link sources
	events  []Event

	listeners []*listener // external observers (HW drivers / HA / Open API)

	lastToken    uint64    // last propagation wave seen (cycle guard)
	activeSource *Resource // current upstream source (re-entrancy guard)

	physical  bool // a hardware point: hands its value back to its link sources
	backup    bool // its value is kept over a restart (see Saved)
	pushStart bool // an output that gets its project start value at power-up
	ownScenes bool // recalls scenes by itself (OnScene) and reports its value afterwards

	indicator *Resource // follows a light level: on when it is above 0

	eng *Engine // owning engine (for wall clock / scheduler access)

	// Timer state (Kind == Timer): a counting timer registers in the engine's
	// ticker queue and advances during Advance(). value holds the current count
	// in milliseconds.
	tCounting bool
	tDown     bool  // counting down (true) vs up (false)
	tStartVal int64 // value (ms) at the moment counting (re)started
	tStartOff int64 // engine.now (ms) when counting (re)started
	tStopped  bool  // stopped during the current execution (for reaches-zero event)

	// Calendar scheduling (Kind Time/Date/Weekday): a resource carrying an event
	// with its scheduler-trigger method registers with the engine time scheduler
	// and fires that event when the wall clock next reaches its value.
	scheduled bool
	nextFire  time.Time
}

// Value / Prev accessors.
func (r *Resource) Value() Value { return r.value }
func (r *Resource) Prev() Value  { return r.prev }

type listener struct{ fn func(*Resource) }

// OnChange registers an external observer, called when the value changes. The
// function it returns removes the observer again; like everything here, it has to
// run on the engine's goroutine.
func (r *Resource) OnChange(fn func(*Resource)) (remove func()) {
	l := &listener{fn}
	r.listeners = append(r.listeners, l)
	return func() {
		var rest []*listener // a new list: the old one may be in use right now
		for _, x := range r.listeners {
			if x != l {
				rest = append(rest, x)
			}
		}
		r.listeners = rest
	}
}

// AddEvent attaches an event rule to the resource. A calendar resource whose
// event uses its scheduler-trigger method is registered with the engine's time
// scheduler so the event fires when the wall clock reaches the resource's value.
func (r *Resource) AddEvent(ev Event) {
	r.events = append(r.events, ev)
	if r.eng != nil && !r.scheduled && isSchedulerTrigger(r.Kind, ev.Method) {
		r.scheduled = true
		r.eng.scheduler = append(r.eng.scheduler, r)
		r.nextFire = r.computeNextFire(r.eng.wall)
	}
}

// Engine owns all resources and drives propagation.
type Engine struct {
	// KeepOutputs leaves outputs without a backup mark as they are at power-up. Set
	// it when only the program was started again and the controller kept running.
	KeepOutputs bool

	// Watch, if set, is told the id of every resource that changes and of every line of a
	// program that runs: its events and its actions.
	Watch func(id int)

	resources map[int]*Resource
	nextToken uint64

	// Time subsystem (see TimeDependentResourceController): now is simulated
	// uptime in ms; counting timers tick every period ms during Advance().
	now    int64
	period int64 // tick period (DEFAULT_TIMER_TIC_PERIOD_IN_MILLIS = 100)
	half   int64 // half period (50) — countdown below this rounds to zero
	timers map[int]*Resource

	// Wall clock + time scheduler (see SystemTimeScheduler): wall is the
	// simulated/real calendar time; scheduler holds Time/Date/Weekday resources
	// that fire at configured times of day/week/year as Advance() moves wall.
	wall      time.Time
	wallPub   atomic.Pointer[time.Time] // copy of wall for other goroutines (WallClock)
	scheduler []*Resource

	// dayHooks fire when Advance crosses local midnight (daily re-evaluation,
	// e.g. the holiday flag).
	dayHooks []func(*Engine)

	scenes  map[int][]*sceneItem   // what a scene sets, by the scene resource's id
	onScene map[int][]*func(Value) // devices that remember the scene themselves, or dim
	powerUp []Action               // programs that run once at the start
	pending []func()               // follow-ups of the current wave (scene recalls)
	depth   int                    // nesting of the current wave
	dirty   bool                   // a value to be kept changed since TakeDirty
}

// maxDepth ends a wave that a project's logic keeps going round in circles.
const maxDepth = 1000

// sceneItem is one output of a scene and the value the scene gives it.
type sceneItem struct {
	id     int
	target *Resource
	value  Value
}

// New creates an empty engine.
func New() *Engine {
	return &Engine{
		resources: map[int]*Resource{},
		period:    100,
		half:      50,
		timers:    map[int]*Resource{},
		scenes:    map[int][]*sceneItem{},
		onScene:   map[int][]*func(Value){},
	}
}

// Add registers a resource (keyed by ID) and returns it.
func (e *Engine) Add(r *Resource) *Resource {
	r.prev = r.value
	r.eng = e
	e.resources[r.ID] = r
	return r
}

// Get returns a resource by id.
func (e *Engine) Get(id int) *Resource { return e.resources[id] }

// SetWallClock sets the engine's calendar time and recomputes the next fire time
// of every scheduled calendar resource. Call this before Advance so Time/Date/
// Weekday logic runs against a known clock (in the native runtime it tracks the
// RTC). Does not itself fire events.
func (e *Engine) SetWallClock(t time.Time) {
	e.setWall(t)
	for _, r := range e.scheduler {
		r.nextFire = r.computeNextFire(t)
	}
}

// setWall moves the wall clock and publishes it for WallClock. The engine is
// otherwise single-goroutine (runtime.Loop); the clock is the one value other
// goroutines read directly (web status, holiday refresh), so it is published
// through an atomic instead of being read from the loop's field.
func (e *Engine) setWall(t time.Time) {
	e.wall = t
	e.wallPub.Store(&t)
}

// WallClock returns the engine's current calendar time. Safe from any goroutine.
func (e *Engine) WallClock() time.Time {
	if p := e.wallPub.Load(); p != nil {
		return *p
	}
	return time.Time{}
}

// OnDayChange registers a callback fired by Advance whenever the wall-clock date
// rolls over (local midnight crossed). Used to re-evaluate daily state such as
// the holiday flag. The callback runs after the step that crossed midnight.
func (e *Engine) OnDayChange(fn func(*Engine)) { e.dayHooks = append(e.dayHooks, fn) }

func (e *Engine) fireDayHooks() {
	for _, fn := range e.dayHooks {
		fn(e)
	}
}

// IDsOfKind returns, sorted, the ids of every resource of the given kind.
func (e *Engine) IDsOfKind(k Kind) []int {
	var ids []int
	for id, r := range e.resources {
		if r.Kind == k {
			ids = append(ids, id)
		}
	}
	sort.Ints(ids)
	return ids
}

// sorted returns every resource in the order of their ids.
func (e *Engine) sorted() []*Resource {
	all := make([]*Resource, 0, len(e.resources))
	for _, r := range e.resources {
		all = append(all, r)
	}
	sort.Slice(all, func(i, j int) bool { return all[i].ID < all[j].ID })
	return all
}

// NewResource creates, registers and returns a resource.
func (e *Engine) NewResource(id int, kind Kind, initial Value) *Resource {
	return e.Add(&Resource{ID: id, Kind: kind, value: initial, prev: initial, init: initial})
}

// Link adds a "follow" link source -> target (source value propagates to
// target). Returns false if either id is unknown.
func (e *Engine) Link(sourceID, targetID int) bool {
	s, t := e.resources[sourceID], e.resources[targetID]
	if s == nil || t == nil {
		return false
	}
	s.targets = append(s.targets, t)
	t.sources = append(t.sources, s)
	return true
}

// Request applies an external value change (HW input edge, MQTT/Open API
// setValue) and runs everything that follows from it to completion.
func (e *Engine) Request(id int, v Value) {
	r := e.resources[id]
	if r == nil {
		return
	}
	r.assignAndExecute(e, v)
	e.drain()
}

// OnScene calls fn when something is done with a scene (SceneRecall, SceneStore,
// ...), for devices that remember it themselves or are dimmed with it. The function it
// returns ends that.
func (e *Engine) OnScene(id int, fn func(Value)) (remove func()) {
	e.onScene[id] = append(e.onScene[id], &fn)
	return func() {
		var rest []*func(Value) // a new list: the old one may be in use right now
		for _, f := range e.onScene[id] {
			if f != &fn {
				rest = append(rest, f)
			}
		}
		e.onScene[id] = rest
	}
}

// TakeBack gives an output the state of a device that follows it without being a part of the
// project, just as a hardware point hands its value back: the function that has the output
// knows the state then, but runs no programs for it.
func (e *Engine) TakeBack(id int, v Value) {
	r := e.resources[id]
	switch {
	case r == nil || r.Kind == LightLevel && (v < 0 || v > 100):
	case r.physical:
		e.Request(id, v)
	default:
		r.set(e, v)
	}
}

// SceneValue returns the value a scene gives an output, by the scene value's id.
func (e *Engine) SceneValue(scene, id int) (Value, bool) {
	for _, it := range e.scenes[scene] {
		if it.id == id {
			return it.value, true
		}
	}
	return 0, false
}

// drain runs the follow-ups of a finished wave.
func (e *Engine) drain() {
	for n := 0; len(e.pending) > 0; n++ {
		fn := e.pending[0]
		e.pending = e.pending[1:]
		if n < maxDepth {
			fn()
		}
	}
}

// assignAndExecute is the propagation core: set the value, notify listeners on
// change, fire events, hand the value back to the functions that feed a hardware
// point, then propagate to the link targets, each in a wave of its own.
func (r *Resource) assignAndExecute(e *Engine, v Value) {
	if !r.accepts(r, v) || e.depth >= maxDepth {
		return
	}
	e.depth++
	r.apply(e, v)
	r.pushBack(e, nil)
	for _, t := range r.targets {
		e.nextToken++
		t.sourceValueTouched(e, r, e.nextToken)
	}
	r.indicate(e)
	e.depth--
}

func (r *Resource) indicate(e *Engine) {
	if r.indicator != nil {
		r.indicator.assignAndExecute(e, r.lit())
	}
}

func (r *Resource) lit() Value {
	if r.value > 0 {
		return On
	}
	return Off
}

// sourceValueTouched is how a link target receives an upstream change: it adopts
// the source's value and passes it on in the same wave. Cycle protection drops a
// target already visited in this wave (same token) or re-entered from the same
// source.
func (t *Resource) sourceValueTouched(e *Engine, source *Resource, token uint64) {
	if t.lastToken == token || t.activeSource == source || e.depth >= maxDepth {
		return
	}
	t.activeSource = source
	t.lastToken = token
	if t.accepts(source, source.value) {
		e.depth++
		t.apply(e, source.value)
		t.pushBack(e, source)
		for _, n := range t.targets {
			n.sourceValueTouched(e, t, token)
		}
		t.indicate(e)
		e.depth--
	}
	t.activeSource = nil
}

// apply gives r a value, tells the listeners if it is a new one, and fires events.
func (r *Resource) apply(e *Engine, v Value) {
	r.set(e, v)
	r.handleEvents(e)
	if r.Kind == Scene {
		e.saw(r.ID)
		e.runScene(r.ID, v)
	}
}

func (r *Resource) set(e *Engine, v Value) {
	r.prev = r.value
	r.value = v
	if r.value == r.prev {
		return
	}
	e.saw(r.ID)
	if r.backup {
		e.dirty = true
	}
	if r.scheduled {
		r.nextFire = r.computeNextFire(e.wall)
	}
	for _, l := range r.listeners {
		l.fn(r)
	}
}

// pushBack hands a hardware point's value to the sources of its links, except the
// one it came from. They run no programs for it.
func (r *Resource) pushBack(e *Engine, from *Resource) {
	if !r.physical {
		return
	}
	for _, s := range r.sources {
		if s != from && s.accepts(r, r.value) {
			s.set(e, r.value)
		}
	}
}

// accepts reports whether r can take the value v of from: links only work between
// resources of the same type.
func (r *Resource) accepts(from *Resource, v Value) bool {
	return valueClass(r.Kind) == valueClass(from.Kind) && (r.Kind != LightLevel || v >= 0 && v <= 100)
}

func valueClass(k Kind) Kind {
	switch k {
	case Flag, Holiday:
		return Boolean
	case Counter, LightLevel:
		return Integer
	}
	return k
}

// handleEvents fires every event whose condition is satisfied.
func (r *Resource) handleEvents(e *Engine) {
	for i := range r.events {
		if ev := &r.events[i]; !ev.running && r.eventSatisfied(ev.Method, ev.Operand) {
			ev.run(e)
		}
	}
}

// runScene recalls or stores a scene, once the current wave is done.
func (e *Engine) runScene(id int, v Value) {
	for _, fn := range e.onScene[id] {
		(*fn)(v)
	}
	items := e.scenes[id]
	if len(items) == 0 {
		return
	}
	switch v {
	case SceneRecall:
		e.pending = append(e.pending, func() {
			for _, it := range items {
				if !it.target.ownScenes {
					it.target.assignAndExecute(e, it.value)
				}
			}
		})
	case SceneStore:
		e.pending = append(e.pending, func() {
			for _, it := range items {
				if it.value != it.target.value {
					it.value, e.dirty = it.target.value, true
				}
			}
		})
	}
}

// --- Per-type method dispatch ---

// performAction applies an action method to this resource (re-entering
// propagation on change).
func (r *Resource) performAction(e *Engine, method int, operand *Resource) {
	switch r.Kind {
	case Boolean, Flag, Holiday:
		switch method {
		case 10: // ON
			r.assignAndExecute(e, On)
		case 20: // OFF
			r.assignAndExecute(e, Off)
		case 30: // assign operand
			if operand != nil {
				r.assignAndExecute(e, operand.value)
			}
		case 35: // toggle
			if r.value == On {
				r.assignAndExecute(e, Off)
			} else {
				r.assignAndExecute(e, On)
			}
		case 40: // opposite of operand
			if operand != nil {
				v := On
				if operand.value == On {
					v = Off
				}
				r.assignAndExecute(e, v)
			}
		}
	case Integer, Counter, LightLevel:
		r.intAction(e, method, operand)
	case Decimal:
		r.decimalAction(e, method, operand)
	case Timer:
		r.timerAction(e, method, operand)
	case Enum:
		if method == 30 && operand != nil { // assign operand's enum value
			r.assignAndExecute(e, operand.value)
		}
	case Scene:
		switch method {
		case 10: // recall
			r.assignAndExecute(e, SceneRecall)
		case 20: // store
			r.assignAndExecute(e, SceneStore)
		case 50: // increase
			r.assignAndExecute(e, SceneIncrease)
		case 60: // decrease
			r.assignAndExecute(e, SceneDecrease)
		case 70: // stop
			r.assignAndExecute(e, SceneStop)
		}
	case Time, Date, Weekday:
		r.calAction(e, method, operand)
	}
}

// evaluateTest evaluates a condition method against this resource.
func (r *Resource) evaluateTest(method int, operand *Resource) bool {
	switch r.Kind {
	case Boolean, Flag, Holiday:
		switch method {
		case 10:
			return r.value == On
		case 20:
			return r.value == Off
		case 30:
			return operand != nil && r.value == operand.value
		case 40:
			return operand != nil && r.value != operand.value
		}
	case Integer, Counter, LightLevel:
		return r.intTest(method, operand)
	case Decimal:
		return r.decimalTest(method, operand)
	case Timer:
		return r.timerTest(method, operand)
	case Enum:
		switch method {
		case 30: // equals operand
			return operand != nil && r.value == operand.value
		case 40: // differs from operand
			return operand != nil && r.value != operand.value
		}
	case Time, Date, Weekday:
		return r.calTest(method, operand)
	}
	return false
}

// eventSatisfied reports whether an event method's trigger condition holds.
func (r *Resource) eventSatisfied(method int, operand *Resource) bool {
	switch r.Kind {
	case Boolean, Flag, Holiday:
		switch method {
		case 155: // any touch
			return true
		case 150: // any change
			return r.value != r.prev
		case 10: // -> ON
			return r.value != r.prev && r.value == On
		case 20: // -> OFF
			return r.value != r.prev && r.value == Off
		case 30: // -> equals operand
			return r.value != r.prev && operand != nil && r.value == operand.value
		case 40: // -> not operand
			return r.value != r.prev && operand != nil && r.value != operand.value
		}
	case Integer, Counter, LightLevel:
		return r.intEvent(method, operand)
	case Decimal:
		return method == 155 || method == 150 && r.value != r.prev
	case Timer:
		return r.timerEvent(method, operand)
	case Enum:
		switch method {
		case 155: // any touch
			return true
		case 150: // switches value (changed)
			return r.value != r.prev
		case 30: // switches to operand's value
			return r.value != r.prev && operand != nil && r.value == operand.value
		}
	case Time, Date, Weekday:
		return r.calEvent(method, operand)
	}
	return false
}

// --- Action / Condition implementations ---

// SimpleAction assigns Target via a method (and optional operand).
type SimpleAction struct {
	ID      int // of the line in the project
	Target  *Resource
	Method  int
	Operand *Resource
}

func (a SimpleAction) Execute(e *Engine) {
	e.saw(a.ID)
	a.Target.performAction(e, a.Method, a.Operand)
}

// MultiAction runs child actions in order.
type MultiAction struct{ Actions []Action }

func (a MultiAction) Execute(e *Engine) {
	for _, c := range a.Actions {
		c.Execute(e)
	}
}

// ConditionalAction is if/else.
type ConditionalAction struct {
	Cond        Condition
	True, False Action
}

func (a ConditionalAction) Execute(e *Engine) {
	if a.Cond.Eval(e) {
		if a.True != nil {
			a.True.Execute(e)
		}
	} else if a.False != nil {
		a.False.Execute(e)
	}
}

// CaseAction is a switch: the first case whose value equals the variable, else
// Default.
type CaseAction struct {
	Variable *Resource
	Cases    []CaseBranch
	Default  Action
}

// CaseBranch is one case of a CaseAction.
type CaseBranch struct {
	Value  *Resource
	Action Action
}

func (a CaseAction) Execute(e *Engine) {
	for _, c := range a.Cases {
		if c.Value.accepts(a.Variable, a.Variable.value) && c.Value.value == a.Variable.value {
			c.Action.Execute(e)
			return
		}
	}
	if a.Default != nil {
		a.Default.Execute(e)
	}
}

// SimpleCondition tests one resource.
type SimpleCondition struct {
	Resource *Resource
	Method   int
	Operand  *Resource
}

func (c SimpleCondition) Eval(e *Engine) bool {
	return c.Resource.evaluateTest(c.Method, c.Operand)
}

// LogicalCondition combines children (AND if And, else OR); without any it holds.
type LogicalCondition struct {
	And      bool
	Children []Condition
}

func (c LogicalCondition) Eval(e *Engine) bool {
	if c.And {
		for _, ch := range c.Children {
			if !ch.Eval(e) {
				return false
			}
		}
		return true
	}
	for _, ch := range c.Children {
		if ch.Eval(e) {
			return true
		}
	}
	return len(c.Children) == 0
}
