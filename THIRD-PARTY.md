# Files from other projects

IHCore itself is GPL-3.0-or-later, see [`LICENSE`](LICENSE). These files are not:

| File | From | Licence |
|---|---|---|
| `docs/kernel-abi/8188eu.ko` | [lwfinger/rtl8188eu](https://github.com/lwfinger/rtl8188eu) at `f5d1c8df2e2d8b217ea0113bf2cf3e37df8cb716` + `rtl8188eu-ihc.patch` | GPL-2.0 |
| `docs/kernel-abi/usbnet.ko`, `cdc_ether.ko` | Linux 2.6.38.8 (kernel.org), unchanged | GPL-2.0 |
| `docs/kernel-abi/hello.ko` | test module, source in `at91-kernel-build.md` | GPL-2.0 |
| `docs/kernel-abi/*.config`, `partial.symvers` | build settings and symbol checksums read from the controller's own Linux 2.6.38.8 kernel | GPL-2.0 (kernel) |
| `docs/wpa_supplicant/wpa_supplicant`, `wpa_cli` | [wpa_supplicant 2.11](https://w1.fi/) + `wpa_supplicant-2.11-ihc.patch`, linked with [musl 1.2.5](https://musl.libc.org/) | BSD-3-Clause; musl: MIT |
| `internal/certs/cacert.pem` | Mozilla's CA certificate list (Debian/Ubuntu `ca-certificates` 20260601) | MPL-2.0 |
| `system/board/ihc/overlay/lib/firmware/rtlwifi/rtl8188eufw.bin` | Realtek firmware for the RTL8188EU, identical to the file in lwfinger/rtl8188eu | `LICENCE.rtlwifi_firmware.txt` next to it |
| `system/board/ihc/uboot/` | written for this board, based on U-Boot's `at91sam9260ek` | GPL-2.0-or-later |
| `system/board/ihc/at91-ihc-firefox.dts`, `patches/linux/` | written for this board | GPL-2.0-only |
| `docs/kernel-abi/rtl8188eu-ihc.patch` | changes to lwfinger/rtl8188eu | GPL-2.0 |
| `docs/wpa_supplicant/wpa_supplicant-2.11-ihc.patch` | changes to wpa_supplicant | BSD-3-Clause |

How the binaries were built, step by step: `docs/kernel-abi/at91-kernel-build.md` and
`docs/wpa_supplicant/build.sh`. Anyone who passes on the GPL binaries also has to offer
the matching source: the addresses, versions and patches above.

The Go programs (`ihcd` and the tools in `cmd/`) use no libraries besides Go's own, which
become part of the program: [Go](https://go.dev/LICENSE), Copyright 2009 The Go Authors,
BSD-3-Clause.

A built system image contains many more programs (Linux, U-Boot, busybox, dropbear,
OpenSSL, wpa_supplicant and others). The build lists them all in `ihcore-sources.txt`, with
their licences, checksums and links to the exact source code
([`sources.py`](system/board/ihc/sources.py)). The file is next to every release and as
`ihc/SOURCES.txt` on the stick. A release is only made if every source can be downloaded.

Nothing of the stock IHC application, its Java runtime or its boot loader is in this
repository.
