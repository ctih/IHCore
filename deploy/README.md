# deploy/ — provisioning a controller

Everything needed to install this firmware on a controller **reproducibly**, and to
reverse it. It is for the **stock
Linux system**; for the new Linux system see [`system/`](../system/README.md).

| File | Runs on | Purpose |
|------|---------|---------|
| [`MANIFEST.md`](MANIFEST.md) | — | the authoritative delta from stock (files, runtime changes, rollback) |
| [`install.sh`](install.sh) | the box (busybox sh) | idempotent installer/upgrader; fresh install pauses stock Java, upgrade does a watchdog-safe swap |
| [`push.ps1`](push.ps1) | Windows workstation | byte-clean transfer of the binary + `install.sh` to the box, then runs the installer; `-WifiDriver` also installs the fixed WiFi driver |
| [`install-wifi-driver.sh`](install-wifi-driver.sh) | the box (busybox sh) | replaces the stock RTL8188EU WiFi driver with the fixed build (stock kept in the driver version store on the SD card, `--revert`, `--status`); active after reboot |

## Quick start (over USB)

```powershell
# 1. Build the ARMv5 binary
# (in Linux or WSL, in the root of this repository)
GOOS=linux GOARCH=arm GOARM=5 CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o bin/ihcd ./cmd/ihcd

# 2. Push + install (PowerShell). SSH key: -KeyPath, or set IHC_SSH_KEY once
cd deploy
.\push.ps1 -TargetHost 10.18.93.2 -BinPath ..\bin\ihcd
```

`install.sh` verifies the binary (ELF magic + optional md5) **before** touching the
running system, seeds `ihc.conf` only if none exists, pauses stock Java reversibly,
starts `ihcd`, and waits for `/healthz`.

### Fixed WiFi driver

The stock WiFi driver wedges on any re-association (see [MANIFEST](MANIFEST.md#-wifi-driver-rtl8188eu-usb-dongle)).
Install the fixed build, then reboot to activate it:

```powershell
.\push.ps1 -TargetHost 10.18.93.2 -WifiDriver ..\docs\kernel-abi\8188eu.ko
```

On the box afterwards: `sh /tmp/ihc-install/install-wifi-driver.sh --status` shows the
installed vs running driver; `--revert` restores stock.

## ⚠️ Critical gotchas

- **Never** deploy with `powershell -File deploy.ps1` or any pipeline that adds a
  UTF-8 BOM — it corrupts the ELF and the **watchdog reboots the unit to stock**.
  `push.ps1` pipes raw bytes and `install.sh` rejects a BOM'd binary.
- `ihcd` holds the hardware watchdog (NOWAYOUT). A crashed/invalid binary = reboot.
  The md5 gate exists for exactly this reason.
- The built-in network port (`eth0`) is **off** by default (`net.disable_eth0 = true`).
  Turn it on under Network, or in the `ihc.conf` you seed, if you use it.

## Checklist for a controller you depend on

- [ ] Project and settings backed up from the controller.
- [ ] The way back tried once on this or another controller (see [MANIFEST](MANIFEST.md#rollback-fastest-first)).
- [ ] The md5 sum of the `ihcd` you install written down.
- [ ] `ihc.conf` prepared with this controller's own WiFi, MQTT and web passwords. Never
      put that file in git.
- [ ] USB cable connected (`10.18.93.2`), in case LAN or WiFi drops.
- [ ] Nobody needs the lights or the alarm for the next half hour.
- [ ] After `push.ps1`: `/healthz` answers, and inputs, outputs and wireless work.
- [ ] Started again by itself after a restart (`install-switch.sh`), otherwise a power cut
      brings the stock application back.
- [ ] Fixed WiFi driver: install it **over USB** (WiFi is away during the restart), then
      `install-wifi-driver.sh --status` must report running `fixed`.

Set `IHC_LIVE_HOSTS` to the addresses of controllers in daily use and `push.ps1` warns and
waits a few seconds before it touches one of them.
