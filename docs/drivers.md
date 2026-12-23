# Drivers

The controller needs a driver for every device you plug in, for example a USB WiFi adapter.
The common ones are part of the system. The others are in the folder **`Drivers`** on the USB
stick, sorted into `wifi`, `network`, `serial` and `other`. A driver is a file ending in `.ko`
("kernel object").

You normally do nothing: when a device is plugged in, its driver is found and loaded by itself.
`Drivers/DEVICES.txt` lists every driver with the devices it supports. The web page shows them
under **Drivers → Driver library**.

## Where the controller looks

It uses the first `Drivers` folder that fits the running system:

1. the SD card,
2. the USB stick,
3. internal memory, with only the drivers you copied there.

**A driver only fits the exact system it was built with.** The file `ihc-build-id` in the folder
names that system; a folder of another version is ignored. So always replace the whole folder,
never mix two of them.

**After an installation to internal memory** the drivers are still on the SD card or the USB stick:

- With an SD card, the installer copies the whole folder there, and the stick is not needed.
- Without one, leave the stick plugged in. The controller starts from internal memory and uses
  the stick for its drivers, and as the spare system if a start fails three times.
- Or press **Copy to internal memory** next to the drivers you need. That includes everything the
  driver depends on. The copy on the stick or SD card stays.

## Adding a driver

You need a Linux computer (or WSL2 on Windows), or let GitHub build it in your own copy of this
repository.

### 1. The driver is part of Linux

Most are. Search for the device's USB number (such as `9710:7840`, from `lsusb`) or its chip
together with "linux driver"; the page tells you the option's name, such as
`CONFIG_USB_SERIAL_MOS7840`.

1. Add one line to [`system/board/ihc/linux.fragment`](../system/board/ihc/linux.fragment).
   `=m` means: as a file in the `Drivers` folder.

   ```
   CONFIG_USB_SERIAL_MOS7840=m
   ```

2. Build, as described in [`system/README.md`](../system/README.md).

The new driver is in the `Drivers` folder of the result, in the right place, with its firmware if
it needs any, and listed in `DEVICES.txt`. If it is not there, the option depends on another one:
the kernel's `Kconfig` file next to the driver says which.

### 2. The driver comes from somewhere else

For a driver with its own source code, made for a Linux version near 6.18:

1. Build the system once with `system/build.sh ~/ihcore-build`, from the same version of this
   repository as your controller runs.
2. Build the driver against it:

   ```sh
   system/build-driver.sh ~/my-driver ~/ihcore-build
   ```

3. On the controller's **Drivers** page choose the `.ko` file. It is tested first. If the test is
   good, **Keep driver** installs it. If a driver ever crashes the controller, it is not loaded
   again at the next start.

A complete example, to try the way: a folder with these two files.

`hello_ihc.c`

```c
#include <linux/module.h>

static int __init hello_init(void)
{
	pr_info("hello_ihc: loaded\n");
	return 0;
}

static void __exit hello_exit(void)
{
	pr_info("hello_ihc: removed\n");
}

module_init(hello_init);
module_exit(hello_exit);
MODULE_DESCRIPTION("Example driver");
MODULE_LICENSE("GPL");
```

`Makefile`

```make
obj-m := hello_ihc.o
```

`build-driver.sh` then ends with a line like `hello_ihc.ko: 6.18.69 mod_unload ARMv4 p2v8`. That
is the kernel the driver was built for.

Drivers for the old Linux 2.6.38 of the stock system do not work here, and the other way round.