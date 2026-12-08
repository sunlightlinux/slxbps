# Real packages

The container cases install packages made up for them; upstream's
tests likewise. This run takes real ones: some thirty packages of Void
Linux and what they depend on, about 135 in all, with their INSTALL
scripts, triggers, alternatives, configuration files, set-id binaries,
device nodes and hard links.

```sh
./tests/real/run.sh                 # the default set
./tests/real/run.sh bash git        # these packages
MIRROR=https://repo-de.voidlinux.org/current ./tests/real/run.sh
VERBOSE=40 ./tests/real/run.sh      # show that much of a difference
```

`run.sh` starts the reference container of `tests/container`,
privileged, because the packages' scripts run chrooted. `inside.sh`
keeps two roots, one for the C tools and one for the Go tools, each
with its own cache, and gives both the same commands: install from the
mirror with signatures verified, check with `xbps-pkgdb -a`, list,
reinstall, reconfigure everything, remove a package with its
dependencies, remove orphans, clean the cache. After each step the two
must be the same in

- every path under the root, with its type, mode, owner, size and link
  target;
- the contents of every file, which includes the package database and
  the files lists (two files are left out: `/var/lib/dbus/machine-id`,
  which is random, and ldconfig's `aux-cache`, which records inodes
  and times, and the initramfs dracut makes if a kernel is installed;
  and in the package database the minute each package was
  installed in);
- what the tools printed, download rates and free space masked, and
  their exit statuses.

At the end each `xbps-pkgdb -a` checks the root the other tools wrote.

Then the builder's side, on what was downloaded: the files of every
package are packed again by both `xbps-create`, which must write the
same bytes, and the packages are indexed by both `xbps-rindex`, which
must write the same index.

It needs the network and downloads a few hundred megabytes, twice, so
it is not part of the suites that run on every change. Run it after
touching anything in the transaction, unpacking, scripts or downloads.
The mirrors limit clients that do not send xbps's request headers
(see `fetch.cases`); a "Too Many Requests" here means the headers
changed.

## xbps-src

```sh
./tests/real/src.sh                 # zlib, which and ncurses
./tests/real/src.sh zlib            # these source packages
```

`src.sh` clones void-packages and has `xbps-src` bootstrap two
masterdirs and build the packages twice: with the C tools, and with the
Go tools both as the host's xbps and, copied over the C ones after the
bootstrap, inside the masterdir, where the build runs `xbps-create`,
`xbps-rindex`, `xbps-install` and the others. The packages of the two
runs must have the same members in the same order, with the same
modes, owners, sizes and times, and the same contents, `props.plist`
and `files.plist` among them; the two indexes must be the same but for
the size and hash of the package files, whose compressed bytes differ.

It takes some minutes and the network: a mirror, the void-packages
tree, the sources of what is built.

## Differences that are not the tools'

The two installs are some seconds apart, and packages' scripts write
what depends on when they ran. `/etc/shadow` holds the day a password
was last changed: a run that crosses midnight UTC reports it, and only
it. Run again.
