# The slxbps command

`slxbps` is one command in front of the sixteen `xbps-*` tools, with the
subcommands and short names of Solus's
[eopkg](https://github.com/getsolus/eopkg): `slxbps install`, `slxbps
upgrade`, `slxbps history`. It is where slxbps adds to XBPS. The
`xbps-*` tools take no additions ([STABILITY.md](../STABILITY.md)); this
command is not a port of anything and has an interface of its own.

It does two kinds of things:

- **It runs the xbps tools.** Installing, removing, searching and the
  rest are done by `xbps-install`, `xbps-remove`, `xbps-query`,
  `xbps-pkgdb` and `xbps-reconfigure`, whose output is what you see.
  `slxbps help COMMAND` names the tool and options behind a command,
  with examples (the manual page has them all, under EXAMPLES).
  The tools are looked for in `$SLXBPS_TOOLS`, then beside the `slxbps`
  binary, then in `PATH`; the C ones serve as well as the Go ones, and
  the suite runs over both. As root, a tool that another user may
  change is refused.
- **It does what XBPS has no tool for**: a record of the operations
  with a way back to an earlier state, repositories managed by name,
  package files installed directly, the reason a package is there,
  the state of the system at a glance, and the answers as JSON.

```
slxbps [OPTIONS] COMMAND [ARGUMENTS]
```

Options may stand before or after the command. `-r DIR` works on the
system under a directory, `-C DIR` and `-c DIR` name the configuration
and cache directories, `-R URL` puts a repository before the configured
ones, `--ignore-conf-repos` leaves the configured ones out (the tools'
`-i`: to install into a new root from one known repository),
`--memory-sync` fetches the indexes of remote repositories into memory
and writes none (the tools' `-M`: `slxbps --memory-sync search foo`
asks what the repositories have now, as any user; `update-repo` and
`--sync` are refused with it and `upgrade` fetches no index, since the
tools write what they are told to fetch), `-y` answers yes (not to
the import of a repository key, which the tools ask about all the same),
`-n` shows what would be done (a command that
changes something and cannot show it first refuses `-n`), `--no-history`
keeps the operation out of the record, `--retry N` tries a run that a
download stopped again, `-L KB` (`--bandwidth-limit`, as eopkg's) keeps
the downloads [under a limit](#a-limit-for-the-downloads), `--json` gives a list as JSON,
`-v` and `-d` are the tools' verbose and debug.

On a terminal, as eopkg does, slxbps colours what it prints: the
headers of its tables, the actions of a plan (install, update, remove,
downgrade), the states of `check`, `list-keys` and `list-pending`, the
installed mark and what the patterns found in `search`, and the
`slxbps:` of its errors. What goes to a pipe or a file is the text it
always was. `--no-color`, `NO_COLOR` (any value) and `TERM=dumb` leave
the terminal without colours.

On a terminal, `search`, `list-installed` and `list-available` also cut
their lines to its width, as `xbps-query` does. The width is counted in
letters: a line with letters that take two columns (Chinese, Japanese,
Korean, most emoji) is cut too late, and wraps.

What a package, an index or a file name brings may have an escape
sequence in it, which would retitle the terminal or rewrite what it
shows. The commands that list or explain show each control character,
and each byte that is not UTF-8, as `?`; a tab stays, but in a table.
That is for a terminal alone: a pipe or a file gets the text whole and as
it is. Not covered are the file that `show-file` prints, which is shown
as `cat` would show it; what the xbps tools print themselves while they
change something or check it (`install`, `upgrade`, `remove`, `check`,
the scripts of the packages with them); and what they say on standard
error.

A session, to show what there is:

```
# slxbps add-repo void https://repo-default.voidlinux.org/current
# slxbps update-repo                  # asks about the repository's key, once
# slxbps list-keys                    # the keys accepted, and what each signs
# slxbps config                       # what XBPS and slxbps work with here
# slxbps status                       # packages, orphans, repositories, upgrades waiting
# slxbps list-newest                  # what came new to the repositories since last time
# slxbps list-upgrades
# slxbps -n upgrade                   # the same as a plan: nothing is changed
# slxbps upgrade                      # the package manager first when it must be, then the rest
# slxbps install tree ./mine-1.0_1.x86_64.xbps
# slxbps why libcap                   # who asked for it, through which dependencies
# slxbps provides htop                # which package has the command
# slxbps needs-restart                # what still runs the files an upgrade replaced
# slxbps history                      # every operation, with what it changed
# slxbps history --since 3            # what changed since operation 3
# slxbps history --package firefox    # every operation that changed firefox
# slxbps history --undo               # back to before the last change
# slxbps history --takeback 3         # or to the state after operation 3
# slxbps list-installed --size -o     # what the orphans take
# slxbps remove-orphans
# slxbps delete-cache                 # what neither a repository nor the history needs
$ slxbps --json status | jq .upgrades
```

## Commands

| slxbps | eopkg | What runs |
|---|---|---|
| `install` (`it`) | `install` (`it`) | `xbps-install`; `-S` syncs first, `-f` reinstalls, `-A` marks as dependency, `--unpack-only` leaves the configuring to `configure-pending`; a name ending in `.xbps` is a [package file](#package-files) |
| `remove` (`rm`) | `remove` (`rm`) | `xbps-remove`; `--purge` (eopkg: `--purge`) is `-f`, so every file of theirs changed since installation goes, and it removes the `<file>.new-<version>` files XBPS left beside the configuration files too, once the packages are gone; `-n` names them |
| `autoremove` (`rmf`) | `autoremove` (`rmf`) | `xbps-remove -R`; `--purge` as for `remove` |
| `remove-orphans` (`rmo`) | `remove-orphans` (`rmo`) | `xbps-remove -o`; `--purge` as for `remove` |
| `upgrade` (`up`) | `upgrade` (`up`) | `xbps-install -S -u`; updates the `xbps` package, or the `slxbps` one installed in its place, first when XBPS asks for that (`upgrade xbps` is the one that is installed); `-x PKG` leaves a package out (eopkg: `--exclude`), by a hold for the run (with `-n` the plan without it, and no hold), and `--exclude-from FILE` those whose name matches a pattern of a file; the setting [`exclude`](#settings) does so for every upgrade (eopkg: `/etc/eopkg/blacklist`); `--from REPO` (may be repeated, here and below: those, the first asked first) takes the versions that repository has and leaves the others out (`-i --repository=URL`; eopkg: `upgrade --repository`; here `--repository` is the global option) |
| `downgrade PACKAGE [VERSION]` | — | `xbps-install -f` of an older version, the one given or the newest one older than the one installed, from the repositories, the cache (signed) or the files slxbps kept, as `history --takeback` goes back: marks kept, `--hold` to stay there; one operation of the history (`dnf downgrade`, Arch's `downgrade`) |
| `fetch` (`fc`) | `fetch` (`fc`) | `xbps-install -D` into a directory, with all that the packages depend on, installed here or not; `--no-deps` the packages named alone, as eopkg does; the packages of a local repository, which XBPS does not download, are copied there, as eopkg does; `--from REPO` from that repository alone (eopkg: `--repo`), or from those given |
| `export` | — | the packages asked for, their marks, the dependencies on hold or locked, the repositories (a password as `***`), the alternatives chosen, as a file for `import` (`dnf repoquery --userinstalled`, `apt-mark showmanual`) |
| `import FILE` | — | `xbps-install` of those missing, in one transaction, then `xbps-pkgdb -m manual/auto/hold/repolock`, `xbps-alternatives -s`; removes nothing, adds no repository (it says which are missing); one operation of the history; `-n` the plan |
| `hold`, `unhold` | — | `xbps-pkgdb -m hold`, `-m unhold` |
| `mark` | — | `mark auto PACKAGE`, `mark manual PACKAGE`: `xbps-pkgdb -m auto`, `-m manual` |
| `repolock`, `repounlock` | — | `xbps-pkgdb -m repolock`, `-m repounlock` |
| `search` (`sr`) | `search` (`sr`) | `xbps-query -Rs`; `-i` only the installed, `-e` a regular expression, `-p PROP` in that property (one a run), `--name` a piece of text in the name or version only (eopkg: `--name`), `--description` in the description only (eopkg: `--summary` and `--description`; XBPS has one line); several patterns list only what each of them finds, as eopkg's `search font mono`; `--from REPO` only that repository (eopkg: `search --repository`; here `--repository` is the global option); a version that two repositories have is listed once, where XBPS lists it first |
| `needs-restart` (`nr`) | — | reads `/proc/*/maps`: the processes that still run code (an executable mapping) from a file of `/usr`, `/opt`, `/lib*`, `/bin`, `/sbin` that is gone, with the package that has it now and, under slinit, the service of each (`slinitctl whoami`), and whether the running kernel's modules are gone while others are installed (a reboot); as root all processes, otherwise the user's. Not with `-r`; status 1 where `/proc` is not mounted |
| `provides` (`pv`) | — | `xbps-query -Rs --regex --property=provides` (`shlib-provides` for a library): the packages that have a command, a library or a virtual package, matched whole, from the indexes alone, a package from the first repository that has it; `-i` the installed ones; `--hint` the line for a command the shell did not find (see [below](#a-command-not-found)) |
| `search-file` (`sf`) | `search-file` (`sf`) | `xbps-query -o`; `-a` in the repositories, `-e` a regular expression; several paths in turn, as eopkg; one that no package has is said, status 2; `-q` the names of the packages only (eopkg: `--quiet`) |
| `info` | `info` | `xbps-query`, of the repositories when not installed; `-p PROP,...` those properties only; `-s` one line a package, `pkgver - description` (eopkg: `--short`); `--from REPO` the package as that repository has it (eopkg: `--repo`) |
| `depends` (`deps`) | — | `xbps-query -x`; `--full` the whole tree (`--fulldeptree`), or status 19 and which dependency nothing satisfies; `-t` that tree drawn, each package under what needs it, from the package database or the indexes (pactree); `--graph` that tree for Graphviz (`xbps-dgraph -f`) |
| `rdepends` (`rdeps`) | — | `xbps-query -X`; `-t` the whole tree of what depends on it, and on those, drawn: what goes with it and through what; from the indexes with `-a` (an index of their dependencies made once: glibc, 74505 lines, in a second) |
| `graph` | — | reads the package database and the indexes: the installed packages with their dependencies as one graph for Graphviz, or those named and all they need; `--reverse` all that needs them; `-o FILE` (pacgraph, debtree; `depends --graph` is `xbps-dgraph`'s, of one package) |
| `files` (`fl`) | — | `xbps-query -f`; of a virtual package, of the one that provides it; `-s` the files with their sizes, the largest first, and the sum (eopkg: `info --files --sort-by size`); `-l` the files and links with type, size, SHA256 and target, `--sort-by path`, `size` or `type` (eopkg: `info --files`) |
| `show-file` (`cat`) | — | `xbps-query --cat=FILE`: the file as the package has it, not the one on disk |
| `blame` (`bl`) | `blame` (`bl`) | maintainer, when built, source revisions, repository, when installed, changelog |
| `versions` (`vs`) | — | the versions of a package that can be had, newest first: installed, in which repositories, in the cache (with a signature that stands or not, or damaged), kept by slxbps (`dnf list --showduplicates`, `apt policy`) |
| `why` | — | reads the package database: on request or as a dependency, and of what |
| `list-installed` (`li`) | `list-installed` (`li`) | `xbps-query -l`, `-m`, `-H`, `-O`, `--list-repolock-pkgs`; `-a` the dependencies, `--from REPO` what came from a repository, `--unavailable` what no repository has any more, `-s` by installed size, `-i` a table of version, why installed, hold and lock, date and repository (eopkg: `--install-info`), `--date` by when each was installed or last updated (eopkg: `list-newest`, for what is installed), `--needed-by` each with the nearest package asked for that needs it and what is between (eopkg: `list-installed --automatic` names the parent), `-l` describes each: what it is, its homepage, its changelog URL (eopkg: `--long`) |
| `list-available` (`la`) | `list-available` (`la`) | `xbps-query -Rs ''`; `-U` only what is not installed at that version; `list-available REPO...`, by their names in `list-repo` or their URLs, only those repositories' (`-i --repository=URL...`), as eopkg; `-l` describes each from the index: what it is, its homepage, its changelog URL (eopkg: `--long`) |
| `list-upgrades` (`lu`) | `list-upgrades` (`lu`) | `xbps-install -un`, as a table, with what there is to download and what the disk has more or less afterwards; `--sync` runs `xbps-install -S` first, which a dry run does not do; `-l` describes each package that comes: its short description, homepage and changelog URL, from the index (eopkg: `list-upgrades --long`); `-i` adds, for each package installed, why it is there, hold and lock, when and from which repository, from the package database (eopkg: `list-upgrades --install-info`); `--from REPO` what `upgrade --from REPO` would do; `-x PKG` and `--exclude-from FILE` what `upgrade` with them would do |
| `list-newest` (`ln`) | `list-newest` (`ln`) | what the repositories did not have, or had at another version, before their indexes were last fetched; `-l N` the last N times, `--since DATE` every time from that day on (eopkg: `list-newest --since`), `--new` without the new versions; `list-newest REPO...`, by name in `list-repo` or URL, only what came to those, as eopkg. slxbps [remembers](#what-is-new) what they had |
| `list-pending` (`lp`) | `list-pending` (`lp`) | packages unpacked and not configured, or half removed |
| `merge-conf` (`mc`) | — | the configuration files with a `FILE.new-VERSION` that XBPS left beside them: `diff -u` of each, then keep yours, use the new one (yours kept as `FILE.old`, the file replaced at once), or leave both; `-k` / `-u` for all without asking (pacdiff, etc-update) |
| `configure-pending` (`cp`) | `configure-pending` (`cp`) | `xbps-reconfigure -a`; with packages, `xbps-reconfigure PACKAGE...` (`-f` to run a configured one again, `-x` their dependencies too); `-i PACKAGE` leaves one out of all |
| `check` | `check` | `xbps-pkgdb -a`, or the packages named; `--only files,dependencies,alternatives,pkgdb` some of the checks (`--checks`); `--reinstall` installs again, at their version and build, those whose files fail it, and checks them again; `--conf-files` lists the configuration files changed since installation (eopkg: `check --config`; here `--config` is the global option, and `check --config PACKAGE` is refused with the name of this one); `--cache` holds the downloaded packages against their signatures and the indexes |
| `rebuild-db` (`rdb`) | `rebuild-db` (`rdb`) | puts back a package database that is missing or cannot be read, from the copy kept after each operation; eopkg makes its indexes again from the metadata of each package, which XBPS does not keep |
| `repack` | — | makes a package file of an installed version out of its files, where there is none to go back with; `upgrade --repack` does it for what is replaced |
| `delete-cache` (`dc`) | `delete-cache` (`dc`) | removes what no repository has and the history does not need; `-a` is `xbps-remove -O`, `-a -U` is `-OO`; `--keep-newest N` spares versions |
| `alternatives` (`alt`) | — | `xbps-alternatives -l`; `--package PACKAGE` the groups of one package (`-l PACKAGE`); `--available` those of the packages of the repositories (`-R -l`), status 1 when none has the group; `--set PACKAGE` runs `-s` |
| `update-repo` (`ur`) | `update-repo` (`ur`) | `xbps-install -S`, recorded in the history when an index changed; `update-repo REPO...`, by name in `list-repo` or URL, only those (`-i --repository=URL`), as eopkg; `-f` fetches every index whole again, as eopkg's `--force` (the copies are dated to the epoch, and get their date back where the fetch fails) |
| `list-repo` (`lr`) | `list-repo` (`lr`) | reads `xbps.d` |
| `add-repo` (`ar`) | `add-repo` (`ar`) | writes `xbps.d`; `-S` fetches its index at once, as eopkg does |
| `remove-repo` (`rr`) | `remove-repo` (`rr`) | writes `xbps.d`; several at once, as eopkg |
| `enable-repo` (`er`), `disable-repo` (`dr`) | the same | write `xbps.d`; several at once, as eopkg: when one named is not there, none is changed |
| `repo-priority` (`rp`) | `repo-priority` (`rp`) | writes `xbps.d` |
| `list-keys` (`lk`) | — | reads `/var/db/xbps/keys`: the repository keys that were accepted, and which repositories each signs |
| `remove-key` (`rk`) | — | removes a file of `/var/db/xbps/keys` |
| `index` (`ix`) | `index` (`ix`) | `xbps-rindex -c`, `-a`, and with `--remove-obsolete` `-r`, with `--sign-key` `-s` and `-S`: one command for a directory of packages; `--compression FORMAT` is that tool's, for each run that writes the index (eopkg: `--compression-types`) |
| `history` (`hs`) | `history` (`hs`) | its own record; `-t` runs `xbps-install -f`, `xbps-remove`, `xbps-pkgdb -m`; `-p NAME` the operations that changed one package (`dnf history list NAME`); `--type`, `--after DATE`, `--before DATE` only those of a kind or a time; `--long` each with the packages it changed, as eopkg prints them |
| `config` (`cfg`) | — | reads `xbps.d` as XBPS does, and shows what it comes to: directories, architecture, `syslog`, `bestmatching`, `keepconf`, the repositories in order, `ignorepkg`, `noextract`, `preserve` |
| `status` (`st`) | — | reads the package database, the indexes, the cache and the record; `xbps-install -un` for the upgrades |
| `help` (`?`) | `help` (`?`) | |

As eopkg will not remove what is in `system.base` without
`--ignore-safety`, `remove`, `autoremove`, `remove-orphans` and
`history --takeback`/`--undo` refuse to remove what the system needs
to work, and say which packages and why, and so do `install` and
`upgrade` for the packages a new one replaces: the base meta packages
installed (`base-system`, `base-minimal`, `base-container`,
`base-chroot`, `base-voidstrap`, `sunlight-base`) with everything they
depend on, `xbps` or `slxbps` (one goes where the other comes in its
place), `slinit`, and on the running system the package of
the kernel that runs. A package needed only as a provider of a virtual
package (`awk`, by `gawk` or `mawk`) may go while another provides it,
and so of each virtual package it provides. Going back, what a base
meta package needs is asked of the state gone back to: there it had
the versions it had, which needed none of what goes.
`--ignore-safety` removes them all the same. What would go is what a
dry run of `xbps-remove` or `xbps-install` says; a root without
any of these packages is not asked.

A package may come with a notice: a file of
`/usr/share/slxbps/notices` named as the package, put there by another
package. `install` and `upgrade` print it before XBPS asks, when a dry
run of `xbps-install` says the package is installed anew (an update
says nothing); a dry run prints it after the plan. Sunlight's
`slinit-services` has one for `runit-void`: slinit is the init, and
installing runit-void does not change that. A notice is plain text of
at most 16 KiB: control characters are shown as `?`, and a longer one is
cut. A root without the directory is not asked.

What eopkg has and this command does not, because XBPS has nothing
under it: components (`list-components`, `-c`), delta packages
(`delta`), building (`build`, `emerge`: that is `xbps-src`).

A mistyped command is answered with the nearest one, a prefix with the
commands it begins. A command of eopkg that slxbps has not (`clean`,
`list-components`, `delta`, `build`, `emerge`, and their
short names) is answered with why, and with what comes nearest. So
are options: a mistyped one with the nearest, one of eopkg's with the
name it has here (`--reinstall` is `--force`, `--bypass-update-repo`
`--no-sync`, `--fetch-only` `--download-only`, `--destdir` `--rootdir`,
`--yes-all` `--yes`, `--repo` `--from`, `--output-dir` `--output`,
`--explicit` `--manual`, `--retry-attempts` `--retry`, `search
--summary` `--description`, `--installdb` `--installed`,
`remove --ignore-dependency` `--force-revdeps`, `--ignore-comar`
`--unpack-only`, `--xml` `--json`), its letter too (`-D`, `-b` of
`upgrade`, `-F` of `info`). One that XBPS has nothing under
(`--component`, `--security-only`, `--download-workers`, `--ignore-package-conflicts`, `install
--exclude`, ...) is answered
with why. The name of a repository given to `--repository`, which takes
a URL or a directory here, is refused with the command that asks that
one alone (`upgrade --from NAME`, `list-available NAME`). So is one given
to `-r`, which is `--repository` in eopkg and `--rootdir` here, unless a
directory of that name is there; a new root directory named as a
repository is written as a path (`-r ./NAME`). Nor is a component after a
command's `-c`, which is `--component` in eopkg and `--cachedir` here:
`upgrade -c system.base` upgraded every package. That is a name of lower
case words joined by dots, when nothing of that name is there; a new
cache directory named so is written as a path (`-c ./NAME`), and any
other name (`-c pkgcache`) is one as it is. Nor is a number after `-R`, which is
`--retry-attempts` there and `--repository` here. An empty root directory
(`-r "$ROOT"` in a script, the variable not set) is refused: the tools
take it for `/`, C and Go alike. So is an empty one of `-C` or `-c`. A command that changes the
system, run by a user who may not write where it changes, says so before it asks or does anything.

## Coming from apt, dnf or pacman

The usual tasks, side by side. The slxbps column is what this command
takes; `slxbps help COMMAND` says which xbps tool runs behind it.

| Task | apt (Debian) | dnf (Fedora) | pacman (Arch) | slxbps |
|---|---|---|---|---|
| Fetch the repository indexes | `apt update` | `dnf makecache` | `pacman -Sy` | `slxbps update-repo` |
| What an upgrade would change | `apt list --upgradable` | `dnf check-update` | `pacman -Qu` | `slxbps list-upgrades -S` |
| Upgrade everything | `apt full-upgrade` | `dnf upgrade` | `pacman -Syu` | `slxbps upgrade` |
| Install | `apt install X` | `dnf install X` | `pacman -S X` | `slxbps install X` |
| Install again | `apt reinstall X` | `dnf reinstall X` | `pacman -S X` | `slxbps install -f X` |
| Remove | `apt remove X` | `dnf remove X` | `pacman -R X` | `slxbps remove X` |
| Remove, with the dependencies nothing else needs | `apt remove --auto-remove X` | `dnf remove X` | `pacman -Rs X` | `slxbps autoremove X` |
| Remove what nothing needs | `apt autoremove` | `dnf autoremove` | `pacman -Rns $(pacman -Qdtq)` | `slxbps remove-orphans` |
| Search | `apt search W` | `dnf search W` | `pacman -Ss W` | `slxbps search W` |
| About a package | `apt show X` | `dnf info X` | `pacman -Si X` | `slxbps info X` |
| Its files | `dpkg -L X` | `rpm -ql X` | `pacman -Ql X` | `slxbps files X` |
| Which package has a file | `dpkg -S /path` | `rpm -qf /path` | `pacman -Qo /path` | `slxbps search-file /path` |
| Which package has a command | `apt-file search bin/C` | `dnf provides '*/bin/C'` | `pacman -F C` | `slxbps provides C` |
| What is installed | `apt list --installed` | `dnf list --installed` | `pacman -Q` | `slxbps list-installed` |
| Why it is installed | `aptitude why X` | `dnf repoquery --installed --whatrequires X` | `pacman -Qi X` | `slxbps why X` |
| What depends on it | `apt rdepends X` | `dnf repoquery --whatrequires X` | `pacman -Qi X` | `slxbps rdepends X` |
| Keep at its version | `apt-mark hold X` | `dnf versionlock add X` | `IgnorePkg` in pacman.conf | `slxbps hold X` |
| Mark as a dependency, or as wanted | `apt-mark auto X`, `manual` | `dnf mark dependency X`, `user` | `pacman -D --asdeps X`, `--asexplicit` | `slxbps mark auto X`, `manual` |
| The operations done, and undo the last | — | `dnf history`, `dnf history undo last` | — | `slxbps history`, `slxbps history --undo` |
| Back to an earlier state | — | `dnf history rollback N` | — | `slxbps history --takeback N` |
| Undo one operation, keep the later ones | — | `dnf history undo N` | — | `slxbps history --revert N` |
| The versions there are | `apt policy X` | `dnf list --showduplicates X` | — | `slxbps versions X` |
| An older version | `apt install X=1.2` | `dnf downgrade X` | `pacman -U` a cached file | `slxbps downgrade X [1.2_1]` |
| The installed set, to another machine | `apt-mark showmanual` | `dnf repoquery --userinstalled` | `pacman -Qqe` | `slxbps export`, `slxbps import FILE` |
| Check the installed files | `debsums` | `rpm -Va` | `pacman -Qkk` | `slxbps check` |
| What still runs replaced files | `needrestart` | `dnf needs-restarting` | — | `slxbps needs-restart` |
| Empty the package cache | `apt clean` | `dnf clean packages` | `pacman -Sc` | `slxbps delete-cache` |
| Add a repository | a file in `sources.list.d` | `dnf config-manager addrepo` | `[name]` in pacman.conf | `slxbps add-repo NAME URL` |

Two things XBPS does its own way. An upgrade updates the `xbps`
package alone first when a new version of it is there, and then
the rest: `slxbps upgrade` runs both. A package is taken from the first
repository that has it, whatever the version in the others: the order is
that of `slxbps list-repo`, and `slxbps repo-priority` changes it.

## A command not found

`/usr/share/slxbps/command-not-found.sh` makes bash and zsh say which
package has a command they did not find. Add it to `~/.bashrc` or
`~/.zshrc`:

```sh
. /usr/share/slxbps/command-not-found.sh
```

```
$ htop
htop: command not found; "slxbps install htop" installs it
$ emacs
emacs: command not found; it is in emacs, emacs-gtk3, emacs-pgtk and emacs-x11: "slxbps install PACKAGE" installs one
```

It runs `slxbps provides --hint`, which reads the commands that the
repository indexes list for every package (`cmd:NAME`), as they were
last fetched: no network and no root, about 0.2 s with two
repositories. When nothing has the command, the shell's own message is
printed. A command that an installed package has, out of `PATH` or
not the alternative chosen, is said to be so. Either way the status is
127.

## Upgrading a server

The commands that go with an upgrade, in the order they are needed:

1. `slxbps status` — what is installed, the repositories and how old
   their indexes are, the upgrades known, the history, the programs
   still running replaced code and the configuration files to merge.
2. `slxbps list-upgrades -S --long` — the indexes fetched, then each
   package that changes, with its description, home page and change
   log, as the index has them.
3. `slxbps upgrade --repack` — the upgrade; `--repack` first packs
   again each installed version that no package file of the cache
   has, so that going back never needs the network. What the system
   needs is not removed without `--ignore-safety`. The operation is
   recorded, and on a terminal it says afterwards which programs,
   newly, still run what was replaced.
4. `slxbps needs-restart` — those programs: the process, its
   command, the files, the packages, and the slinit service it runs
   under, with the `slinitctl restart` that restarts it; whether the
   running kernel is gone and a reboot is needed. As root, or the
   list is partial and says so.
5. `slxbps merge-conf` — the configuration files that were changed
   here and that the package changed too: XBPS kept yours and wrote
   its new version beside it. Each is shown as `diff -u` and asked
   about; `--use-new` or `--keep` for all.
6. If it went wrong: `slxbps history` lists the operations, and
   `slxbps history --undo` goes back to the state before the last
   change; `slxbps -n history --undo` says first what it would do.

Each has `--json`, for a script or a monitoring check:
`slxbps --json needs-restart` and `slxbps --json status` give the
same in one object.

## A limit for the downloads

`slxbps -L 500 upgrade` downloads no faster than 500 KB (of 1024 bytes)
a second, all its downloads together; `bandwidth-limit=500` in the
[settings](#settings) does so each time, and `-L 0` leaves it out for
one run. It is for the commands that may fetch an index or a package.

XBPS has no limit of its own, and the tools are not changed: they take a
SOCKS proxy for every connection they make, and for the time of the
command slxbps is that proxy, on 127.0.0.1, with a password only the
tools it runs are given. A process of its own does that, which `ps` shows
as `slxbps-relay`: a tool goes on when slxbps is killed (see
[History](#history)), and so do its downloads and their limit. The
process ends with the command, or with the tool that outlived it. It passes on what comes from the server at the
speed it was told. An `https` connection stays encrypted between the
tool and the server; signatures and hashes are checked as ever; a proxy
that the environment names (`HTTP_PROXY`, `SOCKS_PROXY`) is used as it
would have been, and so are `FORCE_IPV4`, `FORCE_IPV6` and
`FETCH_BIND_ADDRESS`. A server that cannot be reached is the same error
and status as without the limit, but for two that SOCKS has no word for,
whose reason slxbps gives, once for each host: of a name that has no
address the tool says `No route to host`, and slxbps `HOST: No address
record`; when `FORCE_IPV4`, `FORCE_IPV6` or `FETCH_BIND_ADDRESS` leave no
address to try, the tool says `Network is unreachable`, and slxbps `HOST:
Non-recoverable resolver failure`. An index that `--memory-sync` has
slxbps itself read is not limited.

The scripts of the packages inherit that `SOCKS_PROXY`, password
included: the tools hand their environment on, and slxbps cannot take it
out in between. It is good for the time of the command only. After it
the port is anybody's: a program that a script left running, and that
uses the variable, is refused, or talks to whoever listens there by then,
who sees the names it asks for and what it sends without TLS. A service
is to be started by the service manager, which has an environment of its
own.

Another user of the machine can connect to that port too: a TCP port on
the loopback is open to everybody on it. Without the password nothing is
passed on. Who has not said it is closed after a second, and there are
never more than 256 such connections: with one more, the oldest that the
kernel says is another user's goes, and never a tool's for it. Where the
kernel does not say whose a connection is (no `sock_diag`, in some
containers), the oldest of all goes, after 50 ms at the least; a tool
needs a few. What remains: a local user who connects without a pause can
make the tools wait for their turn, or, with thousands of connections
waiting at once, have one tried again or fail. `-L 0` downloads without
the port, and so does a command where no limit is set.

Where that process cannot be started (no `/proc` in a chroot), slxbps
does it itself, which `-v` and `-d` say. Killed then, it leaves the tool
without a proxy: the downloads fail, and until the tool ends the port is
anybody's, as above. The same is so when `slxbps-relay` itself is killed,
on a kernel older than 5.3, and when slxbps is killed in the instant
after it started the tool, before `slxbps-relay` was told of it.

## The same packages on another system

`slxbps export > packages.txt` writes the packages asked for, with
their marks, the repositories and the alternatives chosen:

```
# slxbps export, 2026-12-09 21:28 UTC: 59 packages asked for.
# "slxbps import FILE" installs them, with their marks, on another system.
repository https://repo-default.ionutnechita.ro/current
package NetworkManager
package tree hold
package oniguruma repolock automatic
alternative vi nvi
```

On the other system, `slxbps -n import packages.txt` says what would
be done, and `slxbps import packages.txt` does it: what is missing is
installed in one transaction, and the marks are set. A package there
that the file does not name stays; a repository the file names and
that system has not is said, and not added (`slxbps add-repo` asks
about its key). The import is one operation of the history:
`slxbps history --undo` takes it back.

## A repository of one's own

`eopkg index` makes the index of a directory of packages. XBPS has
`xbps-rindex`, with a mode for each step: add files, drop from the
index what is gone, remove the files the index left behind, sign the
repository, sign packages. `slxbps index DIR` looks at the directory
and does what it needs:

```
$ slxbps -n index /srv/repo            # what would be added and dropped
$ slxbps index /srv/repo               # add what is new or newer, drop what is gone
$ slxbps index --remove-obsolete /srv/repo
$ slxbps index --sign-key key.pem --signed-by "Me <me@example.org>" /srv/repo
# slxbps add-repo mine /srv/repo
```

What it does is what `xbps-rindex` would, by that tool's rules: a
package is what its properties say, a file is added when it is newer
than what the index or the stage has (a version that reverts a later
one counts as the newer), and what the index names without a file is
dropped first, looked up as `xbps-rindex -c` looks it up: in the index
merged with the stage. A file rebuilt under the same version, whose
SHA-256 is not the one indexed, is dropped (`-c -C`) and added again.
When files of one package follow each other (a newer one, then one
that reverts it), all are given to `xbps-rindex -a` in that order, and
the one it ends with is shown; a chain that ends at the version
already indexed is not run. `--remove-obsolete` then looks at the index as it has
become, names every file of the architecture that it does not name,
which are the files `xbps-rindex -r` removes (a file that is no
package among them, and an empty directory named as one), and removes
them after a question.

With `--sign-key` the key is read before anything is changed, the
repository is signed, and so is every package the index names that
has no signature made with that key: one with none, one signed with
an earlier key, one whose file was replaced since. A key of less than
1024 bits is refused: `xbps-install` verifies nothing with one, and so a
signature made with it counts as none here. So is a name for
`--signed-by` with a control character in it, a line break say:
`xbps-rindex` takes it, and `xbps-install` does not import the key of
such a repository.

`--compression FORMAT` writes the index compressed with `none`, `gzip`,
`bzip2`, `lz4`, `xz` or `zstd`, the format `xbps-rindex` uses when not
told. That tool writes the index only when it has something to add,
drop or sign; where the format alone is to change, slxbps has it add a
package the index has once more (`-f -a`). Give the option each time: a
later run without it that changes the index writes `zstd`.

The index is that of the architecture `xbps-rindex` works for, this
machine's or `XBPS_TARGET_ARCH`: one run for each architecture the
directory has packages of. Nothing of the system is touched: no lock
is taken, no operation is recorded, `-r` and `-C` mean nothing to it,
and a user who can write to the directory can run it.

At the end the directory is looked at again, and the sum is of what
is different. Packages `xbps-rindex` holds in the stage (one that
changes a shared library, until what needs the old one is rebuilt
there) are said. The status is 1 when something is not as it should
be: a file that is no package, a file not named as the package it
holds (`xbps-rindex` would drop it from the index at the next
cleaning), or, in a signed repository, a package without a signature
that stands with the repository's key, which a system fetching from
it would refuse. `-n` ends with that status too.

## Package files

`eopkg install ./foo.eopkg` installs a file. XBPS installs from
repositories only, so `slxbps install ./foo-1.0_1.x86_64.xbps` makes
one: a temporary directory with a link to each file given, indexed
with `xbps-rindex -a`, put before every other repository for that one
run of `xbps-install` and removed after it. Files and names can be
mixed, and what a file depends on comes from the repositories or from
another file on the same command line.

A package file can be asked about before it is installed, the same
way: `slxbps info ./foo-1.0_1.x86_64.xbps` shows what the package says
of itself, `files` lists what it would put on the system, `depends`
what it needs, `show-file` prints a file of it. Where such a package
"comes from" is shown as the file.

- What the file is, its package and version and architecture, is read
  from the properties inside it; the name of the file is not asked. A
  file for another architecture, a file that is not a package, one
  whose version or architecture has other characters than letters,
  digits and `. _ + -`, and two files of one package are refused
  before anything runs.
- **No signature is asked of a file**, as XBPS asks none of the
  packages of a local repository. A file is as trustworthy as where
  you got it from; packages of the remote repositories keep being
  verified.
- When the installed package is newer than the file, slxbps refuses
  and says so (`xbps-install` would report "already installed" and
  succeed); `--force` installs the older one.
- The package database records the temporary directory as the
  repository the package came from. `repolock` on such a package
  would tie it to a directory that is gone. As root it is made where
  `TMPDIR` says, or else in `/tmp`, only when no other user can put
  something else in its place; slxbps says so and stops otherwise.
- slxbps keeps what it installed: a copy of the file is made in
  `/var/db/slxbps/files` before the installation, the copy is what is
  installed, and it stays there, under the name the package has, when
  it is what got installed: the package database then has that
  version with the hash of the copy. That holds when the transaction
  failed later, too; it does not hold for a file of a version that
  was installed already, which XBPS does not install again without
  `--force`. If the copy cannot be made, nothing is installed.
  `history --takeback` goes back to that version with the copy, on
  the same word it was installed on, whatever became of the file you
  gave; a cached package of that version with a valid signature comes
  before it. `delete-cache` removes the copies that no state of the
  record needs, and `delete-cache --all` all of them; both clear
  copies that an interrupted installation left half made.

## Exit status

`0` on success, `64` for a command line that is wrong (unknown command
or option, a missing argument), `1` when slxbps itself fails. When a
tool fails, its status is passed on unchanged: an `errno` value, as
XBPS returns (`2` no such package, `19` unresolved dependencies, `16`
the `xbps` package must be updated first, and so on). A tool that a
signal ended gives `128` plus its number. When `slxbps` had that signal
too (Ctrl-C, or one sent to `slxbps`, which passes it on), the command
ends with that status and starts no other tool: `info a b c` does not go
on with `b`. Only the marks that were taken off for the command are put
back, and an operation that changed packages is in the history. A tool
that was ended by a signal of its own does not stop the command.
`status` ends the same way when it is told to stop while the upgrades
are worked out, after the tool, and shows what that said. A hangup or an interrupt (SIGHUP,
SIGINT) that slxbps was started to ignore (`nohup`, a background job
of a script) is ignored by the tools it runs too; for SIGQUIT and
SIGTERM the Go runtime does not keep that.

An answer that is not whole is no success either. The status is `1` when

- a command that only reads cannot write its output, to a full disk
  say: `write error`. An operation that changed packages keeps its own
  status, and what an xbps tool writes itself is not covered.
- a mark (`hold`, `mark`, `repolock` and their opposites) or the state
  that `configure-pending` sets is not in the package database
  afterwards: the tools end with `0` when it could not be written.
- `needs-restart` runs where `/proc` is not mounted, in a chroot say: no
  process was looked at.
- `check --conf-files` cannot read the list of files of a package that
  has configuration files; the other packages are listed all the same.

A name is the same package to every command that shows one: the
installed package of that name; else the one of the repositories, as
`xbps-query -R` finds it; else, for a virtual package (`awk`), the
installed package that provides it, and then one of the repositories
that does. With `--available` the installed ones are left out. A
version of a virtual package (`awk-1.0_1`) is one that a package
provides, as it is written.

A package name that is not found, by `install`, `remove`, `info`,
`depends`, `why`, `check` and the others that take one, gets after
the error the names it is close to: one or two letters off, or two
swapped, more for a longer name; the installed ones for what must be
installed, those of the repositories too otherwise.

```
$ slxbps install pyhton3
ERROR: Package 'pyhton3' not found in repository pool.
slxbps: pyhton3: did you mean python3, python or python2?
```

## JSON

What slxbps prints for people, tables and sentences, is not meant to
be parsed and may change. With `--json` the commands that list
something print one JSON document instead, and nothing else on
standard output; diagnostics stay on standard error and the exit status
is the same. An empty result is `[]`. A command that takes several names
(`info`, `blame`, `why`, `provides`, `search-file`, `check`, `check
--conf-files`) gives those that are something; one that is not is said on
standard error, and the status is 2, or that of a check that failed. With
none left the document is `[]`: the status tells it from a check that
found nothing wrong. When the package database or the configuration
cannot be read there may be no document at all, only the message and the
status. Fields are not renamed or
removed once released; new ones may be added.

| Command | Result |
|---|---|
| `list-installed` (with `-m`, `-H`, `-o`, `--repolocked` too) | list of `{name, version, pkgver, state, automatic, hold, repolock}` |
| `list-installed -i` | the same with `install_date` and `repository`, each empty when the package database has none |
| `list-pending` | the same, for packages not in the `installed` state |
| `search PATTERN` (with `-i`, `-e`, `--name` too), `list-available` (with `-U` too) | list of `{name, version, pkgver, installed, description}`; `installed` says whether that version is the one installed; with `list-available --long`, `homepage` and `changelog` too, each left out when the package has none |
| `list-upgrades` | list of `{name, installed, new, action, repository, download_size, installed_size}`; `installed` is empty for a package that would be installed; the sizes, in bytes, are those of the new package: what is fetched (0 from a local repository or when the cache has it) and what it takes installed; with `--long`, `short_desc`, `homepage` and `changelog` too, each left out when the package has none; with `--install-info`, `install_info`, the package installed as `list-installed --install-info` gives it, left out for one that is not installed. When there is no upgrade because it needs packages that are left out of it, the status is that of the tool and in place of the list there is `{error, excluded: [{package, needed, by}]}`: `needed` is the dependency, `by` what leaves the package out |
| `list-repo` | list of `{name, url, enabled, order, file, managed}`; `order` is the place among the enabled ones, 0 when disabled; `managed` is false for a repository that an `include=` brings in |
| `history`, `history -l N`, `--type`, `--after`, `--before` | list of operations |
| `provides NAME...` | list of `{name, kind, pkgver, installed, repository}`; `kind` is `command`, `library` or `virtual`; `repository` is left out when there is none |
| `check` (with packages, `--only` too) | list of `{package, pkgver, kind, file, dependency, group, message}`, empty when all is well: `kind` is `missing`, `changed` or `unreadable` for a file, `link` for a symbolic link broken or changed, `dependency` for one that is not satisfied, `alternative` for a group whose link is wrong, `metadata` for the package's list of files, or `other`; `file`, `dependency` and `group` are there where the kind has one; `message` is the line of `xbps-pkgdb`. The status is that tool's |
| `blame PACKAGE...` | list of `{pkgver, source, maintainer, build_date, install_date, source_revisions, repository, homepage, changelog}`, each left out when the package does not say; `source` is `installed` or `repository` |
| `alternatives` (of a group, `--package` too) | list of `{group, current, packages: [{package, links: [{link, target}]}]}`, by group; with `--available` a package has its `pkgver` too |
| `check --cache` | list of `{file, pkgver, state, repository, size}`, `state` being `verified` (a signature made with an accepted key of a configured repository), `matches` (the SHA-256 an index has for that version), `unknown` (no signature, and no index names the version), `failed` (a signature that does not stand, whatever an index says) or `unreadable`; `repository` the one whose key or index vouched for the file |
| `check --conf-files` | list of `{file, package, pkgver, state, new}`, `state` being `changed`, `missing`, `unreadable`, or `unchanged` for a file listed only for what waits beside it; `new` the `<file>.new-<version>` files XBPS left for merging |
| `history --since N` | `{installed, upgraded, downgraded, rebuilt, removed, configured, marked}`: what changed between the state after operation N and now |
| `history --package NAME` | list of `{id, date, type, status, command, name, change, old, new, marks}`, oldest first: `change` is `installed`, `upgraded`, `downgraded`, `rebuilt`, `removed`, `configured` (it was unpacked), `marked` or `present` (the oldest entry read, of which what it changed is not known: a snapshot that starts the record, the oldest left by `--keep`, the first after entries that cannot be read; the package was there), `old` and `new` pkgvers, each left out where there is none, `marks`, there only for `marked`, and for `configured` when marks changed too (`hold`, `unhold`, `repolock`, `repounlock`, `automatic`, `manual`, a state `a -> b`) |
| `search-file PATH...` | list of `{pattern, package, pkgver, path, type, target}`: `type` is `file`, `link` or `configuration`, `target` there for a link (` -> ` in a path's own name reads as a link) |
| `versions PACKAGE` | list of `{pkgver, installed, repositories, cache, signed, kept, damaged}`, newest first: `cache` and `kept` the files, or empty; `signed` whether the cache's file has a signature by a key of a repository in use; `damaged` those of the files that cannot be read to their end, which are not installed |
| `export` | `{repositories, packages: [{name, hold, repolock, automatic}], alternatives: [{group, package}]}` |
| `list-installed --size` | the list of `list-installed`, each with `installed_size` in bytes, the largest first |
| `list-installed --date` | the list of `list-installed`, each with `install_date` as the package database has it (`2026-12-08 13:40 EET`, or empty), the latest first |
| `list-installed --needed-by` | the list of `list-installed`, each with `needed_by`: from a requested package down to the one that needs this one directly, as `why` has it without the package itself; the nearest only; empty when none needs it |
| `list-installed --long` | the list of `list-installed`, each with `short_desc`, `homepage` and `changelog`, each left out when the package has none |
| `history N` | one operation: `{id, date, type, status, command, packages, changes}`, the date in UTC as RFC 3339, `changes` (null where what changed is not known: a snapshot that starts a record, the oldest entry left by `--keep`, an unreadable one) with the lists `installed`, `upgraded`, `downgraded`, `rebuilt`, `removed`, `configured` (unpacked before, configured now), `marked` of `{name, old, new}`, a package whose marks changed as well being in both of the last two; of an `update-repo`, `repositories` too: a list of `{repository, before, after, packages, new, updated, gone}`, the SHA-256 of the index before (empty where there was none) and after, and the counts, null where they are not known |
| `info PACKAGE...` | list of `{pkgver, source, properties}`: `source` is `installed`, `repository`, or `file` for a package file given (its `repository` property is then the file), and `properties` the record of the package as XBPS keeps it, under XBPS's own names (`short_desc`, `run_depends`, `installed_size`, ...); not with `--files`, `--deps`, `--revdeps` |
| `needs-restart` | `{processes: [{pid, command, uid, files, packages, service}], reboot, kernel, partial, elsewhere}`: `service` left out when the init system names none: `files` the paths gone, `packages` those that have them now, `reboot` true when the running kernel's modules are gone, `partial` true when not run as root (not every process can be read, or listed under hidepid), `elsewhere` the processes of containers or other root directories that run replaced files of their own, left out |
| `merge-conf` | list of `{file, package, new, newest}`: the configuration files with new versions waiting, `newest` the one merging takes; with `--json` nothing is changed |
| `status` | `{packages: {installed, requested, hold, repolock, pending, orphans}, repositories: [{url, indexed, signed, key_accepted, key_state, remote, packages, dated}], upgrades, cache: {packages, bytes}, kept_files: {packages, bytes}, history: {operations, last, unrecorded_changes, undo: {to, versions, missing}}, settings: {repack, history_keep, download_retries, bandwidth_limit, exclude, error}, to_merge, keys: {accepted, faulty, error}, news_error, restart: {processes, reboot}}`; `restart` is what `needs-restart` would say, counted, left out for a root that is not `/`, its `processes` null when not every process could be read (not root); `keys.error` is there when the keys cannot be listed, `news_error` when the list of what came new to the repositories cannot be read (nothing more is written to it until it is put right); `key_state` is the `state` that `list-keys` gives the key of a signed repository, absent when that key was not accepted, and `key_accepted` is true only when it is `ok`; `dated` is when a remote repository last changed its index, as its server gave the time (RFC 3339, UTC), absent for a local one or one never fetched; `to_merge` counts the configuration files with a `.new-<version>` beside them; `history_keep` is 0 when every operation is kept, `bandwidth_limit` (KB a second) 0 for no limit; `settings.error` is there when `etc/slxbps.conf` cannot be understood; `upgrades` is null when it could not be worked out, `last` an operation as `history N` gives it, or null; `undo` is null when there is nothing to undo, or what it goes back to cannot be read (said on standard error), else the operation `history --undo` goes back to, how many versions that installs and how many of them are nowhere to be had |
| `depends PACKAGE` (with `-a`, `--full` too), `rdepends PACKAGE` | list of strings, the lines of the command: patterns (`foo>=1.0`) for `depends`, packages with their version for `depends --full` and `rdepends` |
| `files PACKAGE` | list of `{path, target}`, `target` being there for a link. These are the lines of `xbps-query -f`, which writes a link as `path -> target`: a file whose own name has ` -> ` in it reads as a link |
| `files --size PACKAGE` | list of `{path, size}`, the largest first: the size in bytes the file has in the package; links are left out |
| `files --long PACKAGE` | list of `{path, type, size, sha256, target}`, in the order of `--sort-by`; `type` is `file`, `configuration` or `link`, `target` is there for a link, whose `size` is 0, and `sha256` for the others |
| `config` | `{rootdir, confdir, sysconfdir, cachedir, metadir, architecture, native_architecture, syslog, bestmatching, keepconf, repositories, ignorepkg, noextract, preserve}`, the last four lists of strings |
| `list-newest` | list of `{name, version, pkgver, was, repository, noticed}`: `was` is the version before, empty for a package that was not there; `noticed` the time in UTC as RFC 3339 |
| `list-keys` | list of `{fingerprint, sha256, bits, signed_by, state, repositories}`; `state` is `ok`, `mismatch`, `too-short` or `unreadable` |
| `why PACKAGE...` | list of `{pkgver, requested, needed_by}`, `needed_by` being chains from a requested package down to this one |

The other commands refuse `--json` with status 64: what they print is
the output of an xbps tool.

```
$ slxbps --json list-upgrades | jq -r '.[] | select(.action == "update") | .name'
```

## Repositories

XBPS has no names for repositories and no command for them: a
repository is a `repository=URL` line in a file of `/etc/xbps.d` or
`/usr/share/xbps.d`, and the order they are used in is the order the
files and lines are read in. The first repository that has a package
gives it, whatever the version.

`slxbps add-repo NAME URL` writes `/etc/xbps.d/NN-repository-NAME.conf`,
`NN` being the priority (`-p`, 00 to 99, default 50; lower is earlier).
That is the order among the files of `/etc/xbps.d`; XBPS reads all of
them before those of `/usr/share/xbps.d`, so the repositories that
packages declare come last whatever the numbers.
The name of a repository is taken from the name of its file, without
the number, `repository-` and `.conf`; a second line of one file is
`NAME#2`. Every command takes the URL in place of the name. One URL is
in use through one repository at a time: when a disabled repository
and an enabled one have the same URL, the URL means the enabled one;
when it singles out none, the command asks for the name; and a
repository is not enabled beside another that has its URL.

- `list-repo` shows them in the order XBPS uses them, disabled ones
  last; `-v` adds the file of each. Repositories that a file brought in
  with `include=` are shown apart: slxbps does not edit those.
- `disable-repo` turns the line into `#slxbps-disabled repository=URL`,
  a comment for XBPS; `enable-repo` turns it back.
- A file under `/usr/share/xbps.d` belongs to a package and is never
  written to. Changing a repository declared there is done the way
  `xbps.d(5)` describes: a file of the same name in `/etc/xbps.d`, which
  XBPS then reads in its place. slxbps makes that copy, and removes it
  once it says what the system file says. Such a repository can be
  disabled, not removed or moved: to have it earlier or elsewhere,
  disable it and add its URL under a name of your own. While the copy
  is there the package's file is not read, a later version of it
  included.
- `repo-priority NAME NN` moves the line to a file of that priority.
- `add-repo` and `repo-priority` do not replace a file that exists, and
  a rewritten file keeps its mode, owner and group.
- What a repository line is, is asked of XBPS's own parser, so an
  abbreviated key (`repo=`) is seen too.
- Two repositories may have the same version of a package in builds of
  their own (Sunlight's mirror and Void's, say). A copy of one in the
  cache is then checked against the key of the other, and XBPS says
  "the RSA signature is not valid!" and removes it. slxbps says so
  after it, and that `delete-cache` removes the other copies like it:
  run again, the package is downloaded anew. A new download that fails
  the same way is the repository's fault, not the cache's.

The files are written whole, to a temporary name, synced and renamed.

### What is new

An index of XBPS says what a repository has, not since when. To say
what is new, slxbps remembers: each time it finds the index of a
repository changed, it compares it with what the repository had the
time before and writes down the packages that were not there and
those at another version, with the time. That is done after a command
of its own that fetches the indexes (`update-repo`, `upgrade`,
`--sync`) and by `list-newest` itself, which so catches up with an
index fetched by `xbps-install -S`.

```
# slxbps list-newest
PACKAGE  VERSION  WAS     NOTICED           REPOSITORY
foo      1.3_1    1.2_4   2026-12-08 14:20  https://repo-default.voidlinux.org/current
newpkg   0.1_1    -       2026-12-08 14:20  https://repo-default.voidlinux.org/current

2 packages: 1 new, 1 with a new version
```

The time is when the change was noticed, not when the repository got
the package. A repository seen for the first time has nothing new;
one that was not looked at for 180 days is forgotten and starts
again. The newest 20000 changes are kept, in
`/var/db/slxbps/repo-news`, with what the repositories had in
`/var/db/slxbps/repo-index`; removing the two starts the list anew.
Anybody may ask: what is found is shown, and written down when the
command may write there.

### Keys

A remote repository signs its index and its packages, and XBPS asks
once whether to import the key: `Fingerprint: 3d:b9:...`. The answer
is kept as a file of `/var/db/xbps/keys`, and from then on a package
is installed when its signature was made with the key its repository
declares and that key is there. No tool of XBPS lists those files or
takes one away.

```
# slxbps list-keys
FINGERPRINT                                      BITS  STATE  SIGNED BY       REPOSITORIES
3d:b9:c0:50:41:a7:68:4c:2e:2c:a9:a2:5a:04:b7:3f  4096  ok     Void Linux      1

3d:b9:c0:50:41:a7:68:4c:2e:2c:a9:a2:5a:04:b7:3f signs https://repo-default.voidlinux.org/current
```

The repositories are those enabled whose index, as last fetched,
declares the key; a key that signs none is one to ask about. `-v`
adds the SHA-256 of the key, the fingerprint XBPS shows being an MD5.
XBPS takes the key from the file named by the fingerprint and does
not check that it is that key: `list-keys` does, marks a file that
holds another one `mismatch`, and ends with status 1. So it does for
a key of less than 1024 bits, `too-short`: `xbps-install` stores such a
key when it is accepted, as the C one does, and verifies nothing with it.

`slxbps status` says of each signed repository whether its key is
among the accepted ones, and when a key file is not what it should be.

`slxbps remove-key FINGERPRINT` ends the trust in a key. Packages
of a remote repository signed with it are refused from then on (of a
local one XBPS asks no signature), those in the
cache too (going back in the history with them needs `--unverified`),
until the key is accepted again at a fetch of that repository's index.

## Running as root

slxbps runs the tools and adds what they do not do; as root it adds
no way in:

- What is installed from the cache (`history --takeback`, `check
  --reinstall`) has a signature of an accepted key, but with
  `--unverified`. A file of a cache another user may change (a `-c DIR`
  of a user's) is copied into `var/db/slxbps` first and the copy's
  signature checked, so that a file changed, or its signature taken
  away, after it was looked at is not what is installed.
- Nothing of slxbps's own state is written through a symbolic link
  another user may have made under the root directory: the command is
  refused. Its directories may be links of root's own, `/var` to
  another disk say; its files may not, whoever made the link, for they
  are replaced whole, and are not read then. `etc/slxbps.conf`, which is
  yours to write, is read through a link, but as root not through one
  that another user may have made. `--purge` removes nothing out of the root directory,
  `merge-conf` merges nothing there, and a repository file that is a
  link out of it is not written through.
- A tool in `SLXBPS_TOOLS` or found in `PATH` is run only when root
  alone may change it, the directories above it and where the links on
  the way lead (`sudo -E` keeps a user's environment). So is one beside
  `slxbps`, unless `slxbps` itself is where another user may change it
  (the one just built, in a home directory).
  The same holds for `diff`, which `merge-conf` runs, and `slinitctl`,
  which `needs-restart` asks: as root, one in `PATH` that another user
  may change is not run, and the command goes on without it.
- A password in a repository URL, all that stands before the `@` of
  its host, is `***` in the history and in what slxbps prints: its
  tables, sentences, errors and JSON, the `repository` of `info`, and
  what the tools it runs write, ``[*] Updating repository `URL' ...``,
  the question whether to import a key, the errors of a download, the
  lines of `-v` and `-d`.
  Their output passes through slxbps for that when an enabled
  repository, or a URL of the command line, has a user or a password,
  and only then. What is replaced is the text of such a URL from `://`
  to the `@`, as it is written or with its `%XX` decoded, and nothing
  else: a password of one letter leaves the other lines alone, and a
  password that something prints without the rest of the URL is seen.
  The tools print none so, those of xbps 0.60.7 included, nor one of
  `HTTP_AUTH` or of a proxy; a script of a package might. An `@` in a
  password is to be written `%40`: what follows one is taken for the
  host, and is in the name of a directory under `/var/db/xbps`.
  A repository file made with one is `0600`.
  That decides, too, what becomes of a run whose output nobody reads to
  the end (`slxbps install -y PACKAGE 2>&1 | head -1`). Without such a
  URL the tool writes to the pipe itself and is ended by it, as
  `xbps-install` is: status 141, and the transaction stops where it is.
  With one slxbps reads on, the transaction is completed and the status
  is that of the tool. Use `>FILE` where the output is not wanted, not
  `head`.
  Not hidden: what the `xbps-*` tools print when they are run by
  themselves, which is what XBPS prints; what a program that a package's
  script left running writes after the tool has ended; and what XBPS
  stores: the package database, which all may read, has the URL each
  package came from. Two more would be seen, though no tool is known to
  print them: a URL in the package database of a repository that is not
  configured any more, without `-d` (with it the database is looked at
  too); and a URL that is printed cut, or quoted in another form than as
  it is written or decoded.
  And slxbps gives a tool the URL on its command line, where `ps` shows
  it to every user while the tool runs, when it was given with `-R` or
  a repository was named to `--from`, `update-repo` or
  `list-available`. Nothing after a `?` in a URL is hidden.
- `HTTP_AUTH`, the user and password for a repository whose URL has
  none (`basic:REALM:USER:PASSWORD`), is sent by the tools to whichever
  host answers 401, the target of a redirect included, and the realm is
  not looked at. It is xbps's behaviour: with several repositories, any
  of them can ask for it.
- `XBPS_PASSPHRASE`, the passphrase of a signing key, reaches
  `xbps-rindex` when `index --sign-key` has it sign, and no other tool
  slxbps runs: it is taken out of their environment, which the scripts
  of packages inherit.
- A change the user may not make is refused before anything is asked
  or run, with what to do: "run it as root".

## History

Each operation done through slxbps that changes the packages is
recorded under `<rootdir>/var/db/slxbps/history`, one property list per
operation: number, date, the command line, the status it ended with,
and the packages afterwards with their version, build, state and marks
(installed as a dependency, on hold, locked to a repository). The build
is the hash XBPS keeps of the package's list of files, which has the
hash of each file: a version built again and installed over itself is
then a change like another, shown as `rebuilt`, and can be undone. The files
are numbered and never rewritten. They are readable by everybody, as
the package database is; a password in a URL of the command line is
replaced by `***`.

One operation of slxbps changes the packages of a root directory at a
time: it holds a lock on `<rootdir>/var/db/slxbps/lock` from before it
reads the state until after it has recorded the new one, and a second
slxbps says that it waits and waits. The tools lock the package
database themselves, for one run each; an operation here is several
runs, and without the lock two operations at once would each record
the other's change as their own. `update-repo` holds it from before it
reads the indexes, to record what it changed of them. Going back, `history --snapshot` and
`--keep`, `delete-cache`, `repack` and the commands that change the
repositories hold it too, from before they read the state, the record
or the files. Queries and dry runs take no lock. With `-r DIR` where
`DIR/var` is a link out of `DIR`, the commands that change the
repositories, which write under `DIR/etc` alone, make no lock where the
link leads and go on without one.

Where the lock file cannot be opened, slxbps does not go on as if
there were no lock: it says why and ends with 1, before anything is
run. The file as a symbolic link is such a case (it is not followed,
whoever made the link), and so is, for root, any other failure to make
or open it. Two cases go on without the lock: somebody who is not root
and may not write there, whom the tools refuse what would change the
packages (a download into a cache of their own with `-c` is theirs to
do), and a root directory on a read-only file system, where nobody
changes them.

The lock file is its owner's alone (`0600`), root's on a system: a lock
can be taken on a file that can only be read, and any user could
otherwise have root's slxbps wait for ever. One that an earlier version
made readable by all is closed by the next operation; a program that has
it open by then keeps it until it ends (`fuser` names it).

The lock is slxbps's own and ends with it: if slxbps is killed with a
signal it cannot catch while a tool runs, that tool goes on without
the lock. It is not handed down to the tools on purpose, since a
service that a package's script starts would then hold it for good.

The tool does finish. A shell that slxbps starts beside each tool that
installs or removes packages (and beside others while their output is
filtered), seen as `slxbps-keeper` at the end of its command line, holds
the outputs of the tool open, so that the tool and the scripts of
packages can still write when slxbps is gone; with a
[limit](#a-limit-for-the-downloads), `slxbps-relay` goes on too. Without `/bin/sh` or `cat`
the tool runs without it, which `-v` and `-d` say.

Changes made otherwise, by `xbps-install` directly or by the C tools,
are not missed: before recording an operation slxbps compares the
package database with the last entry, and records the difference as an
operation of type `external`. `slxbps history` says when there is such
a difference waiting.

```
$ slxbps history
NO  DATE              OPERATION  CHANGES   COMMAND
1   2026-12-08 10:52  install    +2 ~0 -0  install B
2   2026-12-08 10:53  upgrade    +0 ~2 -0  -y upgrade
$ slxbps history 2
Operation 2: upgrade, 2026-12-08 10:53:07
Command:   slxbps -y upgrade
Packages:  2 afterwards

  upgraded   A 1.0_1 -> 1.1_1
  upgraded   B 1.0_1 -> 1.1_1
```

`+` installed, `~` version changed, `-` removed, `*` marks changed, or
configured after it had been left unpacked.

An `update-repo` that found an index changed is an entry too, as it is
in eopkg's history. It says what became of the indexes, not of the
packages installed, which are those of the entry before it:

```
$ slxbps history
NO  DATE              OPERATION    CHANGES            COMMAND
2   2026-12-08 10:53  upgrade      +0 ~2 -0           -y upgrade
3   2026-12-09 08:00  update-repo  indexes +3 ~41 -1  update-repo
$ slxbps history 3
Operation 3: update-repo, 2026-12-09 08:00:12
Command:   slxbps update-repo
Packages:  2 afterwards

REPOSITORY                        PACKAGES  NEW  UPDATED  GONE
https://repo.example.org/current  14939     3    41       1
```

The lock is held from before the indexes are read, so also while
XBPS asks whether to import the key of a new repository, and other
operations wait until that is answered. A nightly `update-repo` is best
run with nobody to ask, `slxbps update-repo </dev/null`: the answer is
then no, and the run ends with status 1 and the name of that repository,
once the indexes are fetched.

`list-newest` names those packages. An index fetched for the first
time, or in place of one that could not be read, has nothing to be
compared with (`1 new index`). `--json` has the SHA-256 of each index
before and after. Nothing is written when no index changed, nor in a
root directory without packages, whose record starts with the first
operation that installs some; and what
`upgrade` or `--sync` fetches on the way makes no entry of its own.
There is no way back from such an entry, since XBPS has only the index
the server has now: `--takeback N` and `--revert N` of one are refused,
with the number of the operation that has the packages of that time,
and `--undo` passes over it. An earlier slxbps lists it as an operation
that changed no package.

`history --snapshot` records the present state on request.

### Going back

`slxbps history --since N` shows what changed between the state after
operation N and now, which is what a takeback to N would undo.

`slxbps history --package NAME` lists, for one package, every operation
that changed it: when it came, each version it went to, a hold or a mark
set, when it went. It answers "since when has this version been here,
and what brought it", before a takeback or after a regression:

On a system where slxbps replaced xbps, and was updated since:

```
$ slxbps history --package slxbps,xbps
NO  DATE              OPERATION  PACKAGE  CHANGE                                     COMMAND
1   2026-12-08 20:45  snapshot   xbps     present 0.60.7_1 (the record starts here)  -
5   2026-12-09 07:25  external   slxbps   installed 1.51.0_1                         -
5   2026-12-09 07:25  external   xbps     removed 0.60.7_1                           -
8   2026-12-09 08:00  external   slxbps   upgraded 1.51.0_1 -> 1.51.1_1              -
9   2026-12-09 19:41  external   slxbps   upgraded 1.51.1_1 -> 1.51.2_1              -
10  2026-12-09 19:48  install    slxbps   upgraded 1.51.2_1 -> 1.52.0_1              install xbps
11  2026-12-09 19:59  install    slxbps   upgraded 1.52.0_1 -> 1.52.0_2              install xbps
```

A name in no recorded operation, and not installed, is said with the
names it is close to (`firefx: did you mean firefox?`), status 2.

`--type OPERATION` lists only the operations of a kind, as the list
names them (`--type install,upgrade`), `--after DATE` those from a day on
and `--before DATE` those before one (`2026-12-01`, or with a time of
day, local time; an `--after` that is not before the `--before` is an
error); together, and with `--package`. `--last N` is then the
last N of these. `--long` shows each operation of the list with the
packages it changed, as `slxbps history 2` does and eopkg's `history`.

`slxbps history --undo` goes back to the state before the last change:
to the newest recorded state that is not the present one, which is the
last entry itself when the packages were changed since without a
record. It is `--takeback` with the number found for you.

`slxbps history --takeback N` brings the packages to what they were
after operation N: what was installed since is removed, what was
removed is installed, the rest returns to its version, and the marks
are set as they were. It is a new operation in the record, so it can be
taken back too.

A package that replaces one that is to be there again (`replaces` in its
template) is removed ahead of the installation of that one. When it cannot
be, as something that is installed needs it, it is left, and said: once
both are there `xbps-remove` takes the replaced one away with it. The same
goes for `--undo` and `--revert`. A half removed package that another one
needs is left, and said, too.

`remove`, `autoremove` and `remove-orphans` see to that: where one that
is installed needs the replaced package, the first two refuse and
`remove-orphans` leaves the one that replaces it, with what that needs,
and removes the others. `xbps-remove` itself removes both. To be rid of
the one that was left, hold the replaced one for as long as it takes:
`slxbps hold OLD`, `slxbps remove NEW`, `slxbps unhold OLD`.

`slxbps history --revert N` takes back what operation N did and
nothing else, as `dnf history undo N`: the entry before N and N's own
say what it changed, and that is undone on the packages as they are
now. What it installed is removed, what it removed comes back, what it
upgraded or rebuilt goes back to the version and build before, and a
mark it set or took off is put back; a package installed later stays.
A package whose version, build or presence is no longer what N left is
not touched, and said; so is one that N installed and that was marked
or held since, or that a package which stays needs (a library that N
brought and that something installed later uses, but not something that
goes back, with N, to a version that does without it). A package is
needed by its name, for a virtual package that nothing else provides, or
for a shared library that nothing else has; where the old version of what
needed it is found nowhere, it is left too. `xbps-remove` is asked, in a
dry run, before anything is changed, and what it would refuse is left:

```
$ slxbps history --revert 4
slxbps: a is at a-1.2_1 since operation 4 left it at a-1.1_1: left as it is
slxbps: glibc, which operation 4 installed, is needed by jq: left as it is
```

What keeps a package that N brought in is `slxbps mark manual NAME` or
`slxbps hold NAME`. `slxbps install NAME` does not: of an installed
package it says that it is there, and leaves it automatic.

The versions are found as for `--takeback`, with its options, and the
run is recorded as `revert`. Of the oldest entry left in the record
(after `history --keep`, or a first that is a snapshot), what changed
is not known, and it cannot be reverted.

One package alone goes back with `slxbps downgrade NAME`: to the
newest version older than the one installed that is to be had, or to
the one named. `slxbps versions NAME` lists them, and where each is.
On a system that took slxbps from its own repository after Void's:

```
$ slxbps versions NetworkManager
VERSION   WHERE
1.58.1_4  installed, http://repo-default-internal.ionutnechita.ro/current, https://repo-default.ionutnechita.ro/current, cache
1.58.1_2  https://repo-default.voidlinux.org/current
$ slxbps -n downgrade NetworkManager
Downgrading NetworkManager:

  downgraded NetworkManager 1.58.1_4 -> 1.58.1_2

Every version is available: 0 from the cache, 1 from the repositories.
Nothing was changed.
```

It goes the way a takeback does, from the same places, with the same
checks; `--hold` keeps the package there, so that `upgrade` leaves it.
A package that needs the newer version stops it, as XBPS says, and
downgrading that one first lets it go.

XBPS repositories keep one version of a package. The old versions come
from:

1. a configured repository, when it still has exactly that version;
2. the package cache (`/var/cache/xbps`), where downloaded packages
   stay until they are cleaned out. A cached package is used only if the
   signature beside it (`.sig2`) verifies with the key of a configured
   repository that you have accepted: the check an installation makes,
   made again on a file that has been lying there. `--unverified`
   accepts cached packages without it, for packages that came from a
   local repository, which have no signatures. A file that cannot
   be read to its end is damaged and never installed.

`xbps-remove -O` removes from the cache every package that no
repository has any more, which is what the old versions are. `slxbps
delete-cache` removes those too, except the versions that a state of
the record has, so that cleaning the cache does not take away the way
back; `history --keep N` decides how far back that is, and
`delete-cache --all` cleans as XBPS does. The versions installed now
count as a state of the record, whether an entry has them yet or not.
A cached file of a version that a repository still has, and that is
not the file the repository has (a download cut short, say), is
removed: the way back would take the repository's. When an entry of
the record cannot be read, what it needs is not known, and
`delete-cache` removes nothing and says so.

What a repository has stays in the cache, installed or not.
`--uninstalled` (`-U`) removes it too when that version is not the one
installed, and with `--all` this is `xbps-remove -OO`; without `--all`
the versions of the record stay.

With `--keep-newest N` the newest N versions there are of each package
stay, in the cache or among the package files kept for going back,
compared as XBPS compares versions. They are counted before anything
else is asked: a version that would have stayed anyway is one of the N.
With foo 1, 2 and 3 in the cache, and foo 3 what the repository has,
`--keep-newest 1` removes 1 and 2, and `--keep-newest 2` removes 1.
`delete-cache --all --keep-newest 2` leaves two versions of a package,
whatever the record has.

What a repository has is asked of those of the system and of those
given with `--repository`. `xbps-remove -O` has no such option and knows
the first alone, so with `--repository` slxbps does what `--all` asks
itself, and so with `--memory-sync`. When the index of one of them is not
here, never fetched or gone, what it has is not known: it is named,
nothing is removed, and the status is 1, with `-n` too. That is stricter
than `xbps-remove -O`, to which a local directory that is not there, or
has no index, is a repository without packages: slxbps cannot tell it
from a disk that is not mounted. Fetch or make the index, or disable or
remove the repository. (`--all --uninstalled` left to `xbps-remove -OO`
asks no repository.) A cache without packages is no failure, with or
without the indexes. `-n` lists each file that would go, the signatures
too, but where `--all` is left to `xbps-remove`, which lists the
packages. A symbolic link with the name of a package is left where it
is, but by that tool, which removes the link.

**Keeping the way back.** A distribution's repository has one version
of a package, and after an upgrade the old one is in the cache only if
it was downloaded on this system: not on one installed from an image,
and not once the cache was emptied. `slxbps repack PACKAGE...` makes
the package file of an installed version again, out of the files on
the system, and keeps it with the package files above; `--repack`
given to `upgrade`, `install`, `remove`, `autoremove` or
`remove-orphans` does that for every version the operation is about to
replace or remove and that has no kept file and no signed package in
the cache. Going back then works whatever the repositories have.

To have that without asking each time, write `repack=true` into the
[settings](#settings): every operation that has `--repack` then works
as if it were given, and `--no-repack` leaves it out for one run.
`history --takeback` and `--undo` are among them: going back removes
and replaces versions like any operation, and with the versions it
leaves repacked an undo can itself be undone.

`slxbps check --conf-files` lists the configuration files that differ
from their packages, which is to say the packages that cannot be
repacked. Where a later version of a package brought another default
for a file that had been changed, XBPS keeps the changed file and
writes the new one beside it as `<file>.new-<version>`, saying so once
in the middle of the upgrade; the column TO MERGE has those files for
as long as they are there. A package whose list of files cannot be read
is said on standard error, and the status is then 1.

A package is repacked only when it is provably the one installed:
the list of its files must have the hash the package database
recorded of it, and each file is hashed as it is written and must be
what that list says (files the package declares mutable are taken as
they are); a link must lead where the list says, by the comparison
`xbps-pkgdb` makes. Modes and owners are in no list, XBPS not
recording them, and are taken as they are. A package with a changed or
missing file is refused, a changed configuration file included: the
original is gone, and a package made of the changed file would hand
it to XBPS as the packaged one, which a later upgrade would then
overwrite without asking. The properties are those of the package
database without what the installation added; an index made of a
repacked file says what the repository's said, but for the hash and
size of the file. It is not signed, and is readable by root only.

A version can be built twice, and a local build installed over the
distribution's of the same name. The record has the build of each
package, and going back means that build: a cached or kept file of
another build of the version is passed over as if it were not there,
and a file that is the build is taken before the repositories, whose
package of that version cannot be looked into from here. Where no
such file is, the repositories' package of the version is taken, as
it always was, unless it is the very file the installed build came
from; and if what was installed turns out to be another build than
the recorded one, slxbps says so and ends with a failure. `delete-cache`
keeps a cached package that is a recorded build even where a
repository now has another file under that name. Kept files hold more than one build of a version: the
one kept last has the plain name, and one that made room for it is
beside it as `pkgver.arch.build-HEX.xbps`. Repacking counts a file as
there already only when it is this build, and `--repack` repacks
before a reinstallation of the same version too, since what comes may
be another build. Entries written before builds were recorded tell
none apart.

If one version cannot be had, slxbps says which and changes nothing.
`-n` shows the plan and where each version would come from. All the
versions go into one `xbps-install` transaction, because XBPS refuses
to put back one package while another installed one needs the newer.

The installation and the removals are two transactions, and XBPS
checks each against what is installed. slxbps asks it, with a dry run
of each, which can go first: the installation, unless a package to be
removed needs one of the newer versions; then the removals, unless one
of the newer versions needs a package to be removed. If neither can,
it says so and changes nothing.

A way back that fails or is interrupted may be done in part. Then
slxbps says so, with the command that goes the rest of the way: the
same `--takeback N`, for `--undo` too, which given again takes back the
part that was done, or the same `--revert N`. Every package is as it was
or as it is to be, its marks with it (after a kill the next operation
that changes packages sets them, see below), and may still have to be
configured, which the rest of the way does; for `downgrade` that is
`configure-pending`. The record has the state as it is, as a failed
operation, and that can be taken back like any other. Interrupted before
XBPS wrote to its database, it is not recorded.

A package on hold or locked to its repository would be left at its
version by XBPS. For the packages whose version changes those marks
are taken off first; at the end every package has the marks it had
after operation N. While they are off, the names are in
`/var/db/slxbps/hold-lifted` and `/var/db/slxbps/repolock-lifted`: if
slxbps is killed then (a signal it cannot catch, no memory left, no
power), the next operation that changes packages puts the marks back
on those still installed and says so, as it releases what an
interrupted `upgrade --exclude` left on hold. The marks that the versions
it installs are to have are in `/var/db/slxbps/marks-to-set` for the same
reason, and the next operation sets them on those that got there. A hold
or repository lock that was set in between stays; one set to automatic or
manual with `xbps-pkgdb` in between cannot be told apart, and gets the
mark noted. `downgrade` and `check --reinstall` take the marks off the
same way.

An operation whose entry cannot be read is listed as `unreadable`, and
cannot be gone back to; the others are not affected.

Every entry holds the whole list of packages, some hundred bytes a
package. `slxbps history --keep N` removes the oldest entries and
leaves the newest N; the others keep their numbers. Repository updates
are not counted, so that one a night does not take the place of the
states to go back to; the newest 50 of them are kept. For the oldest
entry left, what it changed is no longer known: the list shows how
many packages it has, and its `changes` in JSON is `null`.

What is not taken back: configuration files and data. XBPS keeps a
changed configuration file across versions, and nothing here saves
their contents. Takeback is about which packages are installed, at
which version.

`--no-history` keeps an operation out of the record; so does
running the xbps tools directly, until the next recorded operation
notes the result as `external`. On a terminal, an operation recorded
ends with its number and how to take it back, and `upgrade`,
`remove-orphans`, `configure-pending` and `check` say so when there was
nothing to do or no error was found, of which the tools say nothing, as
eopkg does; in a pipe nothing is added to what the tools print.

The manual page is [slxbps.1](slxbps.1); bash and zsh completions are
in [completions/](../completions).

### A package database that is lost

XBPS has the packages installed, their versions, dependencies and marks
in one file, `/var/db/xbps/pkgdb-0.38.plist`. The lists of files beside
it have no version, and the record of slxbps has no dependencies: once
that file is gone or cut short, nothing on the disk says all of it
again, and to XBPS the system is empty. So slxbps keeps a copy,
`/var/db/slxbps/pkgdb.plist`, byte for byte, after each operation that
is recorded; `history --snapshot` makes one at any time.

`rebuild-db` puts it back, after a question; `-n` says what there is.
First the copy is held against the lists of files on the disk, whose
hashes it has. Where the xbps tools changed a package since, without
slxbps, the two disagree: the packages are named and nothing is changed.
With `--force` the copy is put back all the same, and `slxbps install
--force PACKAGE` has XBPS register the package again. The damaged database is kept, as
`/var/db/slxbps/pkgdb.broken`, or `pkgdb.broken.1` and so on when there
is one already.

What is put back is the database as it was when the copy was made. What
changed since without a list of files changing cannot be seen, and is
undone without a word: a hold, a repository lock, an automatic or manual
mark, the state of a package (unpacked, configured) or the choice of an
alternative made with the xbps tools. The same goes for an operation
with `--no-history`, which does not renew the copy. The date of the copy
is printed; look at `list-installed --hold` and the like after it.
Without a copy nothing is made up, and the status is 1.

With a database that can be read nothing is changed; it is held against
the same lists, and the packages that disagree are named, with status 1.
While the database is missing and the lists and the copy are there, the
commands that change packages refuse to begin: the first package
installed would be all there is in a new database. To begin anew with
none of the packages registered, remove the copy.

## Settings

`<rootdir>/etc/slxbps.conf` holds the settings of the slxbps command:
lines `key=value`, empty lines, and comments from a `#` at the start
of a line. Without the file nothing is set.

```
# /etc/slxbps.conf
repack=true
history-keep=100
download-retries=3
bandwidth-limit=500
exclude=linux* nvidia
```

| Key | Value | Meaning |
|---|---|---|
| `repack` | `true`, `false` | Operations that replace or remove versions repack them first, as with `--repack` (see [Going back](#going-back)); `--no-repack` leaves it out for one run |
| `download-retries` | 0 to 10 | A run of `xbps-install` that a download stopped (a package or its signature that could not be fetched) is run again, up to N times, waiting 2 s, then twice as long each time, at most a minute, as with `--retry N`; `--retry 0` leaves it out for one run. XBPS downloads and checks every package before it unpacks one, so such a run changed nothing, and what it downloaded whole stays in the cache |
| `bandwidth-limit` | 0 to 10000000 | Downloads take no more than that many KB a second, as with `--bandwidth-limit KB` ([above](#a-limit-for-the-downloads)); 0 is no limit |
| `exclude` | patterns of names, with blanks between them | Every `upgrade` leaves the installed packages whose name matches one of them (`*`, `?`, `[a-z]`, as the shell matches file names) at their version, as with `--exclude-from`: by a hold for the run, released after it. `list-upgrades`, `status` and a dry run leave them out too. When another package needs a newer version of one, there is no upgrade, and the commands say which it is. A package that the upgrade names (`upgrade linux6.6`) is not held. A pattern is of the name, without a version: `foo-1.0_1` matches no package `foo`. One with a character that no name has (`,` `#` `<` `>` `=` or a quote) is an error. `hold` does it for one package and also for what an `install` would update with it (eopkg: `/etc/eopkg/blacklist`) |
| `history-keep` | 1 to 1000000 | Each time an operation is recorded, the oldest entries of the history go and the newest N stay, as `history --keep N` does by hand. With 1 only the present state is left and there is nothing to go back to; a change made outside slxbps takes an entry too, an `update-repo` is not counted |

Every entry of the history holds the whole list of packages, so a
record that is never cut grows by that much per operation. The states
that go cannot be gone back to, and `delete-cache` then lets go of
the package files only they needed.

The file is slxbps' own. The keys of `xbps.d` are XBPS' to give a
meaning to, and one that is not known is passed over there without a
word, a misspelt one included. Here a line that cannot be understood,
a key that is not known or a value out of range stops every operation
that changes the packages before it starts: a setting that is not
applied is to be found out then, not on the day the way back is
needed. It stops what fetches indexes or packages to the disk too
(`update-repo`, `--sync`, `fetch`) or into memory (`--memory-sync`),
which would pass over a `bandwidth-limit`; `--bandwidth-limit KB`, or 0,
says the limit for one run, and where every repository is a directory of
this system there is nothing to limit. What only reads goes on, saying that no limit is applied when it may
download, and `slxbps status` shows the
settings, or what is wrong with the file.

## Testing

`go test ./cmd/slxbps ./internal/history ./internal/repoconf` and
`./tests/frontend/run.sh`: the second runs the command in the Void
container, over the Go tools and over the C tools, and checks what
each step prints and leaves, a takeback through the cache with good,
missing and bad signatures among them, and a package repacked,
compared with its original and gone back to.

`./tests/real/frontend.sh` does it with Void's own packages, over the
network: an image of 2024 is upgraded with `--repack`, old versions are
put back from the repacked files and judged by the packaged
`xbps-pkgdb -a`, every installed package is repacked and its
properties compared with the mirror's, and packages are installed,
removed, undone and gone back to with their signatures verified
([tests/real/README.md](../tests/real/README.md)).
