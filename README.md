# IHCore — firmware for the LK IHC Visual Controller V3

[![Active controllers](https://raw.githubusercontent.com/ctih/IHCore/stats/active.svg)](https://github.com/ctih/IHCore/blob/stats/README.md)
[![Installs](https://raw.githubusercontent.com/ctih/IHCore/stats/installs.svg)](https://github.com/ctih/IHCore/blob/stats/README.md)

IHCore runs **on the controller itself** and takes over from the stock Java application. It
reads the same IHC Visual project, drives the same wired and wireless products, and adds a
modern web page and Home Assistant support.

> IHCore is an independent project. It is not made by, connected to or supported by
> LK or Schneider Electric. IHC and LK are names of their owners and are only used here to
> say which hardware this is for.

> [!WARNING]
> This replaces the software that switches your lights and, if you have one, your alarm.
> It is work in progress. Use it on a controller you can reach and can live without for an
> evening, and keep a backup of your project.

## Runs from a USB stick: nothing to install

IHCore can run entirely from a USB stick. **You don't have to install anything on the
controller**: the original system, your project and your settings in its internal storage
stay as they are.

- **Try it, or keep it that way.** The program, your settings and changes to the project are
  stored on the stick. It can stay in the controller for good.
- **Go back at any time.** Pull out the stick and restart: the original system starts again.
- **Installing is a choice.** If you would rather run without a stick, IHCore can be installed
  to the internal storage from the web page. That replaces the original system, so it makes a
  full backup first and asks before it erases anything.

## Get started

You need an LK IHC Visual Controller V3 and a USB stick of 1 GB or more. The stick is erased.

1. Download [`ihcore.img.xz`](https://github.com/ctih/IHCore/releases/latest/download/ihcore.img.xz).
   The link always gives the newest version.
2. Write it to the stick with [Raspberry Pi Imager](https://www.raspberrypi.com/software/) on
   Windows, Mac or Linux: choose *Use custom* and the file as it is, and answer *No* to the
   question about settings. If Windows then offers to format a disk, click *Cancel*.
3. Put the stick in the controller and switch its power off and on. The first start takes a
   little longer, because it reads your project from the controller.
4. Open the controller's web page and follow the guide: at `http://10.18.93.2` when your
   computer is connected with the controller's USB cable, or at the address your router
   gave it.

What is new in each version is on the
[releases page](https://github.com/ctih/IHCore/releases/latest). Questions and problems:
[open an issue](https://github.com/ctih/IHCore/issues), without passwords or your project file.

## What it does
- **Runs your project**: links, function blocks, scenes, long presses, timers and the
  state after a power cut, from the `.vis` project that is already on the controller.
- **Edits your project** (new): products, function blocks, their programs and links, on the web
  page with drag and drop, and the last 10 versions to go back to. A live view shows what is on
  and which programs run, and can press every input; [more about it](docs/editor.md).
- **Wired inputs and outputs, IHC Wireless and the RS485 LED dimmer.**
- **Web page** in English and Danish: status, outputs, wireless products and pairing,
  network, drivers, logs, settings.
- **Home Assistant** over MQTT, with automatic discovery: lamps, dimmers, fans, outlets,
  contacts and sensors as what they are, with one device for each room. You choose what is
  sent; lights, fans and outlets are on from the start. Home Assistant needs nothing but an
  MQTT broker.
- **Philips Hue** (new): motion sensors, buttons and contacts of a Hue Bridge drive the
  function blocks of your project, and IHC outputs, push buttons and dimmer blocks control
  the Hue lamps, directly over your network; [more about it](docs/hue.md).
- **Matter** (new, first version): add the controller to Apple Home, Google Home, Alexa or
  Home Assistant with a QR code, without a broker. Of these only Apple Home has been
  tried so far; [more about it](docs/matter.md).
- **Network**: wired and several USB adapters, WiFi with a connect guide, WPA3 on the new
  Linux system.
- **Services**: time from the internet, public-holiday calendar, status LEDs.
- **Updates**: a new version is shown on the web page and installed with one click. If it
  does not run well, the controller goes back to the old one by itself.
- **Counted**: once a day, and without a switch, every controller fetches a small file from
  GitHub, for the number of active controllers at the top, and a new installation fetches
  another one once. Nothing about you or your house is sent; [what it means](docs/active.md).
- **Way back**: the stock application can be started again from the web page.

The daemon is one static program without Java or other dependencies, written in Go using
only the standard library.

## The two parts

| Part | Where | What |
|---|---|---|
| `ihcd` | [`cmd/ihcd`](cmd/ihcd), [`internal/`](internal) | the control program. Runs on the stock Linux 2.6.38 **and** on the new system |
| New Linux system | [`system/`](system) | Linux 6.18 and a new U-Boot, started from a USB stick |

| Also here | |
|---|---|
| `cmd/` | besides `ihcd`: small test and diagnostic programs |
| `configs/` | example settings |
| `deploy/` | installing `ihcd` on the stock Linux system, and undoing it |
| [`docs/drivers.md`](docs/drivers.md) | drivers: what they are and how to add one |
| [`docs/editor.md`](docs/editor.md) | the project editor: what it does, what it cannot do yet, and how it is built |
| [`docs/hue.md`](docs/hue.md) | Philips Hue: what works, and what happens when something fails |
| [`docs/matter.md`](docs/matter.md) | Matter: how it works, and how far it is |
| [`docs/active.md`](docs/active.md) | how the active controllers are counted, and what is sent for it |
| [`docs/updates.md`](docs/updates.md) | updates: how they work and how a version is released |
| [`CHANGELOG.md`](CHANGELOG.md) | what is new in each version |
| other `docs/` | building kernel drivers and WiFi software for the stock Linux 2.6.38 |

## Status

| | |
|---|---|
| `ihcd` with wired outputs, wireless, RS485 dimmer, Home Assistant | in daily use |
| New Linux system from a USB stick | in daily use |
| Installing the new system to the internal flash | works on **one test controller**: install, update, power cut, spare copy, and back to the original system |

Not tested: other controller versions than V3; wireless relays without a dimmer; wired
sensors for temperature, humidity and light; Matter with Google Home, Alexa and Home Assistant.

## Build

```sh
go test ./...

GOOS=linux GOARCH=arm GOARM=5 CGO_ENABLED=0 \
  go build -trimpath -ldflags "-s -w" -o bin/ihcd ./cmd/ihcd
```

The Linux system has its own build: see [`system/README.md`](system/README.md).

## Install

- On the stock Linux system: [`deploy/README.md`](deploy/README.md)
- With the new Linux system from a USB stick: [`system/README.md`](system/README.md)

Settings are made on the web page and stored on the controller in `ihc.conf`.
[`configs/ihc.conf.example`](configs/ihc.conf.example) describes them all. The first time, the
web page starts with a short guide that asks for a password; until one is chosen nothing
else can be reached over the network. Passwords belong on the controller, never in this
repository.

`ihcd` feeds the hardware watchdog: a program that crashes or was damaged in transfer
restarts the controller. Check the md5 sum of a new binary before starting it; the install
scripts do that.

## Changing the name or logo

Both live in [`internal/brand`](internal/brand). Its test names the few other files to edit.

## Licence

Copyright (C) 2026 ctih and the IHCore contributors.

IHCore is free software: you can redistribute it and/or modify it under the terms of the
GNU General Public License as published by the Free Software Foundation, either version 3
of the License, or (at your option) any later version. It comes **without any warranty**.
See [`LICENSE`](LICENSE).

In short: use it, change it, share it. If you pass it on, changed or not, the
people who get it must also get the source code, under the same licence.

This covers everything in this repository, including the photo of the controller, except the
files that come from or build on other projects. Those keep their own licences, see
[`THIRD-PARTY.md`](THIRD-PARTY.md). The licence gives no rights to the names and logos of
others that can be seen on the controller.
