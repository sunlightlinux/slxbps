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
  and times; and in the package database the minute each package was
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
