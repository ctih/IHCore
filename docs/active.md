# Active controllers and installations

The README shows about how many controllers run IHCore, and how many times it has been
installed. This page says how these numbers come about and what is sent for them.

## What a controller does

Once a day it fetches the file `ihcore-active.txt` of its own version from this project's
[releases](https://github.com/ctih/IHCore/releases). GitHub counts how often each file is
downloaded.

A new installation also fetches `ihcore-first.txt`, once: about two minutes after the first
start, or as soon as the controller has a network. That is all.

- **What is sent:** an ordinary request for a file, with the name "IHCore" and the version
  number in the address. No identification, no name, nothing about the house, the project or
  the settings.
- **What GitHub sees:** the internet address the request comes from, as with every visit to a
  website. This project does not get to see it, only the total for each file.
- **It has no switch.** It also happens when *Look for a new version once a day* is off. A
  controller without access to the internet, or to github.com, works the same without it.
- What is fetched is not used for anything. The time of the last request is kept in
  `active.json` next to the project, so that a restart does not count twice. That the
  installation has been counted is kept in `counted.json`.

## How the number is made

A [daily job](../.github/workflows/active.yml) on GitHub reads the counts and compares them
with those of a week before ([`cmd/activecount`](../cmd/activecount/main.go)): downloads per
day are about the controllers in use. The badge, the numbers for each version and the counts
of the last 30 days are on the branch
[`stats`](https://github.com/ctih/IHCore/blob/stats/README.md).

The number of installations is all downloads of `ihcore-first.txt` together.

Some programs on the internet fetch every file of every new release. They also fetch
`ihcore-sources.txt`, which no controller does, so its downloads are taken off both numbers.

Both are estimates:

- Versions before 0.6.2 are not counted, and neither are controllers that are switched off or
  offline.
- A new controller, or one that is gone, changes the number over a week.
- Whoever downloads the file by hand is counted too.
- An installation is a newly written USB stick that has been started. The same controller
  with a second stick counts again. An update does not, nor does the installation from the
  stick to the internal memory.
- Installations from before version 0.6.5 are counted when they are updated to it or to a
  later version.
