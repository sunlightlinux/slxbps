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
| `slxbps`: one front end with eopkg's subcommands, running the tools | done: 46 commands, over the Go tools and the C ones |
| history of operations, `--takeback` to an earlier state | done: versions from the repositories or, signature verified, from the cache |
| repositories by name: add, remove, enable, disable, priority | done: files of `xbps.d`, system files overridden and not edited |
| `history --undo`, `--keep N`; `delete-cache` that spares what the history needs | done |
| `install FILE.xbps`, as `eopkg install` of a file; the copy installed is kept for the way back | done: no signature asked, as for a local repository |
| `why`, `status`; `--json` for the lists, `info`, `status`, `history` and `why` | done |
| one operation at a time on a root directory | done: a lock held across the runs of an operation |
| a package of each installed version packed again before an upgrade, so that going back never depends on the cache | done: `slxbps repack`, `upgrade --repack`; a package with changed files is refused, not approximated |
| a check before an install or an upgrade that would remove a package the system needs (eopkg's "system.base" safety) | done: the plan of the dry run, after a sync; `--ignore-safety` |
| as root, nothing of slxbps's own written through a link another user may have put under the root directory; no tool of `SLXBPS_TOOLS` another user may change | done: state paths, `--purge`, repository files, the cache repository of a takeback copied and verified again |
| examples for each command, in `help COMMAND` and the manual page | done: each one run by a test |
| components and delta packages, as eopkg has | not planned: XBPS has nothing under them; their commands say so and what to use instead |
