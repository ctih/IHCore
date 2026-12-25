#!/usr/bin/env python3
"""Write the list of the programs in the image: where their source code is, and their licences.

  sources.py <legal-info folder> <product name> <version> <Go folder> <file>
  sources.py check <file>       is every source still there, at one address at least?

Buildroot collects the facts (`make legal-info`), so the list always fits the build. The
licences ask for it: whoever gets the programs must also get their source code. Links are
enough only as long as they work, so each program has two, and GitHub tries them for a
release.
"""
import csv, hashlib, os, re, subprocess, sys
from concurrent.futures import ThreadPoolExecutor

HERE = os.path.dirname(os.path.abspath(__file__))
REPO = os.path.dirname(os.path.dirname(os.path.dirname(HERE)))
# Buildroot keeps a copy of every source it has used, but only of its own Linux versions.
MIRROR = "https://sources.buildroot.net/"
KERNEL = ("https://cdn.kernel.org/pub/linux/kernel/", "https://mirrors.edge.kernel.org/pub/linux/kernel/")
NAMES = {"gcc-final": "gcc (its runtime library)", "linux": "Linux", "uboot": "U-Boot",
         "libopenssl": "OpenSSL", "libzlib": "zlib"}
BAR = "=" * 78

HEAD = """{title}
{line}

{name}'s own code is free software under the GNU General Public License, version 3
or later. It comes without any warranty. The source code of this version, with the
scripts that build everything:

  {repo}

The programs below come from other projects and are in the same image. Each has its
own licence. "Source" is the exact file it was built from: two addresses with the
same file, and its SHA-256 checksum. "Changes" are patches applied to it:

  {name}      in system/board/ihc/patches at the address above
  Buildroot   in the folder package or linux of Buildroot, the tool that builds the
              Linux system:
              {buildroot}
              sha256 {buildroot_sha}

The settings they were built with are in system/configs and system/board/ihc at the
address above. If none of the addresses works any more, open an issue there and you
get the file.

The firmware files for WiFi and network adapters are not open source. They and their
licences are in Drivers/firmware.
"""


def sha(path):
    h = hashlib.sha256()
    with open(path, "rb") as f:
        for b in iter(lambda: f.read(1 << 20), b""):
            h.update(b)
    return h.hexdigest()


def write(legal, name, version, goroot, out):
    build = open(os.path.join(REPO, "system", "build.sh")).read()
    br, br_sha = (re.search(rf"^{k}=(\S+)$", build, re.M).group(1) for k in ("BR", "BR_SHA"))
    tag = f"v{version}" if re.fullmatch(r"\d+\.\d+\.\d+(-beta\.\d+)?", version) else "main"
    title = f"{name} {version} - source code and licences"
    text = [HEAD.format(title=title, line="=" * len(title), name=name, buildroot_sha=br_sha,
                        repo=f"https://github.com/ctih/{name}/tree/{tag}",
                        buildroot=f"https://buildroot.org/downloads/buildroot-{br}.tar.xz")]
    texts, seen = [], {}    # licence texts; the same text is printed once

    def licence(who, label, body):
        body = body.decode("utf-8", "replace").replace("\r", "").replace("\f", "").strip("\n")
        key = re.sub(r"\s+", " ", body)
        if key not in seen:
            seen[key] = len(texts)
            texts.append((body, []))
        texts[seen[key]][1].append(f"{who} ({label})" if label else who)

    licence(name, "", open(os.path.join(REPO, "LICENSE"), "rb").read())
    with open(os.path.join(legal, "manifest.csv"), newline="") as f:
        rows = [r for r in csv.DictReader(f) if r["SOURCE ARCHIVE"] and r["PACKAGE"] != "linux-headers"]
    if not any(r["PACKAGE"] == "linux" for r in rows):
        sys.exit("sources.py: Linux is missing in " + legal)
    for r in sorted(rows, key=lambda r: NAMES.get(r["PACKAGE"], r["PACKAGE"]).lower()):
        pkg, ver, arc = r["PACKAGE"], r["VERSION"], r["SOURCE ARCHIVE"]
        show = NAMES.get(pkg, pkg)
        d = os.path.join(legal, "sources", f"{pkg}-{ver}")
        first = f"{r['SOURCE SITE']}/{arc}"
        second = first.replace(*KERNEL) if first.startswith(KERNEL[0]) else f"{MIRROR}{pkg.replace('gcc-final', 'gcc')}/{arc}"
        text.append(f"\n{show} {ver}\n  Licence  {r['LICENSE']}\n  Source   {first}\n"
                    f"           {second}\n  sha256   {sha(os.path.join(d, arc))}\n")
        for p in sorted(x for x in os.listdir(d) if x.endswith(".patch")):
            ours = os.path.exists(os.path.join(HERE, "patches", pkg, p))
            text.append(f"  Changes  {name if ours else 'Buildroot'}: {p}\n")
        if pkg == "uboot":
            text.append(f"  Changes  {name}: the files in system/board/ihc/uboot\n")
        base = os.path.join(legal, "licenses", f"{pkg}-{ver}")
        files = sorted(os.path.relpath(os.path.join(p, x), base) for p, _, fs in os.walk(base) for x in fs)
        if not files:
            sys.exit(f"sources.py: no licence text of {pkg}")
        for x in files:
            licence(show, x, open(os.path.join(base, x), "rb").read())

    gover = open(os.path.join(goroot, "VERSION")).read().split()[0]
    text.append(f"\nGo's standard library, {gover} (part of ihcd)\n  Licence  BSD-3-Clause\n"
                f"  Source   https://go.dev/dl/{gover}.src.tar.gz\n")
    licence("Go", "", open(os.path.join(goroot, "LICENSE"), "rb").read())
    text.append("\nMozilla's list of certificate authorities (part of ihcd)\n"
                "  Licence  MPL-2.0, https://mozilla.org/MPL/2.0/\n"
                f"  Source   the file internal/certs/cacert.pem in {name}'s source code\n")
    for body, who in texts:
        text.append(f"\n\n{BAR}\n{', '.join(who)}\n{BAR}\n\n{body}\n")
    with open(out, "w", encoding="utf-8", newline="\r\n") as f:
        f.write("".join(text))
    print(f"sources.py: {len(rows) + 2} programs, {len(texts)} licence texts, {os.path.getsize(out) >> 10} KB")


def there(url):
    return subprocess.run(["curl", "-sfIL", "--retry", "1", "-m", "20", "-o", os.devnull, url]).returncode == 0


def check(path):
    """Ask for each source without downloading it."""
    found = []    # (program, addresses)
    for l in open(path, encoding="utf-8").read().split(BAR)[0].splitlines():
        m = re.match(r"(?:  Source   |           )(https?://\S+)$", l)
        if m and found:
            found[-1][1].append(m.group(1))
        elif l and not l.startswith(" "):
            found.append((l, []))
    bad = 0
    with ThreadPoolExecutor(8) as ex:
        alive = dict(zip(all_ := [u for _, urls in found for u in urls], ex.map(there, all_)))
    for what, urls in found:
        if urls:
            dead = [u for u in urls if not alive[u]]
            print("MISSING" if len(dead) == len(urls) else "ok     ", what, *(f"\n        no answer: {u}" for u in dead))
            bad += len(dead) == len(urls)
    sys.exit(f"{bad} sources can't be reached" if bad else 0)


if __name__ == "__main__":
    if sys.argv[1:2] == ["check"] and len(sys.argv) == 3:
        check(sys.argv[2])
    elif len(sys.argv) == 6:
        write(*sys.argv[1:])
    else:
        sys.exit(__doc__)
