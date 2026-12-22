# AT91 kernel-module build recipe (fallback, no LK source)

Goal: produce a loadable kernel module (`.ko`) — a new USB/network dongle driver,
or a rebuilt `8188eu.ko` — that the **LK IHC Visual Controller V3** will `insmod`
without rebooting into stock, **without** having LK's exact kernel source yet.

This is the "guess the missing pieces from the already-built `.ko`" plan, carried
through to a real build. It needs a **Linux host** — kernel modules cannot be
built on Windows. See [Host setup](#0-host-setup-wsl2).

---

## ✅ VALIDATED 2026-12-18 — this works, 123/123 CRC match

Executed end-to-end in WSL2 (Ubuntu 26.04). Result: **every one of the 123
recovered symbols' CRCs matches the box**, and a test module's vermagic is
byte-identical (`2.6.38.8 preempt mod_unload modversions ARMv5`). Candidate A
(vanilla 2.6.38.8) is the correct base. The exact working steps:

1. **Toolchain:** kernel.org crosstool **gcc-4.6.3 nolibc arm-unknown-linux-gnueabi**
   (`pub/tools/crosstool/files/bin/x86_64/4.6.3/x86_64-gcc-4.6.3-nolibc_arm-unknown-linux-gnueabi.tar.bz2`),
   extracted to `/opt/xtool`. `CROSS_COMPILE=arm-unknown-linux-gnueabi-`, `ARCH=arm`.
   (Trusted HTTPS source; CodeSourcery hunt unnecessary — CRCs are compiler-independent.)
2. **Kernel:** vanilla `linux-2.6.38.8.tar.bz2` from kernel.org. `kernelrelease` = `2.6.38.8` ✓.
3. **Config:** use `at91-match.config` (saved here — already LF, already has the fixes).
   If regenerating from `recovered-2.6.38.8.config`: **strip CR first** (`tr -d '\r'`) —
   the recovered file arrived CRLF. Then `cp` to `.config`, `yes "" | make ARCH=arm oldconfig`.
4. **Two source patches are required:**
   - `kernel/timeconst.pl`: `sed -i 's/defined(@val)/@val/'` — modern Perl removed `defined(@array)`.
   - `net/wireless/Kconfig`: add `default y` under both `config WIRELESS_EXT` and
     `config WEXT_PRIV`. **This is the key ABI fix.** The box pulled these in via the
     out-of-tree rtl8188eu driver's `select`s; vanilla drops them, which changes
     `struct net_device` and shifts the CRCs of **all 30 networking symbols** (sk_buff +
     netdev + wireless). Forcing them on → 0 mismatches.
5. **Build:** `make -j12 ARCH=arm CROSS_COMPILE=arm-unknown-linux-gnueabi- vmlinux`.
   - `Module.symvers` (4152 symbols) is generated during MODPOST, **before** the final link.
   - The final `vmlinux` link fails with `ld: no machine record defined` — **harmless**,
     Module.symvers already exists. (Only matters if you need a bootable vmlinux, which we don't.)
6. **Modules:** `make -C <tree> M=<dir> modules` → `.ko` with correct vermagic + matching CRCs.

Not yet done: on-box `insmod` smoke test (the only remaining real-world confirmation).

## Why this is an experiment, not a sure thing

The box kernel has **`CONFIG_MODVERSIONS=y`**. A module loads only if **both**:

1. **vermagic matches exactly** — the box reports:
   ```
   2.6.38.8 preempt mod_unload modversions ARMv5
   ```
   If our module's vermagic differs by even one token (e.g. `2.6.38` vs
   `2.6.38.8`, or a stray `LOCALVERSION`), the kernel refuses it outright.

2. **Every symbol the module imports has a matching CRC.** The kernel compares
   each imported symbol's CRC against its own in-kernel `Module.symvers` CRC. A
   mismatch → `disagrees about version of symbol X` → load refused.

So to build a loadable module we must reproduce the box kernel's **symbol CRCs**
and its **vermagic**. Two facts make this feasible:

- **Symbol CRCs come from `genksyms` parsing the C type graph of exported
  symbols — they depend on the kernel *source* and the `.config`, NOT on the
  compiler version.** So the compiler only has to be *old enough to build
  2.6.38* (modern GCC can't). It does **not** have to be byte-identical to LK's.
- We don't need **all** 123 recovered CRCs to match. To build one specific
  driver, only the symbols **that driver imports** have to match. A partial CRC
  match can be entirely sufficient.

The one genuine unknown is **which 2.6.38 source tree LK started from**. We solve
that by building a few candidate trees and diffing CRCs against the 123 we
already recovered. The tree whose CRCs match is our base.

---

## What we already have (3 of the 4 inputs)

| Input | Status | File |
|---|---|---|
| Toolchain identity | ✅ known | Sourcery G++ Lite **2008q3-72**, gcc **4.3.2**, `arm-none-linux-gnueabi-` (from the `.ko` `.comment`) |
| Kernel `.config` | ✅ recovered from box `/proc/config.gz` | [`recovered-2.6.38.8.config`](recovered-2.6.38.8.config) (1632 lines) |
| Reference symbol CRCs | ✅ 123 symbols extracted from `8188eu.ko` `__versions` | [`partial.symvers`](partial.symvers) |
| Exact kernel source tree | ❌ the unknown we're solving for | — |

`koinfo.go` (the ELF/`.ko` analyzer that produced `partial.symvers`) is kept here
too for re-running against any future `.ko`.

---

## 0. Host setup (WSL2)

On the Windows machine, use WSL2 Ubuntu (a Linux VM or cloud box works equally):

```bash
wsl --install -d Ubuntu          # in PowerShell, if WSL isn't installed yet
```

Inside Ubuntu:

```bash
sudo dpkg --add-architecture i386           # the 2008 toolchain is 32-bit x86
sudo apt update
sudo apt install -y build-essential git bc libncurses-dev \
    libc6:i386 libstdc++6:i386 zlib1g:i386 \
    gcc-multilib u-boot-tools wget
```

> The CodeSourcery 2008q3 binaries are 32-bit i686 ELF. Without the `:i386`
> libraries they fail with `No such file or directory` on an otherwise-present
> binary — that error means missing 32-bit loader/libs, not a missing file.

---

## 1. Get the period toolchain

We need an ARM GNU/Linux cross-compiler old enough to build 2.6.38. The exact one
LK used is **Sourcery G++ Lite 2008q3-72** (`arm-2008q3-72-arm-none-linux-gnueabi`).
CodeSourcery was absorbed by Mentor/Siemens and the original download page is gone;
retrieve the tarball from the Internet Archive Wayback copy of the CodeSourcery /
Sourcery download portal, then verify its published MD5 before use.

```bash
mkdir -p ~/x-tools && cd ~/x-tools
# fetch arm-2008q3-72-arm-none-linux-gnueabi-i686-pc-linux-gnu.tar.bz2
#   (Wayback Machine snapshot of the CodeSourcery ARM GNU/Linux download page)
# verify md5sum against the value published on that page, THEN:
tar xjf arm-2008q3-72-arm-none-linux-gnueabi-i686-pc-linux-gnu.tar.bz2
export PATH=$HOME/x-tools/arm-2008q3/bin:$PATH
export CROSS_COMPILE=arm-none-linux-gnueabi-
arm-none-linux-gnueabi-gcc --version   # expect gcc 4.3.2
```

**If the exact 2008q3-72 is unobtainable:** any Sourcery G++ Lite in the
**2009q1–2010q1** range (gcc 4.3.x / 4.4.x) will build 2.6.38 and — because CRCs
are compiler-independent — should still produce matching CRCs. Acme's own ARM9
toolchain (linked from `acmesystems.it/arm9_toolchain`, used with Ubuntu 11.10 in
their guide) is another known-good builder for the FoxG20 tree. Treat compiler
choice as "old enough to compile", not "ABI-critical". Keep the toolchain tarball
in its own directory; do not run anything from inside the kernel source tree.

---

## 2. Get candidate kernel source trees

The box is **2.6.38.8** on an **AT91SAM9G20** (board codename `klk-firefox`, LK's
own board file). Build these candidates in order and diff CRCs (step 5):

**Candidate A — vanilla 2.6.38.8 + AT91 (closest version string):**
```bash
cd ~ && wget https://mirrors.edge.kernel.org/pub/linux/kernel/v2.6/linux-2.6.38.8.tar.bz2
tar xjf linux-2.6.38.8.tar.bz2 && mv linux-2.6.38.8 k-vanilla
```
This gives the exact `2.6.38.8` version string, which matters for vermagic.

**Candidate B — Acme FoxG20 2.6.38 (same SoC, real board patches):**
```bash
# zip without history (fastest):
wget https://github.com/tanzilli/foxg20-linux-2.6.38/archive/acme-2.6.38.zip
unzip acme-2.6.38.zip && mv foxg20-linux-2.6.38-acme-2.6.38 k-foxg20
# ...or full history:
#   git clone git://github.com/tanzilli/foxg20-linux-2.6.38.git k-foxg20
#   cd k-foxg20 && git checkout acme-2.6.38
```
Per Acme's own guide (`acmesystems.it/www/compile_linux_2_6_38/`), its flow is
`make foxg20_defconfig` → `make -j8` → produces a **`uImage`** (needs `mkimage`
from `u-boot-tools`), and `make modules` copies into a `./foxg20-modules`
subdir. The tree's top Makefile typically hardcodes `ARCH=arm` and
`CROSS_COMPILE`, so you may not need to pass them — but passing them explicitly
(as below) is harmless and keeps the candidates uniform.

> **Version-string caveat (vermagic):** this branch is plain **2.6.38**, so its
> modules get vermagic `2.6.38 …`, which the box (`2.6.38.8`) will **reject**. If
> candidate B wins on CRCs, bump it to `.8` before the real build: set
> `EXTRAVERSION = .8` in the top-level `Makefile` (or `SUBLEVEL`/`EXTRAVERSION`
> to yield `2.6.38.8`), then rebuild. Candidate A (vanilla 2.6.38.8) already has
> the correct string, which is why it's tried first.

**Candidate C — AT91 maintainer tree for 2.6.38:** `github.com/at91linux/linux-2.6-at91`
(the AT91 `for-2.6.38` branch) if A and B both miss.

> Treat each downloaded/cloned tree as untrusted: keep it in its own directory,
> build with explicit `ARCH`/`CROSS_COMPILE`, never run its scripts as root.

---

## 3. Apply the recovered `.config`

For **each** candidate tree, drop in the config recovered from the box — CRCs
depend on it:

```bash
cd ~/k-vanilla        # (repeat per candidate)
cp ~/IHCore/docs/kernel-abi/recovered-2.6.38.8.config .config
make ARCH=arm CROSS_COMPILE=arm-none-linux-gnueabi- oldconfig   # accept defaults
```

**Critical vermagic guards** — confirm in `.config` (the recovered one already
has these; re-verify after `oldconfig`):
```
CONFIG_MODVERSIONS=y
CONFIG_MODULE_UNLOAD=y
CONFIG_PREEMPT=y
CONFIG_LOCALVERSION=""
# CONFIG_LOCALVERSION_AUTO is not set
```
A non-empty `LOCALVERSION` or `LOCALVERSION_AUTO=y` appends to the version string
and breaks the vermagic match. This is the #1 cause of "module won't load".

---

## 4. Build and generate `Module.symvers`

`Module.symvers` CRCs for in-kernel exported symbols are only populated once the
objects are actually compiled, so build `vmlinux` (full module build not needed
just to compare CRCs):

```bash
make -j$(nproc) ARCH=arm CROSS_COMPILE=arm-none-linux-gnueabi- vmlinux
ls -l Module.symvers        # should now be populated with 0x<crc> lines
head Module.symvers
```

---

## 5. Diff CRCs against the recovered reference

Compare this tree's generated CRCs to our 123 recovered symbols. Both files use
the same 4-column format: `0x<crc>\t<symbol>\t<module>\t<export>`.

```bash
cat > ~/crc-compare.sh <<'EOF'
#!/bin/sh
# usage: crc-compare.sh <generated Module.symvers> <partial.symvers>
GEN="$1"; REF="$2"
awk 'NR==FNR{crc[$2]=$1; next}
     { tot++
       if (!($2 in crc))      { miss++;  printf "MISSING  %s\n", $2 }
       else if (crc[$2]==$1)  { match++ }
       else { mism++; printf "MISMATCH %s  ref=%s gen=%s\n", $2, $1, crc[$2] } }
     END { printf "\n%d/%d match, %d mismatch, %d missing\n", match, tot, mism, miss }' \
     "$GEN" "$REF"
EOF
chmod +x ~/crc-compare.sh
~/crc-compare.sh ~/k-vanilla/Module.symvers ~/IHCore/docs/kernel-abi/partial.symvers
```

**Decision rule:**

| Result | Meaning | Action |
|---|---|---|
| ~all 123 match | This tree + `.config` reproduces LK's ABI | ✅ use it as the base |
| Partial match | Close tree; some structs differ | Check whether your *target driver's* imports are all in the matching set — if so, proceed |
| Few/none match | Wrong base tree | Try the next candidate (B, then C) |

Run it against each candidate; keep the best. You are **not** required to hit
123/123 — only the symbols your intended driver imports must match.

---

## 6. Smoke-test on the box (cheapest real proof)

Before anything fancy, prove the vermagic path end-to-end with a trivial module:

```bash
mkdir ~/hello && cd ~/hello
cat > hello.c <<'EOF'
#include <linux/module.h>
#include <linux/kernel.h>
static int __init h(void){ printk(KERN_INFO "ihc hello\n"); return 0; }
static void __exit b(void){ printk(KERN_INFO "ihc bye\n"); }
module_init(h); module_exit(b);
MODULE_LICENSE("GPL");
EOF
cat > Makefile <<'EOF'
obj-m := hello.o
EOF
make -C ~/k-vanilla M=$PWD ARCH=arm CROSS_COMPILE=arm-none-linux-gnueabi- modules
arm-none-linux-gnueabi-objdump -s -j .modinfo hello.ko | strings | grep vermagic
```
`vermagic` must read **exactly** `2.6.38.8 preempt mod_unload modversions ARMv5`.
Then copy to the box and load it (same SSH + BOM-safe transfer discipline as the
firmware deploy — see project notes; `insmod` a `.ko`, no `tail -c +4` needed for
`scp`, only for the BOM-prepending `deploy.ps1` path):

```bash
scp hello.ko lk@<box>:/tmp/
ssh lk@<box> 'insmod /tmp/hello.ko && dmesg | tail -2 && rmmod hello'
```
If it loads and prints `ihc hello`, vermagic is proven. `hello` imports almost no
versioned symbols, so this validates the version string, not the CRCs — that's
what step 7 is for.

---

## 7. Definitive test: rebuild `8188eu.ko` and compare

The decisive check (and the original idea — "build the exact same driver and
compare"). We know the box module exactly: Realtek **rtl8188eu v4.1.4_6773.20130222**,
`srcversion=87F4E8B081AA3EFF4D9441E`, md5 `312556f0254c0e5ef456a950a32b3bad`.

1. Get the matching Realtek `rtl8188eu` v4.1.4_6773 source.
2. Build it against the winning candidate tree (`make -C <tree> M=$PWD modules`).
3. Compare to the box's `8188eu.ko`:
   - Run `koinfo.go` (kept here) on the **rebuilt** `.ko` to dump its `__versions`,
     and diff those CRCs against `partial.symvers` — they should be identical.
   - Compare `srcversion` (`modinfo`) — should match `87F4E8B0…`.
   - Compare section sizes / overall size.

If the rebuilt module's imported-symbol CRCs equal the box module's, the toolchain
→ source → config → build pipeline is **proven ABI-compatible**, and any new
dongle driver built the same way will load.

---

## Success criteria (summary)

- [ ] Hello module loads on the box (vermagic proven) — step 6
- [ ] A candidate tree reproduces the CRCs of the symbols the target driver needs — step 5
- [ ] (Gold standard) rebuilt `8188eu.ko` CRCs == recovered `partial.symvers` — step 7

Once any target driver clears steps 5–6 for *its* imported symbols, it can be
deployed to the box.

## ✅ Building extra modules (worked example: Lenovo USB Ethernet) — VALIDATED 2026-12-18

Built `usbnet.ko` + `cdc_ether.ko` and ran a **Lenovo `17ef:720c` (Realtek RTL8153)**
USB Ethernet dongle on the box: DHCP lease `192.168.1.197`, ping 8.8.8.8 **0% loss**.

Key hardware finding: the RTL8153 is dual-mode. On the box's OHCI (USB 1.1 full-speed)
it enumerates in its **CDC-ECM** configuration (interface class 02/sub 06 + 0a), *not*
Realtek's vendor class FF — so the **mainline `cdc_ether` + `usbnet`** drivers handle it;
**no out-of-tree `r8152` needed.** Check `/sys/bus/usb/devices/*/bInterfaceClass` before
assuming a driver: class 02/0a → cdc_ether/cdc_ncm; class FF → vendor driver.

Procedure for any extra module:
1. Enable it in `.config` (`./scripts/config --module USB_USBNET --module USB_NET_CDCETHER`,
   keep deps like `MII` as the box has them — `=y`), then `yes "" | make ARCH=arm oldconfig`.
2. **Regenerate the full `Module.symvers` immediately before building** (this is the critical
   gotcha): `rm -f Module.symvers && make -j12 ARCH=arm CROSS_COMPILE=… vmlinux`. The link
   fails (`no machine record`) but `Module.symvers` is written from `vmlinux.o` first, with
   all built-in exports (`module_layout`, `usb_*`, …).
3. **Build the module as an EXTERNAL module** right after, with no in-tree `make modules` in
   between: copy the .c into a dir with `obj-m += usbnet.o cdc_ether.o`, then
   `make -C <tree> M=<dir> modules`. The `M=` build only *reads* `Module.symvers` (`-i`),
   so it stamps `__versions` correctly.

   **Why the detours fail:** because the final `vmlinux` ELF never exists, any in-tree
   `make <path>.ko` or `make modules` re-runs modpost which rebuilds `Module.symvers` from
   `$(wildcard vmlinux)` — missing → it **drops all vmlinux symbols**, so modules get an
   empty `__versions` and insmod fails with `no symbol version for module_layout`. Always
   do step 2 → step 3 back-to-back. Verify with `strings mod.ko | grep -c module_layout` (=1).
4. Deploy + load (box PATH needs `/sbin`): `insmod usbnet.ko; insmod cdc_ether.ko` →
   new `ethN`; `udhcpc -i ethN` for an address.

Saved here: `usbnet.ko`, `cdc_ether.ko` (ready to deploy).

## ✅ WiFi driver replacement (lwfinger rtl8188eu) — VALIDATED 2026-12-20

The stock `8188eu.ko` (Realtek vendor v4.1.4_6773.20130222) wedges on any WiFi
re-association. It was replaced with the community-maintained driver for the same chip,
built as an **external module** against the vanilla tree:

| | |
|---|---|
| Source | <https://github.com/lwfinger/rtl8188eu> @ `f5d1c8df2e2d8b217ea0113bf2cf3e37df8cb716` (2023-07-29, "rtl8188eu: Fix shadow copy of dev_addr") |
| Tree | `~/ihc-kbuild/k-vanilla` (2.6.38.8 + recovered `.config`, full `Module.symvers` regenerated per step 2 above) |
| Toolchain | `/opt/xtool/gcc-4.6.3-nolibc/arm-unknown-linux-gnueabi/bin` (gcc 4.6.3) |
| Result | `8188eu.ko`, 959 008 bytes, md5 `732d336497707b0183de1ee627ac958c`, `srcversion=09776CF399953E4B18320DE` |

```sh
git clone https://github.com/lwfinger/rtl8188eu ~/ihc-kbuild/rtl8188eu-lwf
cd ~/ihc-kbuild/rtl8188eu-lwf && git checkout f5d1c8df2e2d8b217ea0113bf2cf3e37df8cb716
export PATH=/opt/xtool/gcc-4.6.3-nolibc/arm-unknown-linux-gnueabi/bin:$PATH
make ARCH=arm CROSS_COMPILE=arm-unknown-linux-gnueabi- \
     -C ~/ihc-kbuild/k-vanilla M=$PWD modules
```

It compiled clean on the first try (only C90 style warnings). Checks before deploying:
vermagic `2.6.38.8 preempt mod_unload modversions ARMv5` (exact), and all 123 imported
symbols present with matching CRCs in `Module.symvers` (no modpost warnings).

On the box it was hot-swapped once for testing, then survived three kill/restart
re-association cycles with `wpa_supplicant` staying in "S" — no "D"-state wedge — and
it auto-loads at boot via udev. The built `.ko` is saved here as `8188eu.ko` and
deployed with [`deploy/install-wifi-driver.sh`](../../deploy/install-wifi-driver.sh)
(see [`deploy/MANIFEST.md`](../../deploy/MANIFEST.md)). A rebuild may not be
byte-identical; the installer accepts one with `--force` only if vermagic and
srcversion still match.

### ✅ ihc patch (live per-AP signal, own version) — VALIDATED 2026-12-20

With several access points on one SSID the box often joined a far one (−80 dBm while
another AP was at −35). Cause: the driver reported a frozen or bogus signal for every
AP it was not connected to, so `wpa_supplicant` (which ranks APs by scan signal)
picked effectively at random. [`rtl8188eu-ihc.patch`](rtl8188eu-ihc.patch) fixes it —
see its header for the four changes: sample averaging restored in `update_network()`,
the 8188E PHY-status struct corrected to two AGC paths (every CCK beacon decoded as
"+20 dBm" before), scans report averaged dBm (`IW_QUAL_DBM`), and an own version
string `v4.1.4_6773.20130222-lwf.f5d1c8d.ihc2`.

| | |
|---|---|
| Source | lwfinger @ `f5d1c8df…` (as above) + `rtl8188eu-ihc.patch` |
| Result | `8188eu.ko`, 959 382 bytes, md5 `065240941eebc782c883e37307322bea`, `srcversion=417B9464A5FA4537C905632` |

```sh
cp -a ~/ihc-kbuild/rtl8188eu-lwf ~/ihc-kbuild/rtl8188eu-ihc
cd ~/ihc-kbuild/rtl8188eu-ihc && patch -p1 < /path/to/IHCore/docs/kernel-abi/rtl8188eu-ihc.patch
export PATH=/opt/xtool/gcc-4.6.3-nolibc/arm-unknown-linux-gnueabi/bin:$PATH
make ARCH=arm CROSS_COMPILE=arm-unknown-linux-gnueabi- \
     -C ~/ihc-kbuild/k-vanilla M=$PWD modules
```

On the box, `iwlist wlan0 scanning` now shows every AP's real level (−35 / −42 /
−82 dBm for the three APs of the test network) and after a reboot the box joined the
−34 dBm AP. Reconnects (ihcd bounces the interface and restarts `wpa_supplicant`)
land on the strongest AP in ~3 s; ihcd's roaming uses that (see `internal/app/roam.go`).
Steering to a *chosen* BSSID (`bssid=` pin or `REASSOCIATE` in place) proved
unreliable with this driver and wpa_supplicant 0.6.9 (4-way-handshake timeouts,
deauth reason 15), so the firmware doesn't offer it. `8188eu.ko` in this directory
is this build.

## Caveats

- **Windows cannot build this.** WSL2 / Linux VM / cloud Linux host required.
- USB host on the box is **OHCI only (USB 1.1)** — a new dongle must be a USB 1.1
  low/full-speed device or a hub-tolerant design; no EHCI/USB 2.0 high-speed.
- `CONFIG_MODULE_FORCE_LOAD` is **not** set on the box, so `insmod -f` to bypass a
  vermagic/CRC mismatch is unavailable — the match must be real.
- If none of A/B/C reproduces the CRCs, that is itself the signal that LK's tree
  diverges enough to require the real source — fall back to the GPLv2 source
  request to LK.
