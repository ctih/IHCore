package app

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/config"
	"ihc-fw/internal/driver"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/hue"
	"ihc-fw/internal/hue/huetest"
	"ihc-fw/internal/project"
)

// Two inputs, one of them with a sensor of the project, and a toggle: every press on its
// input switches the output.
const hueHouse = `<utcs_project id1="_0x1" id2="_0x2"><groups><group id="_0x3" name="Bath">
 <product_dataline name="P"><inputs><dataline_input id="_0x10" name="PIR" address_dataline="_0x5"><link_from_resource id="_0x11" link="_0x21"/></dataline_input></inputs></product_dataline>
 <functionblock id="_0x30" name="Light"><inputs>
  <resource_input id="_0x31" name="Hue"/>
  <resource_input id="_0x32" name="PIR"><link_to_resource id="_0x21" link="_0x11"/></resource_input>
  <resource_input id="_0x33" name="Press"/>
  <resource_temperature id="_0x34" name="Temperature"/></inputs>
  <outputs><resource_output id="_0x35" name="Out"/></outputs>
  <settings><resource_input id="_0x36" name="Setting"/></settings>
  <programs><program_simple><events><event id="_0x42" link1="_0x33" method="_0xa"/></events><actions><action id="_0x43" link1="_0x35" method="_0x23"/></actions></program_simple></programs></functionblock>
</group></groups></utcs_project>`

type hueRig struct {
	t   *testing.T
	a   *App
	sim *huetest.Bridge
}

func newHueRig(t *testing.T) *hueRig {
	p, err := project.Parse(strings.NewReader(hueHouse))
	if err != nil {
		t.Fatal(err)
	}
	return &hueRig{t: t, a: hueApp(t, p, t.TempDir()), sim: huetest.New()}
}

func hueApp(t *testing.T, p *project.Project, dir string) *App {
	mock := driver.NewMock()
	a := Build(config.Default(), p, dir, filepath.Join(dir, "ihc.conf"), "test", mock, mock, nil, nil)
	a.hue.times = &hue.Times{Grace: 300 * time.Millisecond, Read: time.Hour, Press: 20 * time.Millisecond, Hold: time.Second,
		Turned: 50 * time.Millisecond, Dim: time.Second, Settle: 40 * time.Millisecond, Keep: 400 * time.Millisecond, Gap: 5 * time.Millisecond, Retry: []time.Duration{20 * time.Millisecond}}
	return a
}

func (r *hueRig) do(what string, v map[string]any) error {
	v["do"] = what
	b, _ := json.Marshal(v)
	return r.a.hueDo(b)
}

func (r *hueRig) must(what string, v map[string]any) {
	r.t.Helper()
	if err := r.do(what, v); err != nil {
		r.t.Fatalf("%s: %v", what, err)
	}
}

func (r *hueRig) value(id int) (v engine.Value) {
	if err := r.a.onLoop(func() { v = r.a.rt.Eng.Get(id).Value() }); err != nil {
		r.t.Fatal(err)
	}
	return v
}

func (r *hueRig) wait(what string, ok func() bool) {
	r.t.Helper()
	for end := time.Now().Add(5 * time.Second); !ok(); time.Sleep(2 * time.Millisecond) {
		if time.Now().After(end) {
			r.t.Fatalf("no %s", what)
		}
	}
}

func (r *hueRig) is(id int, v engine.Value) func() bool {
	return func() bool { return r.value(id) == v }
}

func (r *hueRig) pair() {
	r.t.Helper()
	r.sim.Do(func() { r.sim.Pressed = true })
	r.must("pair", map[string]any{"host": r.sim.Host()})
	r.wait("connection", func() bool { v := r.a.hueView().(hueView); return v.Up && len(v.Devices) > 0 })
}

func TestHue(t *testing.T) {
	r := newHueRig(t)
	defer r.sim.Close()
	r.a.rt.Start()
	defer r.a.Stop()
	if err := r.do("connect", map[string]any{"to": 0x31, "from": []string{"m1"}}); err != errNoHue {
		t.Errorf("without a bridge: %v", err)
	}
	if err := r.do("pair", map[string]any{"host": r.sim.Host()}); err != hue.ErrButton {
		t.Errorf("without the button: %v", err)
	}
	r.pair()
	got := ""
	for _, x := range r.a.huePoints().(huePoints).Inputs {
		got += fmt.Sprintf("%x %s/%s/%s %s %v; ", x.ID, x.Room, x.Block, x.Name, x.Kind, x.Linked)
	}
	if want := "31 Bath/Light/Hue  false; 32 Bath/Light/PIR  true; 33 Bath/Light/Press  false; 34 Bath/Light/Temperature temperature false; "; got != want {
		t.Errorf("targets %s", got)
	}
	for _, x := range []map[string]any{{"to": 0x35, "from": []string{"m1"}}, {"to": 0x31, "from": []string{"none"}}, {"to": 0x31, "from": []string{"t1"}}, {"to": 0x34, "from": []string{"m1"}}} {
		if r.do("connect", x) == nil {
			t.Errorf("connected %v", x)
		}
	}

	// two sensors on one input
	r.must("connect", map[string]any{"to": 0x31, "from": []string{"m1", "cm1"}})
	r.sim.Move("m1", true)
	r.wait("motion", r.is(0x31, engine.On))
	r.sim.Move("cm1", true)
	r.sim.Move("m1", false)
	time.Sleep(50 * time.Millisecond)
	if r.value(0x31) != engine.On {
		t.Error("off although one of them is on")
	}
	r.sim.Move("cm1", false)
	r.wait("end", r.is(0x31, engine.Off))

	// a button works like a push button
	r.must("connect", map[string]any{"to": 0x33, "from": []string{"b1"}})
	for i := range 3 {
		r.sim.Press("b1", "initial_press")
		r.sim.Press("b1", "short_release")
		r.wait("press", r.is(0x35, engine.Value(1-i%2)))
		r.wait("release", r.is(0x33, engine.Off))
	}
	r.must("connect", map[string]any{"to": 0x34, "from": []string{"t1"}})
	r.wait("temperature", r.is(0x34, 2050))
	if m := r.a.hueDriven(); len(m) != 3 || !m[0x31] {
		t.Errorf("driven: %v", m)
	}
	// Home Assistant can only look at those
	got = ""
	for _, x := range r.a.haBlocks().([]haVariable) {
		got += fmt.Sprintf("%x %s %v %v; ", x.ID, x.Part, x.Hue, x.Linked)
	}
	if want := "31 input true false; 32 input false true; 33 input true false; 35 output false false; "; got != want {
		t.Errorf("for Home Assistant: %s", got)
	}
	if err := r.a.haSetExpose(0x31, true); err != nil {
		t.Error(err)
	}
	for _, e := range r.a.haEntities().(haEntitiesView).Entities {
		if e.ID == 0x31 && e.Component != "binary_sensor" || e.ID == 0x35 {
			t.Errorf("Home Assistant gets %+v", e)
		}
	}

	// what is not connected any more does not stay on
	r.sim.Move("m1", true)
	r.wait("motion", r.is(0x31, engine.On))
	r.must("connect", map[string]any{"to": 0x31, "from": []string{}})
	r.wait("release", r.is(0x31, engine.Off))
	r.must("connect", map[string]any{"to": 0x31, "from": []string{"m1"}})
	r.wait("motion that goes on", r.is(0x31, engine.On))

	b, err := os.ReadFile(filepath.Join(r.a.storage, hueFile))
	if err != nil || !strings.Contains(string(b), huetest.Key) {
		t.Errorf("stored: %v", err)
	}
	if b, _ := json.Marshal(r.a.hueView()); strings.Contains(string(b), huetest.Key) {
		t.Error("the key is shown")
	}
	r.must("forget", map[string]any{})
	r.wait("release", r.is(0x31, engine.Off))
	if v := r.a.hueView().(hueView); v.Paired || len(v.Inputs) > 0 {
		t.Errorf("after forgetting: %+v", v)
	}
	if _, err := os.Stat(filepath.Join(r.a.storage, hueFile)); !os.IsNotExist(err) {
		t.Error("the key is still stored")
	}
}

// Motion that goes on while the controller restarts counts, also when the bridge answers
// before the logic runs; and nothing is on for ever when the bridge is gone.
func TestHueRestart(t *testing.T) {
	r := newHueRig(t)
	r.a.rt.Start()
	r.pair()
	r.must("connect", map[string]any{"to": 0x31, "from": []string{"m1"}})
	r.must("connect", map[string]any{"to": 0x33, "from": []string{"b1"}})
	r.sim.Move("m1", true)
	r.sim.Press("b1", "initial_press")
	r.sim.Press("b1", "short_release")
	r.wait("motion", r.is(0x31, engine.On))
	r.wait("press", r.is(0x35, engine.On))
	r.a.Stop()

	r.a = hueApp(t, r.a.proj, r.a.storage)
	defer r.a.Stop()
	r.a.rt.WaitForIO = 1500 * time.Millisecond // enough to connect in, also on a busy computer
	r.a.rt.Start()
	r.a.startHue()
	r.wait("connection", func() bool { return r.a.hueView().(hueView).Up })
	if r.value(0x31) != engine.Off {
		t.Error("before the logic runs")
	}
	r.wait("motion after the restart", r.is(0x31, engine.On))
	if r.value(0x35) != engine.Off {
		t.Error("an old press counted again")
	}
	at := time.Now()
	r.sim.Close()
	r.wait("end", r.is(0x31, engine.Off))
	if d := time.Since(at); d < 250*time.Millisecond {
		t.Errorf("motion ended after %v", d)
	}
	if v := r.a.hueView().(hueView); v.Up || v.Error != "away" || len(v.Devices) == 0 {
		t.Errorf("view: %v %q", v.Up, v.Error)
	}
}

func TestHueDamagedFile(t *testing.T) {
	r := newHueRig(t)
	defer r.sim.Close()
	path := filepath.Join(r.a.storage, hueFile)
	if err := os.WriteFile(path, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	r.a.startHue()
	if _, err := os.Stat(path + ".bad"); err != nil {
		t.Error(err)
	}
}
