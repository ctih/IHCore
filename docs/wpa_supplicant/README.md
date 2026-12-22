# wpa_supplicant 2.11 for the IHC controller

The controller ships **wpa_supplicant v0.6.9 (2009)** in `/usr/sbin`. It predates
the KRACK fixes (2017) and every later security fix. This firmware replaces it at run
time with **v2.11**, built here.

| File | What |
|------|------|
| [`build.sh`](build.sh) | reproducible build on the WSL2 build host (static musl 1.2.5, ARMv5) — sha256-pins both tarballs, bit-for-bit reproducible |
| [`wpa_supplicant.config`](wpa_supplicant.config) | build `.config`: wext only, internal TLS/crypto, ctrl iface, no libnl/openssl |
| [`wpa_supplicant-2.11-ihc.patch`](wpa_supplicant-2.11-ihc.patch) | three fixes in `src/drivers/driver_wext.[ch]` for the rtl8188eu (below) |
| `wpa_supplicant`, `wpa_cli` | the built, stripped binaries (md5 in [`deploy/MANIFEST.md`](../../deploy/MANIFEST.md)) |

Install with `deploy\push.ps1 -Supplicant ..\docs\wpa_supplicant` →
`deploy/install-wpa-supplicant.sh` → `/mnt/fsuser-1/ihc/bin/` (the rootfs has
~1 MB free). ihcd uses it when present and executable and falls back to the stock
binary otherwise (`netcfg.IHCSupplicant`, `startSupplicant`).

**WPA3 is not possible here**: SAE needs cfg80211/nl80211 support newer than kernel
2.6.38, and the 8188eu driver is wext-only. 2.11 gives WPA2-PSK/CCMP with current
fixes.

## The patch (why stock 2.11 does not work on this box)

All three were found on a controller with `-dd` debug logs.

1. **BSSID before SSID.** The wext backend sets SSID, then BSSID (non-cfg80211
   order). The rtl8188eu starts its own join on SIOCSIWESSID, picking the
   strongest AP itself, and ignores SIOCSIWAP while joining. So it could associate
   with a different AP than wpa_supplicant chose → 4-way handshake timeout
   (deauth reason 15). With BSSID first, the driver joins exactly the chosen AP.
2. **IW_AUTH_MFP → EOPNOTSUPP.** The 2013 driver has no 802.11w case in
   `rtw_wx_set_auth`. 2.11 always sets IW_AUTH_MFP, so every associate call
   reported failure. The patch treats EOPNOTSUPP as "no MFP" unless MFP is
   *required*.
3. **Spurious "AP 00:00:00:00:00:00" at join start.** Within milliseconds of the
   associate request the driver reports a disassociation. 2.11, unlike 0.6.9,
   then fails the attempt, ignore-lists the AP and queues a new connect, which
   tears the link down mid-handshake once the driver has actually joined. That
   repeats across every AP until the network is temporarily disabled. This
   happened on every cold boot. The patch ignores a disassociation event within
   2 s of our own associate request; real failures arrive later and are still
   reported.

## What was tried and does not work

Steering to a chosen BSSID while connected — `ROAM <bssid>`, or `DISCONNECT` +
`BSSID 0 <bssid>` + `RECONNECT` — eventually leaves the driver in an
assoc/disassoc loop that only an interface bounce clears. So ihcd's roaming keeps
using a full reconnect (kill, `ifconfig down/up`, restart), which joins the
strongest AP in ~3 s (`internal/app/roam.go`).

A failed join loop can also leave the driver or APs refusing handshakes for a few
minutes, even for the stock supplicant. ihcd's link watchdog reconnects an
enabled WiFi adapter that is not `COMPLETED` for 2 min, with backoff (4, 8, then
every 15 min).
