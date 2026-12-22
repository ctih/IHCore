package stockjava

import (
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"ihc-fw/internal/brand"
)

// Page is the recovery page of the 6.18 system: it changes between ihcd and
// stock Java without a restart. It runs as its own process beside both, so it
// also answers when ihcd itself is broken. (The stock kernel's flag-and-reboot
// page is internal/recovery. This one is plain string replacement because the
// template packages would make ihcd 2 MB larger.)
type Page struct {
	Storage  string
	Addr     string                         // listen address, e.g. ":8099"
	WebURL   string                         // probed to see whether the selected one is up
	SwitchFn func(to, storage string) error // normally Switch
}

// Serve binds Addr and blocks. It never returns nil.
func (p *Page) Serve() error {
	srv := &http.Server{Addr: p.Addr, Handler: p.Handler(), ReadHeaderTimeout: 10 * time.Second}
	return srv.ListenAndServe()
}

// Handler returns the routes.
func (p *Page) Handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", p.index)
	mux.HandleFunc("/switch", p.change)
	mux.HandleFunc("/status", p.status)
	return mux
}

// webUp: any HTTP answer counts, ihcd and Java serve different pages.
func (p *Page) webUp() bool {
	resp, err := (&http.Client{Timeout: 2 * time.Second}).Get(p.WebURL)
	if err != nil {
		return false
	}
	resp.Body.Close()
	return true
}

func (p *Page) status(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(struct {
		Status
		Up bool `json:"up"`
	}{Read(p.Storage), p.webUp()})
}

func (p *Page) change(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST required", http.StatusMethodNotAllowed)
		return
	}
	if err := p.SwitchFn(r.FormValue("to"), p.Storage); err != nil {
		http.Error(w, err.Error(), http.StatusConflict)
		return
	}
	http.Redirect(w, r, "/?switching=1", http.StatusSeeOther)
}

func (p *Page) index(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" {
		http.NotFound(w, r)
		return
	}
	st := Read(p.Storage)
	selected, action, isSel := selIhcd, actNone, "false"
	switch {
	case st.Selected:
		selected, action, isSel = selJava, actIhcd, "true"
	case st.Installed:
		action = actJava
	}
	state, wait := "Checking…", "0"
	if r.URL.Query().Get("switching") != "" {
		state, wait = "Switching…", "6"
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = strings.NewReplacer("{{SELECTED}}", selected, "{{ACTION}}", action, "{{ISSEL}}", isSel,
		"{{STATE}}", state, "{{WAIT}}", wait).WriteString(w, brand.Fill(pageHTML))
}

const (
	selIhcd = `<span class="val-cust">` + brand.Name + `</span>`
	selJava = `<span class="val-stock">Stock LK Java</span>`
	actIhcd = `      <form method="post" action="/switch">
        <input type="hidden" name="to" value="ihcd">
        <button class="btn btn-sec" type="submit">Back to ` + brand.Name + `</button>
      </form>`
	actJava = `      <form method="post" action="/switch" onsubmit="return confirm('Start stock Java now? The house is not controlled for about a minute.')">
        <input type="hidden" name="to" value="java">
        <button class="btn btn-sec" type="submit">Start stock Java</button>
      </form>`
	actNone = `      <p class="note">Stock Java is not installed on this controller.</p>`
)

const pageHTML = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>{{BRAND}} — Firmware</title>
<style>
body{background:#6e6e6e;margin:0;font-family:Arial,Helvetica,sans-serif}
.card{max-width:600px;margin:32px auto;background:#fff;border-radius:3px;overflow:hidden}
.head{padding:20px 26px 14px}
.brand{color:#0e2e74;font-size:24px;font-weight:bold}
.band{background:#0e2e74;padding:18px 26px 22px}
.panel{background:#eef2fb;border:1px solid #cdd8f0;border-radius:6px;padding:16px 18px}
.row{color:#42506b;font-size:14px;margin:2px 0}
.val-cust{color:#1a6b2e;font-weight:bold}
.val-stock{color:#8a5a0b;font-weight:bold}
.btn{display:block;width:100%;box-sizing:border-box;border:0;border-radius:4px;font-size:15px;font-weight:bold;padding:11px 16px;margin-top:10px;cursor:pointer;text-align:center}
.btn-primary{background:#0e2e74;color:#fff}
.btn-sec{background:#fff;color:#0e2e74;border:1px solid #0e2e74}
.note{color:#5b6472;font-size:12px;margin-top:14px}
.foot{padding:12px 26px;color:#8a92a0;font-size:12px}
h1{font-size:16px;color:#0e2e74;margin:0 0 10px}
</style></head>
<body>
<div class="card">
  <div class="head"><span style="display:inline-block;vertical-align:-7px">{{LOGO}}</span> <span class="brand">{{BRAND}}</span> &nbsp;<span style="color:#5b6472;font-size:13px">Firmware</span></div>
  <div class="band">
    <div class="panel">
      <h1>Which firmware controls the house?</h1>
      <p class="row">Selected:
        {{SELECTED}}</p>
      <p class="row" id="state">{{STATE}}</p>
      <a id="fwlink" class="btn btn-primary" href="#" style="opacity:.55;pointer-events:none">Web interface (starting…)</a>
{{ACTION}}
      <p class="note">Both use the same project. It is copied before every change. The choice stays after a restart. If stock Java fails three times in a row, {{BRAND}} takes over again.</p>
    </div>
  </div>
  <div class="foot">Recovery page &middot; runs beside both</div>
</div>
<script>
(function(){
  var link=document.getElementById('fwlink'),st=document.getElementById('state');
  var url=location.protocol+'//'+location.hostname+'/',shown={{ISSEL}},wait={{WAIT}};
  function poll(){
    fetch('/status',{cache:'no-store'}).then(function(r){return r.json();}).then(function(j){
      if(j.selected!==shown){location.href='/?switching=1';return;}
      if(wait>0){wait--;return;} // the old one may still answer for a moment
      st.textContent=j.up?'Running.':'Starting…';
      link.textContent=j.up?'Open web interface \u2192':'Web interface (starting…)';
      link.href=j.up?url:'#';link.style.opacity=j.up?'1':'.55';link.style.pointerEvents=j.up?'auto':'none';
    }).catch(function(){st.textContent='No contact with the controller…';});
  }
  poll();setInterval(poll,2000);
})();
</script>
</body></html>`
