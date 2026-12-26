# Active controllers

The README shows about how many controllers run IHCore. This page says how that number
comes about and what is sent for it.

## What a controller does

Once a day it fetches the file `ihcore-active.txt` of its own version from this project's
[releases](https://github.com/ctih/IHCore/releases). GitHub counts how often each file is
downloaded. That is all.

- **What is sent:** an ordinary request for a file, with the name "IHCore" and the version
  number in the address. No identification, no name, nothing about the house, the project or
  the settings.
- **What GitHub sees:** the internet address the request comes from, as with every visit to a
  website. This project does not get to see it, only the total for each file.
- **It has no switch.** It also happens when *Look for a new version once a day* is off. A
  controller without access to the internet, or to github.com, works the same without it.
- What is fetched is not used for anything. The time of the last request is kept in
  `active.json` next to the project, so that a restart does not count twice.

## How the number is made

A [daily job](../.github/workflows/active.yml) on GitHub reads the counts and compares them
with those of a week before ([`cmd/activecount`](../cmd/activecount/main.go)): downloads per
day are about the controllers in use. The badge, the numbers for each version and the counts
of the last 30 days are on the branch
[`stats`](https://github.com/ctih/IHCore/blob/stats/README.md).

It is an estimate:

- Versions before 0.6.2 are not counted, and neither are controllers that are switched off or
  offline.
- A new controller, or one that is gone, changes the number over a week.
- Whoever downloads the file by hand is counted too.
