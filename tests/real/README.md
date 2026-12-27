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

- every path under the root, with its type, mode, owner, size, link
  target and modification time (of what was written during the run,
  by a script say, only that it was);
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

A comparison holds only if the C tools did what was asked: a step that
ends with another status, or two runs with nothing to compare, is a
difference, however alike the two are (`lib.sh`). `selftest.sh` proves
it, without a container; `tests/container/selftest.sh` runs it.

## The builder's tools

```sh
./tests/real/builder.sh
```

`builder.sh` gives both sets of tools the same commands on real data
and compares standard output, standard error and exit status:
`xbps-checkvers` over the whole void-packages tree (some 15000
templates) against the repository and against the installed packages,
with its cache; `xbps-dgraph` for real packages from the repository
and from the package database; `xbps-rindex` adding, signing (index
and packages, the signatures must be the same bytes), cleaning and
removing obsoletes among some 70 real packages. At the end each
installs from the repository the other signed. `xbps-checkvers` prints
in the order `readdir()` gives, so both get a copy of the tree made
the same way.

## xbps-src

```sh
./tests/real/src.sh                 # zlib, which and ncurses
./tests/real/src.sh zlib            # these source packages
```

`src.sh` clones void-packages and has `xbps-src` bootstrap two
masterdirs and build the packages twice. First with the C tools. Then
the Go tools are copied over the C ones in the container's `/usr/bin`
and, after the bootstrap, in the masterdir, where the build runs
`xbps-create`, `xbps-rindex`, `xbps-install` and the others. They have
to be in `/usr/bin`: `xbps-src` puts that directory first in `PATH`
before it runs `xbps-uunshare` or `xbps-uchroot`, so Go tools in a
directory in front of `PATH` would leave those two the C ones. The
packages of the two runs must have the same members in the same order,
with the same modes, owners, sizes and times, and the same contents,
`props.plist` and `files.plist` among them; the indexes must be the
same but for the size and hash of the package files, whose compressed
bytes differ.

```sh
CHROOT_CMD=uchroot ./tests/real/src.sh   # through the setuid xbps-uchroot
CROSS=aarch64 ./tests/real/src.sh zlib   # a cross build, xbps-src -a
```

It takes some minutes and the network: a mirror, the void-packages
tree, the sources of what is built.

## An old system brought up to date

```sh
./tests/real/update.sh
OLD_IMAGE=ghcr.io/void-linux/void-glibc-full:20231230R1 ./tests/real/update.sh
```

`update.sh` starts two containers of a Void Linux image of May 2024,
whose own root is the system. In one the image's tools update it:
`xbps-install -Su xbps` with the xbps 0.59.1 it has (5 packages),
then everything with the 0.60.7 that brought (49 packages, glibc
among them), then the orphans are removed. In the other the Go tools do the same steps. The two systems
must have the same paths with the same types, modes, owners, sizes and
link targets, the same file contents and the same package database,
and the packaged `xbps-pkgdb -a` must find no fault in either.

This is the one run where the Go tools follow an older C release for a
step, so it also says that they update what 0.59 installed.

## Differences that are not the tools'

The two installs are some seconds apart, and packages' scripts write
what depends on when they ran. `/etc/shadow` holds the day a password
was last changed: a run that crosses midnight UTC reports it, and only
it. Run again.

A package whose build is not reproducible differs under `src.sh`
whatever packs it: `pkgconf-devel` has a static library of LTO objects
that two builds with the C tools alone do not make the same, and its
hash in `files.plist` follows. Before taking a difference in a file's
contents for the tools', build the package twice with one set of them.

On a musl system the logs differ and nothing else does: output that
does not go to a terminal is held back in stdio's buffer, musl's is
smaller than glibc's, and slxbps keeps glibc's size, so the lines of a
package's script fall elsewhere among the tool's own. This was run by
hand in `ghcr.io/void-linux/void-musl-full`, with the image's xbps
copied to `/ref`, `XBPS_ARCH=x86_64-musl` and the mirror's `musl`
directory: 134 packages, the same paths, contents and package database
at every step, and the same bytes from both `xbps-create` and
`xbps-rindex`.

## The slxbps command

```sh
./tests/real/frontend.sh
```

`frontend.sh` starts a container of an old Void Linux image, the one
`update.sh` uses, and works on its own root with the `slxbps` command
over the Go tools: the packaged repository is disabled and the mirror
added by name, the system is upgraded (the `xbps` package first, as
XBPS asks), packages are installed and removed, the last change is
undone and an earlier state gone back to, with the packages'
signatures verified. `inside-frontend.sh` says what each step must
print; the packaged `xbps-pkgdb -a` judges the system after the
upgrade and at the end. The keys the image came with must be sound for `list-keys`, and one
of them the key that signs the mirror. Before the end a program of one package is
removed and one of another overwritten, and `check --reinstall` must
put both right from the signed packages in the cache. The upgrade
runs with `repack=true` in the settings: the versions
the image had are in no repository and were never in this cache, so
what was repacked is the only way back to them. The image has changed
configuration files of a few packages, which cannot be repacked, and
going back to before the upgrade must be refused, with nothing
changed, for exactly those versions. Some of the old versions are
then put back from their repacked files and judged by `xbps-pkgdb
-a`, and every installed package is repacked and compared with the
mirror's: an index made of the repacked files must say what the
mirror's index says, but for the hash and size of the file.
