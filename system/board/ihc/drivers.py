#!/usr/bin/env python3
"""Make the Drivers folder of the USB stick from a kernel's module tree.

drivers.py <module tree> <linux-firmware or ''> <depmod> <product name> <Drivers folder>

The folder is the module tree in another order, so /init can mount it on
/lib/modules/<release>: the drivers sorted by what they are for, the index files of
depmod, the firmware files the drivers ask for (with their licences), and two text
files for people.
"""
import os
import re
import shutil
import subprocess
import sys
import tempfile

GROUPS = [  # first match wins
    ("wifi", "WiFi adapters (USB)", ("drivers/net/wireless/",)),
    ("serial", "USB to serial adapters", ("drivers/usb/serial/",)),
    ("network", "network functions", ("drivers/net/", "net/")),
    ("other", "file sharing (NFS), the controller's own USB port, helpers", ("",)),
]


def group(path):
    path = path.split("kernel/", 1)[-1]
    return next(g for g, _, prefixes in GROUPS if path.startswith(prefixes))


def modinfo(ko):
    """The .modinfo entries of a driver as (key, value) pairs."""
    with open(ko, "rb") as f:
        data = f.read()
    keys = rb"(?:description|firmware|depends|vermagic|alias)"
    return [(m[1].decode(), m[2].decode("latin-1")) for m in re.finditer(rb"(?<=\0)(" + keys + rb")=([^\0]*)(?=\0)", data)]


def usb_ids(aliases):
    out = set()
    for a in aliases:
        m = re.match(r"usb:v([0-9A-F]{4})p([0-9A-F]{4})", a)
        if m:
            out.add((m[1] + ":" + m[2]).lower())
    return out


def modules(tree, out, depmod):
    """Copy the drivers and index files; returns {name: (group, info)}."""
    release = os.path.basename(tree.rstrip("/"))
    stage_root = tempfile.mkdtemp(dir=os.path.dirname(out))
    stage = os.path.join(stage_root, "lib/modules", release)
    os.makedirs(stage)
    mods, place = {}, {}
    for d, _, files in sorted(os.walk(tree)):
        for f in sorted(files):
            if not f.endswith(".ko"):
                continue
            src = os.path.join(d, f)
            rel = os.path.relpath(src, tree)
            g = group(rel)
            os.makedirs(os.path.join(stage, g), exist_ok=True)
            dst = os.path.join(stage, g, f)
            if os.path.exists(dst):
                sys.exit("two drivers are called " + f)
            shutil.copyfile(src, dst)
            place[rel] = g + "/" + f
            mods[f[:-3].replace("-", "_")] = (g, modinfo(src))
    if not mods:
        sys.exit("no drivers in " + tree)
    for f in ("modules.builtin", "modules.builtin.modinfo", "ihc-build-id"):
        shutil.copyfile(os.path.join(tree, f), os.path.join(stage, f))
    with open(os.path.join(tree, "modules.order")) as f:
        order = [place[l] for l in f.read().split() if l in place]
    with open(os.path.join(stage, "modules.order"), "w") as f:
        f.write("".join(l + "\n" for l in order))
    r = subprocess.run([depmod, "-b", stage_root, release], capture_output=True, text=True)
    if r.returncode or r.stderr:
        sys.exit("depmod: " + r.stderr)
    shutil.rmtree(out, ignore_errors=True)
    os.rename(stage, out)
    shutil.rmtree(stage_root)
    return release, mods


def firmware(tree, src, out, mods):
    """Copy the firmware the drivers (built-in ones too) ask for, and its licences."""
    want = {v for _, info in mods.values() for k, v in info if k == "firmware"}
    with open(os.path.join(tree, "modules.builtin.modinfo"), "rb") as f:
        # built-in drivers: some have their firmware in the RAM file system
        want |= {m.decode() for m in re.findall(rb"\.firmware=([^\0]+)", f.read())}
    with open(os.path.join(src, "WHENCE"), encoding="utf-8", errors="replace") as f:
        sections = re.split(r"^-{20,}$", f.read(), flags=re.M)
    link, licences = {}, {}
    for s in sections:
        names = []
        for m in re.finditer(r'^(?:File|RawFile): *"?(.+?)"?$', s, re.M):
            names.append(m[1].replace("\\ ", " "))
        for m in re.finditer(r"^Link: *(.+?) -> (.+)$", s, re.M):
            name = m[1].replace("\\ ", " ")
            link[name] = os.path.normpath(os.path.join(os.path.dirname(name), m[2]))
            names.append(name)
        for n in names:
            licences.setdefault(n, set()).update(re.findall(r"\b(LICEN[CS]E\.[\w.-]*\w|GPL-\d)", s))
    done, missing = [], []
    for name in sorted(want):
        if "-sdio" in name:
            continue  # the controller has no SDIO slot for WiFi chips
        at = os.path.join(src, name)
        if not os.path.exists(at) and name in link:
            at = os.path.join(src, link[name])
        if not os.path.exists(at):
            missing.append(name)
            continue
        dst = os.path.join(out, "firmware", name)
        os.makedirs(os.path.dirname(dst), exist_ok=True)
        shutil.copyfile(at, dst)  # a link becomes a file: FAT has no links
        done.append(name)
        found = [l for l in licences.get(name, ()) | licences.get(link.get(name), set()) if os.path.exists(os.path.join(src, l))]
        if not found:
            sys.exit("no licence found for " + name)
        os.makedirs(os.path.join(out, "firmware/licences"), exist_ok=True)
        for l in found:
            shutil.copyfile(os.path.join(src, l), os.path.join(out, "firmware/licences", l + ("" if l.endswith(".txt") else ".txt")))
    return done, missing


README = """{name} - Drivers for Linux {release}
{line}

WHAT IS THIS?
  Drivers for devices you can plug into the controller's USB port, such as WiFi
  adapters. You do not have to do anything: when you plug a device in, the
  controller finds the right driver here and loads it. A driver that is not
  needed uses no memory.

  Each driver is a .ko file ("kernel object"), a piece of the Linux system that is
  only loaded when it is needed.

{folders}
  firmware   programs some devices need to work, with their licences
  modules.*  index: which driver is for which device. Needed, do not change.

  DEVICES.txt lists every supported USB device by its number.

WHERE DOES THE CONTROLLER LOOK?
  In the first Drivers folder that fits the running system:
    1. the SD card in the controller
    2. the USB stick
    3. the internal memory (only drivers you copied there on the Drivers page)

IMPORTANT
  A driver only fits the exact system it was made with. These belong to:
    Linux {release}, built {stamp}
  The controller checks this and ignores a folder from another version, so always
  copy the whole folder, never single files.

HOW ARE THEY MADE?
  They are part of Linux. The project's build translates them from the Linux
  source code together with the rest of the system.

MAKE MORE DRIVERS
  1. The driver is part of Linux (most are):
     - find its name, for example at https://linux-hardware.org or in the Linux
       source: CONFIG_USB_SERIAL_CH341
     - add one line to system/board/ihc/linux.fragment:
           CONFIG_USB_SERIAL_CH341=m
     - start the "Image" build on GitHub, or run system/build.sh
     The new driver is then in this folder, for you and everybody else.
  2. The driver comes from somewhere else (source code from a maker):
     - build it against this very kernel:
           system/build-driver.sh <folder with the source code>
     - open the Drivers page of the controller and choose the .ko file. It is
       tested first: a driver that stops the controller is gone after the restart.
  docs/drivers.md in the project explains both step by step, with an example.


THE DRIVERS
{table}
"""


def texts(out, release, mods, tree, name, missing):
    with open(os.path.join(out, "ihc-build-id")) as f:
        stamp = f.read().strip()
    table, devices = [], {}
    for g, what, _ in GROUPS:
        table.append("\n%s - %s" % (g, what))
        for m in sorted(mods):
            if mods[m][0] != g:
                continue
            info = mods[m][1]
            ids = usb_ids(v for k, v in info if k == "alias")
            for i in ids:
                devices.setdefault(i, []).append(m)
            text = next((v for k, v in info if k == "description"), "").strip()
            need = {v for k, v in info if k == "firmware"}
            table.append("  %-22s %s%s%s" % (m, text, " (%d devices)" % len(ids) if ids else "",
                                             " - NEEDS FIRMWARE THAT IS NOT INCLUDED" if need and need <= set(missing) else ""))
    with open(os.path.join(tree, "modules.builtin.modinfo"), "rb") as f:
        for m, a in re.findall(rb"([\w-]+)\.alias=(usb:[^\0]+)", f.read()):
            for i in usb_ids([a.decode()]):
                devices.setdefault(i, []).append(m.decode() + " (built in)")
    title = "%s - Drivers for Linux %s" % (name, release)
    readme = README.format(
        name=name, release=release, line="=" * len(title), stamp=stamp, table="\n".join(table),
        folders="\n".join("  %-10s %s" % (g, w) for g, w, _ in GROUPS))
    head = ("USB devices with a driver, by number (vendor:product).\n"
            "Windows shows the number in Device Manager: Details, Hardware Ids,\n"
            "USB\\VID_0BDA&PID_8812 is 0bda:8812. Linux shows it with \"lsusb\".\n\n")
    lines = ["%s  %s" % (i, ", ".join(sorted(set(devices[i])))) for i in sorted(devices)]
    for f, text in (("README.txt", readme), ("DEVICES.txt", head + "\n".join(lines) + "\n")):
        with open(os.path.join(out, f), "w", encoding="utf-8", newline="\r\n") as fh:
            fh.write(text)
    return len(devices)


def main():
    tree, fw, depmod, name, out = sys.argv[1:]
    out = os.path.abspath(out)
    os.makedirs(os.path.dirname(out), exist_ok=True)
    release, mods = modules(tree, out, depmod)
    done, missing = firmware(tree, fw, out, mods) if fw else ([], [])
    n = texts(out, release, mods, tree, name, missing)
    size = sum(os.path.getsize(os.path.join(d, f)) for d, _, fs in os.walk(out) for f in fs)
    print("Drivers: %d drivers, %d firmware files, %d USB devices, %.1f MB -> %s" % (len(mods), len(done), n, size / 1e6, out))
    if missing:
        print("Drivers: not in linux-firmware: " + " ".join(missing))


main()
