package web

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"ihc-fw/internal/brand"
	"ihc-fw/internal/engine"
	"ihc-fw/internal/holiday"
)

// serve drives the server's handler directly, setting the local (server-side)
// address so we can simulate a connection arriving over USB (loopback) vs over
// WiFi/LAN (a routable address).
func serve(srv *Server, method, target, localIP, body string) *httptest.ResponseRecorder {
	var r *http.Request
	if body != "" {
		r = httptest.NewRequest(method, target, strings.NewReader(body))
	} else {
		r = httptest.NewRequest(method, target, nil)
	}
	if localIP != "" {
		addr := &net.TCPAddr{IP: net.ParseIP(localIP), Port: 8080}
		r = r.WithContext(context.WithValue(r.Context(), localAddrCtxKey, addr))
	}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, r)
	return rec
}

// serveReq serves a request that comes over USB.
func serveReq(srv *Server, r *http.Request) *httptest.ResponseRecorder {
	addr := &net.TCPAddr{IP: net.ParseIP("127.0.0.1"), Port: 8080}
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, r.WithContext(context.WithValue(r.Context(), localAddrCtxKey, addr)))
	return rec
}

func TestHomeAndStatus(t *testing.T) {
	srv := New(Options{
		Version: "9.9-test",
		StatusFn: func() Status {
			return Status{Project: "Test House", Resources: 42, Programs: 7,
				WallClock: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)}
		},
	})
	// Loopback (USB-equivalent) is served without a login.
	if rec := serve(srv, "GET", "/", "127.0.0.1", ""); !strings.Contains(rec.Body.String(), "<h1>"+brand.Name+"</h1>") || strings.Contains(rec.Body.String(), "{{") {
		t.Fatalf("home page missing content (code %d)", rec.Code)
	}
	var st Status
	rec := serve(srv, "GET", "/api/status", "127.0.0.1", "")
	decode(t, rec, &st)
	if st.Version != "9.9-test" || st.Project != "Test House" || st.Resources != 42 {
		t.Fatalf("status wrong: %+v", st)
	}
	if rec := serve(srv, "GET", "/assets/logo.svg", "127.0.0.1", ""); rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "image/svg+xml" {
		t.Fatalf("logo = %d %s", rec.Code, rec.Header().Get("Content-Type"))
	}
	if rec := serve(srv, "GET", "/nope", "127.0.0.1", ""); rec.Code != http.StatusNotFound {
		t.Fatalf("/nope = %d, want 404", rec.Code)
	}
}

func TestHolidayEndpointMounted(t *testing.T) {
	dir := t.TempDir()
	cal := &holiday.Calendar{Country: "DK", Days: map[string]string{"2026-01-01": "Nytårsdag"}}
	if err := cal.Save(dir + "/" + holiday.CacheFile); err != nil {
		t.Fatal(err)
	}
	e := engine.New()
	e.SetWallClock(time.Date(2026, 1, 1, 9, 0, 0, 0, time.UTC))
	hc := holiday.NewController(e, dir, "DK", nil)
	hc.Start()

	srv := New(Options{Holiday: hc, StatusFn: func() Status { return Status{WallClock: e.WallClock()} }})

	var cal2 holiday.Calendar
	decode(t, serve(srv, "GET", "/api/holidays/", "127.0.0.1", ""), &cal2)
	if cal2.Days["2026-01-01"] != "Nytårsdag" {
		t.Fatalf("holiday endpoint wrong: %+v", cal2)
	}
	var st Status
	decode(t, serve(srv, "GET", "/api/status", "127.0.0.1", ""), &st)
	if st.HolidayCountry != "DK" || st.HolidayDays != 1 || st.HolidayToday != "Nytårsdag" {
		t.Fatalf("status holiday fields wrong: %+v", st)
	}
}

func TestAuthBySource(t *testing.T) {
	srv := New(Options{User: "admin", Pass: "secret", StatusFn: func() Status { return Status{} }})

	// Over WiFi/LAN (routable local addr): no creds -> 401.
	if rec := serve(srv, "GET", "/api/status", "192.168.1.233", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("lan no-auth = %d, want 401", rec.Code)
	}
	// Over WiFi/LAN with correct creds -> 200.
	r := httptest.NewRequest("GET", "/api/status", nil)
	r = r.WithContext(context.WithValue(r.Context(), localAddrCtxKey, &net.TCPAddr{IP: net.ParseIP("192.168.1.233")}))
	r.SetBasicAuth("admin", "secret")
	rec := httptest.NewRecorder()
	srv.Handler().ServeHTTP(rec, r)
	if rec.Code != http.StatusOK {
		t.Fatalf("lan auth = %d, want 200", rec.Code)
	}
	// Over USB (loopback): served with no login.
	if rec := serve(srv, "GET", "/api/status", "127.0.0.1", ""); rec.Code != http.StatusOK {
		t.Fatalf("usb = %d, want 200", rec.Code)
	}
}

func TestAuthNoCredsForbiddenOffUSB(t *testing.T) {
	srv := New(Options{StatusFn: func() Status { return Status{} }}) // no user/pass
	if rec := serve(srv, "GET", "/api/status", "192.168.1.233", ""); rec.Code != http.StatusForbidden {
		t.Fatalf("lan no-creds = %d, want 403", rec.Code)
	}
	if rec := serve(srv, "GET", "/api/status", "127.0.0.1", ""); rec.Code != http.StatusOK {
		t.Fatalf("usb no-creds = %d, want 200", rec.Code)
	}
}

func TestTrustedCIDR(t *testing.T) {
	srv := New(Options{User: "admin", Pass: "x", TrustedCIDRs: []string{"192.168.1.0/24"},
		StatusFn: func() Status { return Status{} }})
	if rec := serve(srv, "GET", "/api/status", "192.168.1.233", ""); rec.Code != http.StatusOK {
		t.Fatalf("trusted cidr = %d, want 200", rec.Code)
	}
	if rec := serve(srv, "GET", "/api/status", "10.0.0.5", ""); rec.Code != http.StatusUnauthorized {
		t.Fatalf("outside cidr = %d, want 401", rec.Code)
	}
}

func TestSettingsGetRedactsAndPatch(t *testing.T) {
	var got SettingsPatch
	srv := New(Options{
		SettingsFn: func() SettingsView {
			return SettingsView{WiFiSSID: "net", WiFiPSKSet: true, WebLanguage: "da"}
		},
		ApplySettingsFn: func(p SettingsPatch) (ApplyResult, error) {
			got = p
			return ApplyResult{Applied: []string{"wifi"}}, nil
		},
	})

	var v SettingsView
	decode(t, serve(srv, "GET", "/api/settings", "127.0.0.1", ""), &v)
	if v.WiFiSSID != "net" || !v.WiFiPSKSet || v.WebLanguage != "da" {
		t.Fatalf("settings view wrong: %+v", v)
	}

	rec := serve(srv, "POST", "/api/settings", "127.0.0.1", `{"wifi_ssid":"new","wifi_psk":""}`)
	if rec.Code != http.StatusOK {
		t.Fatalf("patch POST = %d", rec.Code)
	}
	if got.WiFiSSID == nil || *got.WiFiSSID != "new" {
		t.Fatalf("patch ssid not received: %+v", got.WiFiSSID)
	}
	if got.WiFiPSK == nil || *got.WiFiPSK != "" {
		t.Fatalf("empty psk should decode to a present empty pointer (app keeps it): %v", got.WiFiPSK)
	}
	var res ApplyResult
	decode(t, rec, &res)
	if len(res.Applied) != 1 || res.Applied[0] != "wifi" {
		t.Fatalf("apply result wrong: %+v", res)
	}
}

func TestWirelessAndLEDs(t *testing.T) {
	var (
		pairStarted bool
		named       struct {
			serial uint64
			name   string
		}
		ctrl struct {
			serial  uint64
			dimming bool
			on      bool
			level   int
		}
		removed uint64
	)
	srv := New(Options{
		LEDStateFn: func() any {
			return map[string]any{"green": "heartbeat", "red": "wireless_alarm", "blue": "wireless_activity"}
		},
		WirelessFn: func() any {
			return map[string]any{"supported": true, "pairing": pairStarted,
				"devices": []map[string]any{{"serial": "640111223344", "name": "Kitchen"}}}
		},
		WirelessPairFn: func(start bool) error { pairStarted = start; return nil },
		WirelessNameFn: func(s uint64, n string) error { named.serial, named.name = s, n; return nil },
		WirelessCtrlFn: func(s uint64, d, on bool, l int) error {
			ctrl.serial, ctrl.dimming, ctrl.on, ctrl.level = s, d, on, l
			return nil
		},
		WirelessRemoveFn: func(s uint64) error { removed = s; return nil },
	})

	// LED + wireless GET (USB/loopback: no login).
	var leds map[string]any
	decode(t, serve(srv, "GET", "/api/leds", "127.0.0.1", ""), &leds)
	if leds["green"] != "heartbeat" {
		t.Fatalf("leds green = %v", leds["green"])
	}
	var wl map[string]any
	decode(t, serve(srv, "GET", "/api/wireless", "127.0.0.1", ""), &wl)
	if wl["supported"] != true {
		t.Fatalf("wireless supported = %v", wl["supported"])
	}

	// Start pairing.
	if rec := serve(srv, "POST", "/api/wireless/pair", "127.0.0.1", `{"action":"start"}`); rec.Code != http.StatusOK || !pairStarted {
		t.Fatalf("pair start code=%d started=%v", rec.Code, pairStarted)
	}
	// Name a device (serial parsed from hex).
	if rec := serve(srv, "POST", "/api/wireless/name", "127.0.0.1", `{"serial":"640111223344","name":"Lamp"}`); rec.Code != http.StatusOK {
		t.Fatalf("name code=%d", rec.Code)
	}
	if named.serial != 0x640111223344 || named.name != "Lamp" {
		t.Fatalf("name got %#x/%q", named.serial, named.name)
	}
	// Control: level present -> dimming.
	serve(srv, "POST", "/api/wireless/control", "127.0.0.1", `{"serial":"640111223344","level":42}`)
	if !ctrl.dimming || ctrl.level != 42 {
		t.Fatalf("control dimming=%v level=%d", ctrl.dimming, ctrl.level)
	}
	// Control: on without level -> relay.
	serve(srv, "POST", "/api/wireless/control", "127.0.0.1", `{"serial":"640111223344","on":true}`)
	if ctrl.dimming || !ctrl.on {
		t.Fatalf("control relay dimming=%v on=%v", ctrl.dimming, ctrl.on)
	}
	// Remove.
	serve(srv, "POST", "/api/wireless/remove", "127.0.0.1", `{"serial":"640111223344"}`)
	if removed != 0x640111223344 {
		t.Fatalf("removed = %#x", removed)
	}
	// Bad serial -> 400.
	if rec := serve(srv, "POST", "/api/wireless/remove", "127.0.0.1", `{"serial":"zzz"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("bad serial = %d, want 400", rec.Code)
	}
	// Pair requires POST.
	if rec := serve(srv, "GET", "/api/wireless/pair", "127.0.0.1", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("pair GET = %d, want 405", rec.Code)
	}
}

func TestDriversAndAdapters(t *testing.T) {
	var (
		tested struct {
			name string
			n    int
		}
		installed string
		removed   string
		libLoaded string
		autoload  struct {
			name string
			on   bool
		}
		adapterCfg struct {
			iface string
			p     AdapterPatch
		}
		roamGot struct {
			iface string
			p     RoamPatch
		}
	)
	srv := New(Options{
		DriversFn: func() any {
			return []map[string]any{{"name": "usbnet", "status": "loaded", "autoload": true}}
		},
		DriverTestFn: func(name string, ko []byte) (any, error) {
			tested.name, tested.n = name, len(ko)
			return map[string]any{"name": "usbnet", "ok": true, "loaded": true, "output": "ok"}, nil
		},
		DriverInstallFn:  func(name string) error { installed = name; return nil },
		DriverRemoveFn:   func(name string) error { removed = name; return nil },
		DriverLoadFn:     func(name string) error { return nil },
		DriverUnloadFn:   func(name string) error { return nil },
		DriverAutoloadFn: func(name string, on bool) error { autoload.name, autoload.on = name, on; return nil },
		DriverLibraryFn: func() any {
			return map[string]any{"release": "6.18.69", "place": "sd", "modules": []map[string]any{{"name": "rt2800usb", "loaded": libLoaded == "rt2800usb"}}}
		},
		DriverLibLoadFn:   func(name string) error { libLoaded = name; return nil },
		DriverLibUnloadFn: func(name string) error { libLoaded = ""; return nil },
		AdaptersFn: func() any {
			return []map[string]any{{"name": "eth1", "type": "wired", "up": true, "ip": "192.168.1.197"}}
		},
		ApplyAdapterFn: func(iface string, p AdapterPatch) (ApplyResult, error) {
			adapterCfg.iface, adapterCfg.p = iface, p
			return ApplyResult{Applied: []string{iface}}, nil
		},
		WifiScanFn: func(iface string) (any, error) {
			return []map[string]any{{"ssid": "Home", "signal_dbm": -55, "secured": true}}, nil
		},
		WifiAPsFn: func(iface string) (any, error) {
			return map[string]any{"aps": []map[string]any{{"bssid": "02:11:22:33:44:A1", "current": true}}}, nil
		},
		WifiRoamFn: func(iface string, p RoamPatch) (any, error) {
			roamGot.iface, roamGot.p = iface, p
			return map[string]any{"enabled": true}, nil
		},
	})

	// GET drivers list.
	var list []map[string]any
	decode(t, serve(srv, "GET", "/api/drivers", "127.0.0.1", ""), &list)
	if len(list) != 1 || list[0]["name"] != "usbnet" {
		t.Fatalf("drivers list wrong: %+v", list)
	}

	// Upload (raw body) → test-load; name from query.
	var tr map[string]any
	decode(t, serve(srv, "POST", "/api/drivers/upload?name=usbnet.ko", "127.0.0.1", "ELFBYTES"), &tr)
	if tested.name != "usbnet.ko" || tested.n != len("ELFBYTES") || tr["ok"] != true {
		t.Fatalf("upload test wrong: name=%q n=%d res=%+v", tested.name, tested.n, tr)
	}
	// Upload without name → 400.
	if rec := serve(srv, "POST", "/api/drivers/upload", "127.0.0.1", "x"); rec.Code != http.StatusBadRequest {
		t.Fatalf("upload no-name = %d, want 400", rec.Code)
	}

	// Install / remove / autoload.
	if rec := serve(srv, "POST", "/api/drivers/install", "127.0.0.1", `{"name":"usbnet"}`); rec.Code != http.StatusOK || installed != "usbnet" {
		t.Fatalf("install code=%d installed=%q", rec.Code, installed)
	}
	if rec := serve(srv, "POST", "/api/drivers/remove", "127.0.0.1", `{"name":"usbnet"}`); rec.Code != http.StatusOK || removed != "usbnet" {
		t.Fatalf("remove code=%d removed=%q", rec.Code, removed)
	}
	if rec := serve(srv, "POST", "/api/drivers/autoload", "127.0.0.1", `{"name":"usbnet","on":false}`); rec.Code != http.StatusOK {
		t.Fatalf("autoload code=%d", rec.Code)
	}
	if autoload.name != "usbnet" || autoload.on {
		t.Fatalf("autoload got %q/%v", autoload.name, autoload.on)
	}
	// Autoload missing 'on' → 400.
	if rec := serve(srv, "POST", "/api/drivers/autoload", "127.0.0.1", `{"name":"usbnet"}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("autoload no-on = %d, want 400", rec.Code)
	}
	// Install requires POST.
	if rec := serve(srv, "GET", "/api/drivers/install", "127.0.0.1", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("install GET = %d, want 405", rec.Code)
	}

	// Module library: list, load (returns the refreshed library), unload, bad body.
	var lib map[string]any
	decode(t, serve(srv, "GET", "/api/drivers/library", "127.0.0.1", ""), &lib)
	if lib["release"] != "6.18.69" || lib["place"] != "sd" {
		t.Fatalf("library wrong: %+v", lib)
	}
	decode(t, serve(srv, "POST", "/api/drivers/library/load", "127.0.0.1", `{"name":"rt2800usb"}`), &lib)
	if libLoaded != "rt2800usb" || lib["modules"].([]any)[0].(map[string]any)["loaded"] != true {
		t.Fatalf("library load: loaded=%q lib=%+v", libLoaded, lib)
	}
	if rec := serve(srv, "POST", "/api/drivers/library/unload", "127.0.0.1", `{"name":"rt2800usb"}`); rec.Code != http.StatusOK || libLoaded != "" {
		t.Fatalf("library unload code=%d loaded=%q", rec.Code, libLoaded)
	}
	if rec := serve(srv, "POST", "/api/drivers/library/load", "127.0.0.1", `{}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("library load no-name = %d, want 400", rec.Code)
	}

	// Adapters GET + apply.
	var ads []map[string]any
	decode(t, serve(srv, "GET", "/api/adapters", "127.0.0.1", ""), &ads)
	if len(ads) != 1 || ads[0]["name"] != "eth1" {
		t.Fatalf("adapters list wrong: %+v", ads)
	}
	var ar ApplyResult
	decode(t, serve(srv, "POST", "/api/adapters/apply", "127.0.0.1", `{"iface":"eth1","enabled":true,"mode":"static","ip":"10.0.0.5"}`), &ar)
	if adapterCfg.iface != "eth1" || adapterCfg.p.Mode == nil || *adapterCfg.p.Mode != "static" || adapterCfg.p.IP == nil || *adapterCfg.p.IP != "10.0.0.5" {
		t.Fatalf("adapter apply wrong: iface=%q patch=%+v", adapterCfg.iface, adapterCfg.p)
	}
	if len(ar.Applied) != 1 || ar.Applied[0] != "eth1" {
		t.Fatalf("adapter apply result wrong: %+v", ar)
	}
	// Apply missing iface → 400.
	if rec := serve(srv, "POST", "/api/adapters/apply", "127.0.0.1", `{"enabled":true}`); rec.Code != http.StatusBadRequest {
		t.Fatalf("apply no-iface = %d, want 400", rec.Code)
	}

	// WiFi apply on a wlan adapter carries SSID/PSK.
	serve(srv, "POST", "/api/adapters/apply", "127.0.0.1", `{"iface":"wlan0","enabled":true,"ssid":"Home","psk":"secret"}`)
	if adapterCfg.iface != "wlan0" || adapterCfg.p.SSID == nil || *adapterCfg.p.SSID != "Home" || adapterCfg.p.PSK == nil || *adapterCfg.p.PSK != "secret" {
		t.Fatalf("wifi apply wrong: iface=%q patch=%+v", adapterCfg.iface, adapterCfg.p)
	}

	// WiFi scan.
	var nets []map[string]any
	decode(t, serve(srv, "GET", "/api/wifi/scan?iface=wlan0", "127.0.0.1", ""), &nets)
	if len(nets) != 1 || nets[0]["ssid"] != "Home" {
		t.Fatalf("scan wrong: %+v", nets)
	}

	// Access points + roaming settings / reconnect.
	var apv map[string]any
	decode(t, serve(srv, "GET", "/api/wifi/aps?iface=wlan0", "127.0.0.1", ""), &apv)
	if aps, _ := apv["aps"].([]any); len(aps) != 1 {
		t.Fatalf("aps wrong: %+v", apv)
	}
	var rv map[string]any
	decode(t, serve(srv, "POST", "/api/wifi/roam", "127.0.0.1", `{"iface":"wlan0","enabled":false,"threshold":-65,"gain":8,"reconnect":true}`), &rv)
	if roamGot.iface != "wlan0" || roamGot.p.Enabled == nil || *roamGot.p.Enabled || roamGot.p.Threshold == nil || *roamGot.p.Threshold != -65 ||
		roamGot.p.Gain == nil || *roamGot.p.Gain != 8 || !roamGot.p.Reconnect {
		t.Fatalf("roam patch wrong: %+v", roamGot)
	}
	if rec := serve(srv, "GET", "/api/wifi/roam", "127.0.0.1", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Fatalf("roam GET = %d, want 405", rec.Code)
	}
}

func decode(t *testing.T, rec *httptest.ResponseRecorder, v any) {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body.String())
	}
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		t.Fatalf("decode: %v (%s)", err, rec.Body.String())
	}
}

func TestStick(t *testing.T) {
	srv := New(Options{User: "u", Pass: "p", TrustedCIDRs: []string{"127.0.0.0/8"}})
	if rec := serve(srv, "GET", "/api/stick", "127.0.0.1", ""); rec.Code != http.StatusNotImplemented {
		t.Errorf("without a stick: %d", rec.Code)
	}
	grown := false
	srv = New(Options{User: "u", Pass: "p", TrustedCIDRs: []string{"127.0.0.0/8"},
		StickFn: func() any { return map[string]bool{"can_grow": !grown} },
		StickGrowFn: func() (any, error) {
			if grown {
				return nil, errors.New("again")
			}
			grown = true
			return map[string]bool{"can_grow": false}, nil
		}})
	for _, c := range []struct {
		method, ip string
		code       int
		body       string
	}{
		{"GET", "127.0.0.1", 200, `"can_grow":true`},
		{"POST", "10.0.0.5", 401, ""}, // needs the login
		{"DELETE", "127.0.0.1", 405, ""},
		{"POST", "127.0.0.1", 200, `"can_grow":false`},
		{"POST", "127.0.0.1", 409, "again"},
	} {
		rec := serve(srv, c.method, "/api/stick", c.ip, "")
		if rec.Code != c.code || !strings.Contains(strings.ReplaceAll(rec.Body.String(), " ", ""), c.body) {
			t.Errorf("%s from %s: %d %s", c.method, c.ip, rec.Code, rec.Body)
		}
	}
}

// The page shows when it is used over the USB cable.
func TestStatusUSB(t *testing.T) {
	old := usbNets
	defer func() { usbNets = old }()
	usbNets = func() []*net.IPNet {
		return []*net.IPNet{{IP: net.IPv4(10, 18, 93, 2), Mask: net.CIDRMask(32, 32)}}
	}
	srv := New(Options{User: "a", Pass: "b", TrustedCIDRs: []string{"192.168.1.0/24"}})
	for ip, want := range map[string]bool{"10.18.93.2": true, "192.168.1.5": false, "127.0.0.1": false} {
		var st Status
		decode(t, serve(srv, "GET", "/api/status", ip, ""), &st)
		if st.USB != want {
			t.Errorf("%s: %v", ip, st.USB)
		}
	}
}
