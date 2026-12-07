# Data files

What the xbps package installs besides its binaries, taken unmodified
from upstream's `data/`:

| File | Installed as |
|------|--------------|
| `xbps.conf` | `/usr/share/xbps.d/xbps.conf` |
| `repod-main.conf` | `/usr/share/xbps.d/00-repository-main.conf` |
| `*.plist` | `/var/db/xbps/keys/` (public key of the Void repositories) |

`repod-main.conf` and the key name Void's repository. A Sunlight package
of slxbps replaces both with the Sunlight mirror and its key; they are
kept here so that a build from this tree behaves like upstream's.
