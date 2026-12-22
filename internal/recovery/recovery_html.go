package recovery

// The recovery page has the look of the stock landing page (grey canvas, white
// card, navy band), where a link leads to it, but carries our own name.
// Self-contained; no external assets.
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
      <h1>{{BRAND}}</h1>
      <p class="row">Running now:
        {{if .RunningCustom}}<span class="val-cust">{{BRAND}}</span>{{else}}<span class="val-stock">Stock firmware (LK IHC)</span>{{end}}
      </p>
      <p class="row">Start at boot: {{if .Autostart}}<b>On</b>{{else}}<b>Off</b>{{end}}
        {{if .StockOnce}} &middot; one stock boot pending{{end}}</p>

      <a id="fwlink" class="btn btn-primary" href="#" aria-disabled="true"
         style="opacity:.55;pointer-events:none">Web interface (starting…)</a>

      {{if not .RunningCustom}}
      <form method="post" action="/switch" onsubmit="return confirm('Switch to custom firmware and reboot now?')">
        <input type="hidden" name="to" value="custom">
        <button class="btn btn-primary" type="submit">Switch to custom firmware &amp; reboot</button>
      </form>
      {{else}}
      <form method="post" action="/switch" onsubmit="return confirm('Disable custom firmware and reboot to stock now?')">
        <input type="hidden" name="to" value="stock">
        <button class="btn btn-primary" type="submit">Return to stock firmware &amp; reboot</button>
      </form>
      {{end}}

      {{if .RunningCustom}}
      <form method="post" action="/switch" onsubmit="return confirm('Boot stock once? The next reboot returns to custom firmware.')">
        <input type="hidden" name="to" value="stock-once">
        <button class="btn btn-sec" type="submit">Boot stock once</button>
      </form>
      {{else}}
      <form method="post" action="/switch" onsubmit="return confirm('Keep running custom firmware at boot? (ensures autostart is on)')">
        <input type="hidden" name="to" value="custom">
        <button class="btn btn-sec" type="submit">Keep custom firmware on at boot</button>
      </form>
      {{end}}

      <p class="note">Auto-returns to stock if custom firmware fails to start 3 times in a row.</p>
    </div>
  </div>
  <div class="foot">Recovery page &middot; {{BRAND}} &middot; served in both firmware modes</div>
</div>
<script>
// Enable the "Open web interface" button only once the firmware answers. The
// firmware (port 80) comes up later than this recovery helper, so the button
// starts disabled and we poll /fwstatus (same origin) until it reports up.
(function(){
  var link=document.getElementById('fwlink');
  if(!link)return;
  var url=location.protocol+'//'+location.hostname+'/';
  function set(up){
    if(up){link.textContent='Open web interface \u2192';link.href=url;link.style.opacity='1';link.style.pointerEvents='auto';link.removeAttribute('aria-disabled');}
    else{link.textContent='Web interface (starting…)';link.href='#';link.style.opacity='.55';link.style.pointerEvents='none';link.setAttribute('aria-disabled','true');}
  }
  function poll(){fetch('/fwstatus',{cache:'no-store'}).then(function(r){return r.json();}).then(function(j){set(!!j.up);}).catch(function(){set(false);});}
  poll();setInterval(poll,3000);
})();
</script>
</body></html>`

// rebootHTML returns to the recovery index ("/"), NOT the current /switch URL
// (which is POST-only and would answer "POST required" on a GET reload). A JS
// poller waits for the controller to come back, then redirects as soon as it
// answers again; the meta-refresh to "/" is the no-JS fallback.
const rebootHTML = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<meta http-equiv="refresh" content="75;url=/">
<title>Rebooting…</title>
<style>body{background:#6e6e6e;margin:0;font-family:Arial,Helvetica,sans-serif}
.card{max-width:600px;margin:60px auto;background:#fff;border-radius:3px;padding:28px 26px;text-align:center}
.brand{color:#0e2e74;font-size:22px;font-weight:bold}</style></head>
<body><div class="card">
<p class="brand">Rebooting…</p>
<p style="color:#42506b;font-size:14px">{{.msg}}</p>
<p style="color:#8a92a0;font-size:12px">Returning to the firmware page automatically when the controller is back (about a minute).</p>
</div>
<script>
// Wait out the reboot, then poll the recovery index until it answers again.
setTimeout(function(){
  setInterval(function(){
    fetch('/', {cache:'no-store'}).then(function(r){ if(r.ok){ location.href='/'; } }).catch(function(){});
  }, 4000);
}, 20000);
</script>
</body></html>`
