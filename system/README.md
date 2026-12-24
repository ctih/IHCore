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
| [`build-driver.sh`](build-driver.sh) | builds a driver that is not part of Linux, see [`docs/drivers.md`](../docs/drivers.md) |
| `tools/` | `regdump` and `pinwatch`: read-only looks at the chip's registers and pins |
| [`BOARD.md`](BOARD.md) | the hardware, the stock boot chain and the flash layout |

## Build

GitHub builds it: Actions → Image → Run workflow. Or on your own Linux computer (or WSL2):

```sh
# your SSH public key, or nobody can log in with SSH (the file is ignored by git)
cp ~/.ssh/id_ed25519.pub system/board/ihc/authorized_keys

system/build.sh ~/ihcore-build
```

[`build.sh`](build.sh) fetches Buildroot, the sources and
[linux-firmware](https://git.kernel.org/pub/scm/linux/kernel/git/firmware/linux-firmware.git)
(for extra WiFi and network adapters; the build picks only the files its drivers ask for),
checks their checksums and builds everything. After a change, run it again: only what
changed is built.

| Result in `~/ihcore-build/out/images/` | What |
|---|---|
| `ihcore.img.xz` | the whole USB stick, for a stick of 1 GB or more |
| `stick-chain/` | the files that start the controller, for the stick's first partition |
| `Drivers/` | the same place: optional drivers, loaded when a device is plugged in |
| `update/` | the files of the update, if `IHC_VERSION` was set: see [`docs/updates.md`](../docs/updates.md) |

[`image.sh`](image.sh) makes the stick's file and needs Go 1.25 for `ihcd`. After a change to
`ihcd` alone, run only that: it takes less than a minute.

Drivers only fit the kernel they were built with. `ihc-drivers` compares the build stamp and
ignores the folder when it differs, so copy both after every build.

## USB stick

Write `ihcore.img.xz` with [Raspberry Pi Imager](https://www.raspberrypi.com/software/)
(*Use custom*, no need to unpack; answer *No* to its question about settings). It works on
Windows, Mac and Linux, erases the stick and checks what it wrote. If Windows then offers to
format a disk, click *Cancel*: that is the part of the stick only the controller can read.

The stick is ready after writing. It has two partitions:

- FAT, label `IHC-BOOT`, the first partition: `stick-chain/` and `Drivers/`. Your own
  `.vis` projects can go here too. An empty file `ihcd.off` keeps ihcd from starting
- ext4, label `IHC-DATA`: the data area, mounted at `/mnt/fsuser-1`. It holds `ihc/ihcd` and
  `utcs/controller/storage` (project and settings) in the same places as the stock system

A larger stick is only partly used, which is enough for normal use. *Use the whole stick* in
the first-start guide or under System adds the rest while the controller runs; nothing is lost.
[`test-grow.sh`](test-grow.sh) tests that on simulated sticks.

Without the stick the controller starts its stock system again. Nothing in its internal
flash changes until the installer is used.

Once it runs: web page and SSH on `10.18.93.2` over the USB cable, or on the address the
router gives it. The red LED is solid when the system is up; ihcd then takes over the LEDs.
