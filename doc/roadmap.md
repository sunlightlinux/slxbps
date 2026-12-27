# Roadmap

Reference: xbps master (0.60.7 line). The order follows what each step
needs from the ones before it.

| Phase | Content | State |
|------:|---------|-------|
| 1 | proplib, read side of libxbps, `xbps-digest`, `xbps-uhelper`, `xbps-query` | done |
| 2 | fetch (HTTP/HTTPS with resume, mtime), RSA signature verification, repository sync and key import; `xbps-fetch`, `xbps-uhelper fetch` | done |
| 3 | pkgdb write side: `xbps-pkgdb`, `xbps-alternatives`, `xbps-reconfigure` | done |
| 4 | transactions: dependency resolution, unpack, configure, remove, obsoletes; `xbps-install`, `xbps-remove` | done |
| 5 | builder side: `xbps-create`, `xbps-rindex`, `xbps-checkvers`, `xbps-dgraph`, `xbps-fbulk` | done |
| 6 | `xbps-uchroot`, `xbps-uunshare` | done |
| 7 | upstream's ATF/kyua suite run against the Go binaries; xbps-src building packages with them | done: the 295 tests end the same way with all 16 tools the Go ones; `xbps-src` builds `zlib`, `which` and `ncurses` (10 packages) with the Go tools in place of the C ones on the host and inside the masterdir, through `xbps-uunshare` and through the setuid `xbps-uchroot`, natively and cross for aarch64, and the packages are the ones the C tools give, member for member (`tests/real/src.sh`) |

## After the port

The seven phases are XBPS as it is. What slxbps adds is kept out of the
`xbps-*` tools, in the `slxbps` command ([slxbps.md](slxbps.md)).

| Addition | State |
|----------|-------|
| `slxbps`: one front end with eopkg's subcommands, running the tools | done: 53 commands, over the Go tools and the C ones |
| history of operations, `--takeback` to an earlier state | done: versions from the repositories or, signature verified, from the cache; the list with what each changed (`--long`), of one kind or time (`--type`, `--after`, `--before`) |
| the updates of the repositories in the history, as eopkg has them | done: what each index gained and lost; no way back from one, and not counted by `--keep` |
| repositories by name: add, remove, enable, disable, priority | done: files of `xbps.d`, system files overridden and not edited |
| `history --undo`, `--keep N`; `delete-cache` that spares what the history needs | done; `--keep-newest N` versions of each package, `--uninstalled` |
| `install FILE.xbps`, as `eopkg install` of a file; the copy installed is kept for the way back | done: no signature asked, as for a local repository |
| `why`, `status`; `--json` for the lists, `info`, `status`, `history`, `why`, `check`, `blame` and `alternatives` | done |
| what an upgrade without some packages would do, and which installed packages no repository has any more | done: `upgrade -n --exclude`, `list-upgrades --exclude`; `list-installed --unavailable`, `--from`; `exclude=` in the settings, for every upgrade, as eopkg's blacklist |
| one operation at a time on a root directory | done: a lock held across the runs of an operation |
| a package of each installed version packed again before an upgrade, so that going back never depends on the cache | done: `slxbps repack`, `upgrade --repack`; a package with changed files is refused, not approximated |
| a check before an install or an upgrade that would remove a package the system needs (eopkg's "system.base" safety) | done: the plan of the dry run, after a sync; `--ignore-safety` |
| as root, nothing of slxbps's own written through a link another user may have put under the root directory; no tool of `SLXBPS_TOOLS` another user may change | done: state paths, `--purge`, repository files, the cache repository of a takeback copied and verified again |
| examples for each command, in `help COMMAND` and the manual page | done: each one run by a test |
| what a server needs after an upgrade: the programs still running replaced code, their slinit services, a kernel to reboot into; the new versions of configuration files merged | done: `needs-restart`, the note after an operation and in `status`; `merge-conf` |
| which package has a command, from the indexes alone; a command-not-found hook for bash and zsh | done: `provides`, `provides --hint`, `share/slxbps/command-not-found.sh` |
| the installed set to another machine: what was asked for, with its marks, its repositories and the alternatives chosen | done: `export`, `import FILE` (one transaction, then the marks) |
| every version of a package that can be had, and going to an older one | done: `versions`, `downgrade PACKAGE [VERSION]`, the way of `--takeback`, recorded |
| taking back one operation and keeping what came after it, as `dnf history undo N` | done: `history --revert N`; a package changed again since is left and named |
| a run a download stopped, tried again, as eopkg's `--retry-attempts` | done: `--retry N`, `download-retries=N`; only a failed download, which XBPS leaves with nothing changed |
| a limit for the speed of the downloads, as eopkg's `--bandwidth-limit` | done: `--bandwidth-limit KB`, `bandwidth-limit=KB`; slxbps is a SOCKS proxy for the tools it runs, which have no limit of their own, in a process of its own (`slxbps-relay`) that lasts as long as their downloads |
| one repository alone, by its name, as eopkg's `--repository` and `update-repo REPO` | done: `--from` of `upgrade`, `list-upgrades`, `info`, `fetch` and `search`; `update-repo REPOSITORY...`, `list-newest REPOSITORY...`, `list-available REPOSITORY...`; `enable-repo`, `disable-repo` and `remove-repo` of several |
| the dependencies of a whole system, or of several packages, as one graph | done: `graph`, `--reverse`; `xbps-dgraph` has one package a graph |
| the files of a package in detail, and a download without the dependencies, as eopkg's `info --files` and `fetch` | done: `files --long` (type, size, SHA256, target); `fetch --no-deps` |
| a package database that is lost or damaged put back, as eopkg's `rebuild-db` | done: from a copy kept after each operation, held against the lists of files on the disk; nothing is made up without one |
| what the repositories have for a group of alternatives; a search in the descriptions alone | done: `alternatives --available`; `search --description` |
| components and delta packages, as eopkg has | not planned: XBPS has nothing under them; their commands say so and what to use instead |

## Proposed

| Proposal | Why, and what stands in the way |
|----------|---------------------------------|
| one multicall binary for the tools and `slxbps`, chosen by the name it is run as | The 17 static binaries take 102 MB installed (37 MB as a package), each with its own copy of the Go runtime and of `pkg/xbps`; one would take about 12 MB. It needs each `cmd/xbps-*` turned into a package with a `Main(args) int`, the `init` functions of all tools checked to run together, and the template of the package changed. `xbps-uchroot` stays a binary of its own: Void installs it setuid, and one setuid binary would make every tool setuid. |
