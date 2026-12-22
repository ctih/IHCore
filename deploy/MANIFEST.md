# On-box change manifest — delta from stock firmware

The authoritative record of **everything this firmware changes on a controller**,
relative to a stock LK IHC unit, when it is installed on the **stock Linux system**. Keep
this current: it is what makes an install reproducible, and what you reverse to roll back.

Status legend: ✅ verified on hardware · ⏳ open / not yet done.

---

## Baseline (stock)

A stock unit runs the **Java controller app**, supervised by an `/etc/inittab`
respawn chain:

```
init → start-application.sh → controller.sh → java   (holds /dev/watchdog, /dev/ttyS2)
```

Persistent storage is on flash at `/mnt/fsuser-1`. The controller storage dir is
`/mnt/fsuser-1/utcs/controller/storage` (referred to below as `<storage>`).

---

## Files this firmware places on the box

| File | Location | Persistent? | Purpose |
|------|----------|-------------|---------|
| `ihcd` | `/mnt/fsuser-1/ihc/ihcd` | ✅ flash | the daemon binary (boot-persistent) |
| `ihcrecovery` | `/mnt/fsuser-1/ihc/ihcrecovery` | ✅ flash | firmware-switch helper; serves `:8099` in **both** custom and stock modes |
| `switch.sh` | `/mnt/fsuser-1/ihc/switch.sh` | ✅ flash | boot-decision logic, invoked by the replaced hook (see below) |
| `ihc.conf` | `<storage>/ihc.conf` | ✅ flash | config + real secrets (chmod 600) |
| `autostart.enabled` | `<storage>/autostart.enabled` | ✅ flash | present ⇒ boot into custom firmware; absent ⇒ boot stock |
| `boot-stock-once` | `<storage>/boot-stock-once` | ✅ flash | one-shot: next boot runs stock, then self-clears |
| `.bootcount` | `<storage>/.bootcount` | ✅ flash | crash-loop guard counter (cleared after 60 s healthy) |
| `drivers/*.ko` | `<storage>/drivers/` | ✅ flash | kept kernel modules (e.g. `usbnet`, `cdc_ether` for USB Ethernet) |
| `drivers.json` | `<storage>/drivers.json` | ✅ flash | driver manifest (install order, autoload, sha256; also system drivers adopted from `/lib/modules`, with their original path) |
| `ihc-drivers/*.ko` | `/mnt/mmcblk0p1/ihc-drivers/` (SD card) | ✅ SD | drivers **parked** from the Drivers page: Remove, or Load at boot off for a system driver. Restorable from the page. Falls back to `<storage>/drivers/archive/` when no SD card is mounted |
| `ihc-drivers/versions/<module>/<id>.ko` (+ `STOCK`) | `/mnt/mmcblk0p1/ihc-drivers/versions/` (SD card) | ✅ SD | **driver version store**: every driver file replaced by a newer version (an upload on the Drivers page, "Use this version", or `install-wifi-driver.sh`) is kept here, named by srcversion; `STOCK` holds the id of the controller's original. Shown as "Older versions" on the Drivers page (switch back / delete). Falls back to `<storage>/drivers/archive/versions/` without an SD card. Replaces the earlier `/mnt/fsuser-1/ihc/8188eu.ko.stock` backup (migrated automatically) |
| `netadapters.json` | `<storage>/netadapters.json` | ✅ flash | per-adapter network config (incl. per-wlan SSID/PSK and WiFi roaming settings `roam_off` / `roam_threshold` / `roam_gain`; absent = on, −70 dBm, 10 dB) |
| `wireless.json` | `<storage>/wireless.json` | ✅ flash | paired IHC Wireless devices |
| `holidays.json` | `<storage>/holidays.json` | ✅ flash | cached holiday calendar |
| `bin/wpa_supplicant`, `bin/wpa_cli` | `/mnt/fsuser-1/ihc/bin/` | ✅ flash | ✅ **wpa_supplicant v2.11** (static musl, ihc wext patch) — used by ihcd instead of the stock v0.6.9 when present and executable; see below |
| `ihcd.log`, `ihc-switch.log`, `ihcrecovery.log` | `/tmp/` | ❌ | runtime logs (volatile by design — no flash wear) |

> The reference `.ko` modules are tracked in [`docs/kernel-abi/`](../docs/kernel-abi/)
> (they are hard to rebuild — they need the exact AT91 kernel build), including the
> fixed WiFi driver `8188eu.ko`.

## Stock files modified in place (backed up, reversible)

| Stock file | Change | Backup |
|------------|--------|--------|
| `/usr/bin/start-application.sh` | replaced by the **boot switcher** (runs `switch.sh`) | original saved as `start-application.sh.stock` |
| `/mnt/fsuser-1/utcs/controller/webroot/index.html` | adds a **"Skift firmware (IHCore)"** link to the stock landing page (→ recovery `:8099`) | original saved as `index.html.stock` |
| `/lib/modules/2.6.38.8/kernel/drivers/net/wireless/rtl8188eu/8188eu.ko` | ✅ **WiFi driver replaced** with the fixed lwfinger `rtl8188eu` build + ihc patch — installed by [`install-wifi-driver.sh`](install-wifi-driver.sh) | version store: `ihc-drivers/versions/8188eu/87F4E8B081AA3EFF4D9441E.ko` (SD card) |

### ✅ WiFi driver (RTL8188EU USB dongle)

The stock driver — Realtek vendor **v4.1.4_6773.20130222** — **wedges on any WiFi
re-association**: `wpa_supplicant` hangs in uninterruptible "D" state inside the
driver, the radio dies, and only a reboot recovers. The replacement is the same chip
driver from [lwfinger/rtl8188eu](https://github.com/lwfinger/rtl8188eu), built against
this exact kernel (recipe: [`docs/kernel-abi/at91-kernel-build.md`](../docs/kernel-abi/at91-kernel-build.md)).
It survived repeated kill/restart re-association cycles with no wedge. On top of it,
[`rtl8188eu-ihc.patch`](../docs/kernel-abi/rtl8188eu-ihc.patch) makes scans report every
access point's real signal, so with several APs on one SSID the box joins the
**nearest** one (before, it often stuck to a far AP at −80 dBm).

| | file md5 | srcversion (`/sys/module/8188eu/srcversion`) | version | size |
|---|---|---|---|---|
| stock | `312556f0254c0e5ef456a950a32b3bad` | `87F4E8B081AA3EFF4D9441E` | `v4.1.4_6773.20130222` | 975 240 |
| previous fix (plain lwfinger) | `732d336497707b0183de1ee627ac958c` | `09776CF399953E4B18320DE` | `v4.1.4_6773.20130222` | 959 008 |
| **fixed (lwfinger + ihc patch)** | `065240941eebc782c883e37307322bea` | `417B9464A5FA4537C905632` | `v4.1.4_6773.20130222-lwf.f5d1c8d.ihc2` | 959 382 |

The installer upgrades a box with the stock driver or the previous fix (each is kept
as an older version).

- **Install:** `.\push.ps1 -TargetHost <box> -WifiDriver ..\docs\kernel-abi\8188eu.ko`, then
  **reboot**. The installer refuses anything that isn't for this kernel (vermagic),
  isn't the fixed source (srcversion) or doesn't match the reference md5 (`--force` for
  a deliberate rebuild), and refuses to replace an unknown installed build without
  `--force`.
- **Old versions are kept, not deleted:** the driver being replaced is moved to the
  driver version store on the SD card (see the table above) — the same store the
  Drivers page uses, so the stock driver shows there as an older version marked
  "stock", with "Use this version" / "Delete". The script and the page can be mixed.
- **Never hot-swapped:** unloading the stock driver is exactly the re-init path that
  wedges it, so the new file takes effect at the next boot (udev loads it when the
  dongle enumerates). The Drivers page says so while the running driver differs.
- **Roaming (ihcd, no extra files):** `wpa_supplicant` (0.6.9 or 2.11) never changes AP once
  connected. ihcd samples the link every 30 s; when the 3-minute median stays below
  the threshold (default −70 dBm) and a scan shows an AP of the same network at least
  the minimum gain (default 10 dB) stronger, it reconnects (WiFi drops a few seconds,
  at most once per 20 min). Settings and an access-point list with a "Reconnect to
  strongest AP" button are on the Network page. MQTT/HA reconnects automatically
  after any drop.
- **Link watchdog (ihcd):** an enabled WiFi adapter whose supplicant is not
  `COMPLETED`, or that is associated but holds no IPv4 address, for 2 min is
  reconnected, then again after 4, 8 and every 15 min until it is up. (Before, a
  failed boot-time bring-up was never retried, and a re-plugged dongle — e.g.
  moved onto a USB hub — re-associated but never re-ran DHCP.)
- **Check:** `sh install-wifi-driver.sh --status` — installed vs running driver, stored versions.
- **Space:** the rootfs has ~1.2 MB free. The current driver is moved out (verified
  copy) before the new one is copied in, so there is always room; a failed copy puts
  the previous driver back.
- **Stock fallback:** the driver is shared by both firmwares, so stock Java also gets
  the fixed driver while this is installed. Expected to be harmless (same chip, same
  `wlan0` interface) but ⏳ **not yet tested under stock Java**.

### ✅ wpa_supplicant 2.11 (replaces the stock 0.6.9 at run time)

The stock `/usr/sbin/wpa_supplicant` is **v0.6.9 (2009)**: it predates the KRACK
fixes (2017) and every later security fix. The firmware ships **v2.11**, built
static against musl (no dependency on the box's glibc 2.8), with a small patch for
the rtl8188eu wext driver. Recipe, patch and reasoning:
[`docs/wpa_supplicant/`](../docs/wpa_supplicant/README.md).

| | md5 | size |
|---|---|---|
| `wpa_supplicant` v2.11 + ihc patch | `73871b0388843c48c9cf5d54a4a72f85` | 587 500 |
| `wpa_cli` v2.11 | `cfb765a34305e7e01a3d0589a707b66f` | 128 492 |

- **Install:** `.\push.ps1 -TargetHost <box> -Supplicant ..\docs\wpa_supplicant`
  (runs [`install-wpa-supplicant.sh`](install-wpa-supplicant.sh): md5-verified, test-runs
  the binary, installs to `/mnt/fsuser-1/ihc/bin/`). Active from ihcd's next WiFi
  (re)connect or reboot. **Nothing on the rootfs changes**; the stock binary stays.
- **Fallback:** ihcd uses the stock binary when the ihc one is missing or not
  executable, or fails to start. The Network page shows which one runs
  ("WiFi supplicant: v2.11 (ihc)").
- **Check / undo:** `sh install-wpa-supplicant.sh --status` / `--remove`.
- **WPA3 is not possible** on this hardware/kernel: SAE needs cfg80211/nl80211
  support that 2.6.38 predates, and the 8188eu driver is wext-only.
- Verified on a controller 2026-12-20: two cold boots straight onto 2.11
  (COMPLETED in ~2.5 s, WPA2-PSK/CCMP, nearest AP), reconnects via the Network page,
  and the link watchdog recovering a killed supplicant.

## Runtime changes (processes, not files)

| Change | How | Reversible |
|--------|-----|-----------|
| ✅ Stock Java **paused** | `kill -STOP` on `start-application.sh` + `controller.sh` (freezes the inittab respawner), then `kill` java | `kill -CONT` the saved pids |
| ✅ `ihcd` **started** | at boot: switcher `exec`s `/mnt/fsuser-1/ihc/ihcd -storage <storage>`. (Dev hot-deploy via `install.sh` still runs it from `/tmp`.) | `kill ihcd`; or switch to stock |
| ✅ Holds `/dev/watchdog` | ihcd pets every 4 s (NOWAYOUT — a dead/invalid ihcd reboots the unit) | disarmed with magic-close on clean exit |
| ✅ Opens `/dev/ttyS2` (RF), `/dev/spidev0.0` (wired), binds `:80` (web UI; stock Java isn't running so the port is free) | ihcd on start | released on exit |

## ✅ Boot persistence + firmware switch (done, hardware-verified)

The boot switcher (`switch.sh`, installed as `/usr/bin/start-application.sh`) decides
each boot which firmware to run, **fail-safe to stock**:

- `autostart.enabled` present **and** `/mnt/fsuser-1/ihc/ihcd` exists → run custom
  firmware from flash; otherwise `exec` the saved stock app (`.stock`).
- **One-shot stock:** if `boot-stock-once` is present, the switcher removes it and boots
  stock once (self-healing escape hatch), leaving `autostart.enabled` intact.
- **Crash-loop guard:** each custom boot increments `<storage>/.bootcount`; at ≥ 3 the
  switcher disables `autostart.enabled` and boots stock. On a healthy boot `ihcd` clears
  `.bootcount` after 60 s, so a one-off bad boot does not trip it.
- **Recovery helper** (`ihcrecovery`, `:8099`) runs in **both** modes — the way back to
  custom from stock, and to stock from custom. SSH + usb0 also come up before the app in
  both modes (independent backstop).
- Switching from the UI: stock landing page → "Skift firmware (IHCore)" link → recovery
  `:8099`; the custom web UI exposes the reverse.

Verified on a controller 2026-12-19: enable autostart → reboot → custom firmware
auto-started from flash (`ihcd` + `ihcrecovery`), no Java, `.bootcount` set to 1 then
self-cleared after the health window, stock-page link present.

## Rollback (fastest first)

1. **Recovery page** — open `:8099`, "Return to stock firmware & reboot" (clears
   `autostart.enabled` and reboots to stock). Or "Boot stock once" for a one-shot.
2. **On-box** — `deploy/install-switch.sh --revert` restores the stock hook +
   `index.html` and removes the switch flags.
3. **Automatic** — three failed custom boots auto-revert to stock (crash-loop guard).
4. **Power-cycle** with `autostart.enabled` cleared (or the stock hook restored) — the
   unit comes up on stock Java regardless.
5. **WiFi driver** (independent of the firmware switch) —
   Drivers page → 8188eu → Older versions → the "stock" one → "Use this version", or
   `sh install-wifi-driver.sh --revert`; then reboot. USB (`usb0`) stays up either way.
6. **wpa_supplicant** — `sh install-wpa-supplicant.sh --remove` (or just
   `chmod -x /mnt/fsuser-1/ihc/bin/wpa_supplicant`): ihcd uses the stock v0.6.9 from
   its next WiFi (re)connect.
