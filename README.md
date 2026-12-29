# slxbps

[![Go](https://img.shields.io/github/go-mod/go-version/sunlightlinux/slxbps)](go.mod)
[![License: Apache-2.0](https://img.shields.io/badge/license-Apache--2.0-blue)](LICENSE)

<sub>Part of **[Sunlight Linux](https://github.com/sunlightlinux)** · [slinit](https://github.com/sunlightlinux/slinit) · [slpam](https://github.com/sunlightlinux/slpam) · [slinstaller](https://github.com/sunlightlinux/slinstaller) · [slkernel](https://github.com/sunlightlinux/slkernel) · [slpkgs](https://github.com/sunlightlinux/slpkgs) · **slxbps** · [sldist](https://github.com/sunlightlinux/sldist) · [sldocs](https://github.com/sunlightlinux/sldocs) · [.github](https://github.com/sunlightlinux/.github) · [slmanifests](https://github.com/sunlightlinux/slmanifests) · [ci](https://github.com/sunlightlinux/ci)</sub>

**The XBPS package manager, written in Go.** A drop-in replacement for
the C tools: the same commands, output and exit status, and the same
files on disk.

| Project | Details |
|---|---|
| **Latest release** | v1.57.2 (2026-12-29); the first, v1.49.0 (2026-12-08), has all 16 tools, and v1.50.0 the `slxbps` front end — [CHANGELOG.md](CHANGELOG.md) |
| **Progress** | all 7 phases done: the 16 tools are ported, upstream's shell tests end with them as with the C ones, real packages of Void install, update and remove to the same root with both, and `xbps-src` builds the same packages with them, on the host and inside the masterdir — see [doc/roadmap.md](doc/roadmap.md). Since v1.50.0: the `slxbps` front end ([doc/slxbps.md](doc/slxbps.md)) |
| **Compatibility contract** | [STABILITY.md](STABILITY.md) — the interfaces are those of XBPS 0.60.7 (API 20250629); differences are listed in [doc/divergences.md](doc/divergences.md) |
| **Requires** | Go 1.26+ to build; Linux to run |
| **License** | [Apache 2.0](LICENSE); a Go port of XBPS (BSD-2-Clause), whose notices are kept in [NOTICE](NOTICE) and [LICENSE.xbps](LICENSE.xbps) |

slxbps is a port of [XBPS](https://github.com/void-linux/xbps), the X
Binary Package System of [Void Linux](https://voidlinux.org/), including
the property-list library (proplib) it stores everything in. The ported
tools add nothing to XBPS and change nothing about it: an installed
system, its repositories, its scripts and `xbps-src` should not be able
to tell which implementation they are talking to. Every ported command
is compared with the C one, on stdout, stderr and exit status.

What XBPS does not have is in a command of its own, **`slxbps`**: one
front end with subcommands (`slxbps install`, `slxbps upgrade`), a
history of operations with a way back to an earlier state,
repositories managed by name, package files installed directly, the
state of the system at a glance, which package has a command (and a
command-not-found hook for bash and zsh), which running programs
still use the files an upgrade replaced, and answers as JSON. It runs the
`xbps-*` tools, the C ones as well as these —
[doc/slxbps.md](doc/slxbps.md).

**Not there yet:** use on real systems. Every tool is ported and
released. Outside containers they run on two machines of the project
that have slxbps as their package manager: a test VM, since 2026-12-10
and again since it was set up anew on 2026-12-27, and a laptop;
no system has been installed with them.
`xbps-install` and `xbps-remove` are compared with the C ones on what
they print and on every file they leave, with made-up packages and
with some hundreds of real ones, but they are new: try them on
a root directory given with `-r`, not yet on the system you depend on
([SECURITY.md](SECURITY.md#what-has-not-been-done)).

**Deliberately out of scope:** options and behaviour that XBPS does not
have, in the `xbps-*` tools. A drop-in replacement cannot take options
the original lacks; additions go into the `slxbps` command.

> **Want to try it without touching a system?** `./demo/run.sh` opens a
> shell in a Void Linux container with the Go tools first in `PATH` and
> the C ones under `/ref`.

## Install

```bash
CGO_ENABLED=0 go build -trimpath -o . ./cmd/...   # static binaries, into the repo root
```

`go build ./...` on its own only compiles: given several packages, Go
discards the binaries. The tools keep upstream's names, so installing
them over a C xbps replaces those commands; while they are new,
keep them in a directory of their own and put it first in `PATH` when
wanted.

`xbps-uhelper -V` reports the XBPS version being implemented, because
scripts parse it, and the slxbps revision in the `GIT:` field:
`go build -ldflags "-X github.com/sunlightlinux/slxbps/pkg/xbps.Revision=<rev>" ...`.

Shell completions are in [completions/](completions), configuration and
the repository key in [data/](data), manual pages of the tools in
[doc/man/](doc/man); these are upstream's files, apart from the
completions and the manual page of `slxbps`, which are its own.

| Binary | State |
|---|---|
| `xbps-query` | complete: every mode, local and `-R`, `--regex` (POSIX extended expressions as glibc has them; back-references differ), `--fulldeptree`, `--cat` |
| `xbps-uhelper` | complete; `fetch` prints no connection trace |
| `xbps-digest` | complete |
| `xbps-fetch` | complete over HTTP, HTTPS and `file:`, with URLs, redirections, errors and TLS certificates taken as xbps 0.60.7 takes them but for what [doc/divergences.md](doc/divergences.md) lists; `-v` prints no connection trace; no `ftp://` |
| `xbps-pkgdb` | complete: the checks (files, symlinks, dependencies, alternatives, leftovers of a transaction), the modes, `-u`; the first tool that writes the package database |
| `xbps-alternatives` | complete: listing (installed and `-R`), setting a group's provider, the messages to the system log |
| `xbps-reconfigure` | complete: one package, its dependencies (`-x`, `--fulldeptree`), or all (`-a`, `-i`); runs the packages' INSTALL scripts, chrooted when the root directory has a shell |
| `xbps-install` | complete: install, update (`-u`), reinstall (`-f`), sync (`-S`) with key import, download only (`-D`), unpack only (`-U`), dry run (`-n`), `-I`, `-A`, `--reproducible`, `--staging`; signatures and hashes checked before anything is unpacked |
| `xbps-remove` | complete: packages, recursively (`-R`), orphans (`-o`), forced (`-f`, `-F`), dry run, cleaning the cache (`-O`) |
| `xbps-create` | complete: every option and compression; with `--compression none` the package is the C tool's byte for byte |
| `xbps-rindex` | complete: add (`-a`), clean (`-c`), remove obsoletes (`-r`), sign the repository (`-s`) and packages (`-S`); the index and the signatures are the C tool's byte for byte; the same repository lock |
| `xbps-checkvers` | complete: every option and output format, the template reader, the cache file |
| `xbps-dgraph` | complete: the configuration file, graphs of the package database and of repositories, `--fulldeptree` |
| `xbps-fbulk` | complete: the dependency scan, parallel builds, the log tree |
| `xbps-uchroot` | complete: the namespaces, the mounts, bind mounts, overlayfs (`-O`, `-t`, `-o`); setuid root where the package makes it so, as with upstream's (`make install` does not) |
| `xbps-uunshare` | complete: user, mount, IPC, UTS and PID namespaces without privileges, bind mounts |
| `slxbps` | not part of XBPS: 53 commands in front of the tools above, the history, listed by kind or date and with what each operation changed, with takeback, undo and the revert of one operation, a run a download stopped tried again, a limit for the speed of the downloads, packages that every upgrade leaves out (`exclude=`), downloads without the dependencies, the files of a package in detail, older versions of one package (downgrade), the installed set exported and imported, repository management, package files, a lost package database put back, status, the packages of a command, the programs to restart after an upgrade, merging new configuration files, the name meant when one is mistyped, JSON; what the system needs is not removed, and as root it adds no way in — [doc/slxbps.md](doc/slxbps.md) |

## Quick start

```bash
make                                # the 16 tools and slxbps, static, in _build/bin
make install DESTDIR=/tmp/slxbps    # upstream's layout: binaries, man pages, completions, data
export PATH=$PWD/_build/bin:$PATH
```

On a system that has xbps, reading it:

```bash
xbps-query -l                      # installed packages
xbps-query -Rs zlib                # search the repositories
xbps-query -R -x xbps              # dependencies of a package
xbps-uhelper cmpver 1.0_1 1.0_2    # exit status 255: the first is older
xbps-fetch -s https://example.org/file.tar.gz   # download, resume, print the SHA-256
```

Installing, into a directory of its own rather than the running system:

```bash
mkdir -p /tmp/root/var/db/xbps/keys
cp data/*.plist /tmp/root/var/db/xbps/keys/      # the key of Void's repositories
xbps-install -r /tmp/root -R https://repo-default.voidlinux.org/current -S base-files
xbps-query -r /tmp/root -l
xbps-remove -r /tmp/root -R base-files
```

Building a package and a repository, and installing from it:

```bash
mkdir -p dest/usr/bin && cp _build/bin/xbps-digest dest/usr/bin/
xbps-create -A x86_64 -n hello-1.0_1 -s "An example" dest
xbps-rindex -a $PWD/hello-1.0_1.x86_64.xbps
xbps-install -r /tmp/root -R $PWD hello
```

The same through the front end, which keeps a record and can go back:

```bash
slxbps -r /tmp/root add-repo void https://repo-default.voidlinux.org/current
slxbps -r /tmp/root install -S base-files      # or: slxbps it -S base-files
slxbps -r /tmp/root list-upgrades
slxbps -r /tmp/root status                     # packages, orphans, repositories, upgrades waiting
slxbps -r /tmp/root history                    # the operations so far
slxbps -r /tmp/root history --undo             # back to before the last change
slxbps -r /tmp/root history --takeback 1       # the packages as they were after the first
slxbps help                                    # every command; "slxbps help install" names the tool behind it
```

They read `/etc/xbps.d`, `/usr/share/xbps.d` and `/var/db/xbps` as the
C tools do; `-r <rootdir>` and `-C <confdir>` point them elsewhere.
[xbps-query(1)](doc/man/xbps-query.1) and the other pages in
[doc/man/](doc/man) document every option.

## What it does

| Area | Capabilities |
|---|---|
| **Property lists** | proplib's object model and XML format: reads what the C library reads, with its leniency; writes byte-identical files; dictionaries iterate in `strcmp` order; signed and unsigned 64-bit numbers |
| **Configuration** | `xbps.d` in the configuration and system directories with masking by file name, `include` with globbing, every keyword, upstream's prefix matching of keywords; `XBPS_ARCH`, `XBPS_TARGET_ARCH` |
| **Package database** | load and lock, lookup by name, pattern or exact version, virtual packages, reverse dependencies, file lists, package states, orphans |
| **Repositories** | local and remote indexes, staged packages, the repository pool in configuration order, best matching, virtual packages and user-configured providers |
| **Versions and patterns** | dewey comparison as in `dewey.c`, wrap-around included; `pkg>=1.0<2` ranges and `fnmatch` globs; name, version and revision splitting |
| **Archives** | gzip, bzip2, xz, lz4 and zstd, detected by content; reading a file out of a binary package, local or over HTTP(S) |
| **Downloads** | HTTP and HTTPS to a `.part` file renamed when complete, resume with `Range`, conditional refetch by modification time, SHA-256 while writing (`xbps-fetch`) |
| **Repository sync** | the index of a remote repository cached under the metadata directory, world-readable whatever the umask; one failing repository does not stop the others (`xbps-install -S`) |
| **Signatures** | a repository's key is stored only after the user is shown its fingerprint and agrees; a binary package is verified against its `.sig2` with that stored key, failing closed; `xbps-install` verifies every package of a transaction before it unpacks the first |
| **Transactions** | dependency resolution with virtual packages, `replaces`, `conflicts`, shared-library and reverse-dependency checks, file conflicts between packages, obsolete files, held and repository-locked packages, the self-update of `xbps` first; disk space |
| **Unpacking** | libarchive's secure extraction rules in Go: no `..`, no absolute paths, nothing outside the root looked at or touched, a symlink on the way is replaced and never followed; configuration files kept, replaced or installed as `.new-<version>` by the three-way hash rule; `preserve`, `noextract`, `keepconf` |
| **Building** | binary packages written as libarchive writes them (pax restricted, the five compressions); repository indexes; RSA signatures over SHA-256 with keys in the traditional, PKCS#8 and encrypted forms OpenSSL reads |
| **Command line** | GNU `getopt_long` with permutation, option clusters and abbreviated long options, and glibc's diagnostics word for word |

Not implemented: `ftp://`, which is refused as an invalid scheme
([doc/divergences.md](doc/divergences.md#not-implemented-yet)).
[doc/roadmap.md](doc/roadmap.md) has the phases of the port and what
came after it.

## Architecture

slxbps keeps XBPS's structure, so that a function here can be read next
to the C one it stands for:

* **`pkg/xbps` is libxbps**, function for function where that costs
  nothing; each names the C function in its comment
* **`pkg/plist` is proplib**, with a hand-written parser that accepts
  and refuses what proplib's does
* **a `Handle`** carries what `struct xbps_handle` does: directories,
  flags, configuration, the loaded package database and repositories
* **errno values as results** where upstream returns them, because the
  tools hand them to the shell as exit status
* **no cgo**: the tools are static binaries
* **a transaction** is upstream's: what the user asked for goes into a
  dictionary (`transaction.go`), dependencies are added
  (`transaction_deps.go`), `TransactionPrepare` checks replaces, reverse
  dependencies, conflicts, shared libraries and files and collects what
  becomes obsolete (`transaction_prepare.go`, `transaction_files.go`),
  and `TransactionCommit` downloads, verifies, runs the scripts,
  unpacks, registers and configures (`transaction_commit.go`,
  `package_unpack.go`, `extract.go`)

```
cmd/              16 binaries, named as upstream names them, and slxbps
pkg/plist/        proplib: object model, XML reader and writer
pkg/xbps/         libxbps: configuration, pkgdb, repositories, versions, archives,
                  downloads, signatures, transactions, unpacking, scripts
internal/         what the tools share and libxbps does not have: getopt_long,
                  fnmatch, regcomp (ere), C's stdio buffering, syslog(3),
                  execvp(3), the transaction's questions and tables (txn);
                  for slxbps, the record of operations (history), the repository files
                  (repoconf), what came new to the repositories (reponews)
                  and its settings file (settings)
completions/      bash and zsh completions (upstream's for the tools, and slxbps's)
data/             xbps.conf, repository configuration and key (upstream's)
shell/            for slxbps: the command-not-found hook of bash and zsh
doc/man/          18 man pages (upstream's)
demo/             the Go tools in a Void container, interactively
Makefile          build, check, and upstream's install layout
lib/              reserved for a C-ABI libxbps
tests/            unit tests beside the code; container, upstream, front-end, real-package, perf and fuzz suites
tools/stats/      the counts quoted in the documentation
```

## Documentation

| Document | Contents |
|---|---|
| [doc/roadmap.md](doc/roadmap.md) | The seven phases and where the port is |
| [doc/slxbps.1](doc/slxbps.1) | slxbps(1), the manual page of the command |
| [doc/slxbps.md](doc/slxbps.md) | The `slxbps` command: its commands beside eopkg's and the xbps tools, repositories, the history and going back |
| [doc/divergences.md](doc/divergences.md) | Every place slxbps knowingly differs from the C xbps, and why |
| [doc/man/](doc/man) | 18 man pages — the tools, xbps.d(5) and xbps(7) |
| [STABILITY.md](STABILITY.md) | What "drop-in" commits to, and when a difference is allowed |
| [CHANGELOG.md](CHANGELOG.md) | What changed |
| [CONTRIBUTING.md](CONTRIBUTING.md) | How to build, test and port a tool |
| [SECURITY.md](SECURITY.md) | How to report a vulnerability; how trust is decided, what unpacking refuses, the setuid tool, and what has not been done |

## Testing

```bash
go test ./...                             # 745 test functions, upstream's ATF cases among them
./tests/container/run.sh                  # 2179 cases, each run with the C xbps and with slxbps
./tests/container/selftest.sh             # checks the suite can still report a difference
./tests/upstream/run.sh                   # upstream's 295 shell tests: same result as with the C tools
./tests/frontend/run.sh                   # the slxbps command, over the Go tools and over the C tools
./tests/real/run.sh                       # 135 real packages installed with both: the two roots must be the same
./tests/real/src.sh                       # xbps-src builds packages with both: the packages must be the same
./tests/real/builder.sh                   # checkvers, dgraph and rindex on real data, with both
./tests/real/update.sh                    # a Void system of 2024 updated with both: the systems must be the same
./tests/real/frontend.sh                  # the slxbps command on that system: upgrade, install, undo, go back
./tests/perf/run.sh                       # processor time and memory beside the C tools
go test ./tests/fuzz -run '^$' -fuzz FuzzPlist -fuzztime 60s
```

The container suite is the one that matters: every case is a command,
run in a Void Linux container once with the C tools and once with the
Go tools, and stdout, stderr and the exit status must be identical. It
reports unexpected differences and documented divergences separately;
a documented divergence that stops differing is a failure too.

On GitHub the `slxbps tests` workflow runs the unit tests, the fuzz
targets and the container, upstream and front-end suites on every pull
request and every push to `main`; the `tests/real` scripts need Void's
mirror and are run by hand ([CONTRIBUTING.md](CONTRIBUTING.md#testing)).

`SLXBPS_PLIST_CORPUS=<dir> go test ./pkg/plist` round-trips every
property list under a directory — a copy of `/var/db/xbps`, an unpacked
repository index — and requires the output to equal the input.

## Contributing

[CONTRIBUTING.md](CONTRIBUTING.md) has the build, test and review
expectations. The short version: read the C source, `go vet ./...`,
`go test ./...`, and container cases for every mode a change touches.

## License

[Apache License 2.0](LICENSE). slxbps is derived from XBPS (2-clause
BSD); [NOTICE](NOTICE) and [LICENSE.xbps](LICENSE.xbps) carry upstream's
copyright and license notices.
