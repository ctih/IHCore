# Updates

Once a day, and with *Check now* under System → Updates and storage, the controller asks GitHub for the newest
published release. Only a file is fetched; nothing about the house or the controller is
sent. Looking by itself can be switched off, and nothing is ever installed by itself.

Separate from that, and without a switch, a small file is fetched once a day to count the
controllers in use: [Active controllers](active.md).

With *Also offer beta versions* the controller also reads GitHub's list of releases and
offers the newest version, beta or finished. Without it a beta is never offered. A
controller that runs a beta keeps it until a newer version is out.

**One click** downloads and installs a new version. The lights cannot be controlled for
one to two minutes while the controller restarts; downloading and writing before that takes
about four minutes, in which they work but may react a little slower. Project and settings stay. The kernel, the
start system, the drivers (they fit only their own kernel) and `ihcd` change together.
U-Boot does not change: that needs a newly written stick, and the page says so.

## What makes it safe

- **Signed.** `ihcore-update.txt` describes the version and is signed (Ed25519). It has the
  checksum of the archive. Controllers have the public key built in
  ([`internal/update/keys.txt`](../internal/update/keys.txt)) and use nothing else.
- **Next to the old one.** The new version is written beside the old one, read back and
  compared, and the new `ihcd` has to answer, before anything in use changes. The change
  itself is a few renames, written down first, so a power cut at any point is recovered.
- **On trial.** After the restart the new version is accepted when `ihcd` has run well for a
  minute. Until then:

| What goes wrong | What happens |
|---|---|
| the kernel does not start | the watchdog restarts the controller; at the third start U-Boot takes the old version. At once if the file is damaged |
| `ihcd` crashes or hangs | the controller goes back after 1 to 4 minutes and restarts |
| power cut during the change | the next start finishes going back |

| Runs from | Old version | Until the new one is accepted |
|---|---|---|
| USB stick | `ihc-prev/` and `Drivers-prev/` on the stick | *Go back* on the web page also works afterwards |
| internal memory | the spare on the SD card or stick | the spare is only renewed after that. Without a spare the page warns first |

The state is in `/mnt/fsuser-1/ihc/update/state.json`; `/tmp/ihcupdate.log` says what was done
at the start. Code: `internal/update` (find, download, check), `internal/flashinst/update.go`
(install, go back), `ihc-update` in the overlay (at the start), `ihc_firefox.env` (U-Boot).

## Releasing a version

1. Write what is new in [`CHANGELOG.md`](../CHANGELOG.md) below `## 1.2.3`. The web page shows it.
2. Push the tag `v1.2.3`. GitHub builds the image and the update, signs the update and makes a
   **draft** release.
3. Try the draft's image, but leave `ihcore-active.txt` alone: each download counts as a
   [controller](active.md). Then press *Publish*: from that moment it is the newest version for
   the download link and for every controller.

A **beta** has the tag `v1.2.3-beta.1` and the heading `## 1.2.3-beta.1`. Its draft is marked as a
*pre-release*: leave that mark on, it keeps the beta away from the download link and from
controllers that did not ask for betas. `1.2.3` comes after all its betas.

Controllers can only download from a public repository.

## The signing key

```sh
go run ./cmd/mkupdate keygen ihcore-signing-key.txt    # prints the public key
```

The public key goes into `internal/update/keys.txt`, the content of the file into the
repository's secret `IHC_SIGN_KEY`. Keep a copy of the file somewhere safe and never in the
repository. Whoever has it can make updates that every controller accepts; if it is lost,
controllers need a newly written stick. To change the key, first release a version that has
both public keys.

## Trying an update of your own

```sh
go run ./cmd/mkupdate keygen test-key.txt
export IHC_TEST_KEY=<the public key it printed>
system/image.sh ~/ihcore-build                         # for the stick
IHC_VERSION=9.0.0 system/image.sh ~/ihcore-build       # needs "## 9.0.0" in CHANGELOG.md
go run ./cmd/mkupdate sign -test -key test-key.txt ~/ihcore-build/out/images/update
```

Put the files on a web server as `latest/download/ihcore-update.txt` and
`download/v9.0.0/ihcore-9.0.0-update.tar.gz`, and set `update.url` in the controller's
`ihc.conf` to its address. For betas the server also needs the list `releases.json`:
`[{"tag_name": "v9.0.0-beta.1"}]`.
