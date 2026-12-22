# system/ — Linux 6.18 for the controller

A Buildroot external tree that replaces the stock Linux 2.6.38: Linux 6.18 LTS, mainline
U-Boot 2026.01 and a small root file system that runs from RAM. `ihcd` (the program in the
rest of this repository) runs on it unchanged.

| Path | What |
|---|---|
| `configs/ihc_defconfig` | the Buildroot configuration |
| `board/ihc/at91-ihc-firefox.dts` | device tree |
| `board/ihc/linux.fragment`, `busybox.fragment` | kernel and busybox settings |
| `board/ihc/uboot/` | the U-Boot board port; `external.mk` copies it into the U-Boot source |
| `board/ihc/overlay/` | `/init` and the helper programs (`ihc-ihcd`, `ihc-stock`, `ihc-switch`, `ihc-java`) |
| `tools/` | `regdump` and `pinwatch`: read-only looks at the chip's registers and pins |
| [`BOARD.md`](BOARD.md) | the hardware, the stock boot chain and the flash layout |

## Build

On Linux (or WSL2), with Buildroot **2026.02.3**:

```sh
# your SSH public key, or nobody can log in with SSH (the file is ignored by git)
cp ~/.ssh/id_ed25519.pub system/board/ihc/authorized_keys

make -C <buildroot> O=<output> BR2_EXTERNAL=<this repository>/system ihc_defconfig
make -C <buildroot> O=<output> BR2_EXTERNAL=<this repository>/system all
```

Firmware files for extra WiFi and network dongles are optional: unpack
[linux-firmware](https://git.kernel.org/pub/scm/linux/kernel/git/firmware/linux-firmware.git)
into `fw-src/linux-firmware-<version>` next to `<output>`, and the build picks only the
files its drivers ask for.

| Result in `<output>/images/` | Goes to |
|---|---|
| `stick-chain/` | the root of the USB stick's first partition (FAT, `/dev/sda1`) |
| `sd/ihc-modules/`, `sd/ihc-firmware/` | the root of the SD card: optional drivers, loaded when a device is plugged in |

Drivers on the SD card only fit the kernel they were built with. `/init` compares the
build stamp and ignores them when it differs, so copy both after every kernel build.

## USB stick

- partition 1, FAT: `stick-chain/`, plus an empty file `ihcd.start` to start ihcd by itself
- partition 7, ext4: the data area, mounted at `/mnt/fsuser-1`. It holds `ihc/ihcd` and
  `utcs/controller/storage` (project and settings) in the same places as the stock system

Without the stick the controller starts its stock system again. Nothing in its internal
flash changes until the installer is used.

Once it runs: web page and SSH on `10.18.93.2` over the USB cable, or on the address the
router gives it. The red LED is solid when the system is up; ihcd then takes over the LEDs.
