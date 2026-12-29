# Changelog

All notable changes to slxbps are documented here. Format follows
[Keep a Changelog](https://keepachangelog.com/en/1.1.0/) and
[Semantic Versioning](https://semver.org/spec/v2.0.0.html).

## [Unreleased]

## [1.57.2] - 2026-12-29

What `slxbps upgrade` says when it updates `slxbps` itself. The xbps-*
tools are those of 1.57.1.

### Fixed

- `slxbps upgrade` goes to the update of the `slxbps` package at once.
  It ran the upgrade first, which XBPS stops with "ERROR: The 'xbps'
  package must be updated", though nothing had failed. The line is still
  there with `--ignore-safety`, and on a system without a base meta
  package, where no dry run is asked first.
- The note after an operation, and `needs-restart`, no longer count the
  `slxbps` that runs: after it had updated its own package it said that
  1 process still ran files that were replaced, and that was itself.

## [1.57.1] - 2026-12-29

One correction over 1.57.0, of what `slxbps` does when Ctrl-C reaches it
a moment after the tool it ran. The xbps-* tools are those of 1.57.0.

### Fixed

- A Ctrl-C that ended a tool, and that `slxbps` sees only a moment later
  while it puts holds back, no longer ends `slxbps` there and then: with
  `--no-history` it was gone before the tool that puts them back was
  done. It goes to its end now and exits with the status of the tool.

## [1.57.0] - 2026-12-29

`slxbps rebuild-db` puts back a package database that is lost or
damaged, from a copy that slxbps now keeps. `xbps-uchroot`, installed
set-uid, no longer removes files outside its temporary directory when
the caller puts a symbolic link in its place, and gives its command the
environment the C tool gives it. `xbps-remove -O` removes nothing when
it cannot know what a repository has.

Where scripts clean the cache with `xbps-remove -O`: it exits 1 now
when a remote repository was never synced or an index cannot be read.

The copy is made by the first operation that changes packages after the
update; `slxbps history --snapshot` makes it at once.

### Security

- The process `xbps-uchroot` starts to make the mounts stops when it
  was not told all of where to make them. It is told by the tool that
  started it, which the caller can kill in between; with nothing told,
  the directory was the empty string, and `/proc`, `/sys`, `/dev` and
  the caller's bind mounts were made counted from `/` before the tool
  failed at `chdir("")`: in a mount namespace of the tool's own, and so
  gone with it, but in the caller's where new namespaces are refused.
- `xbps-uchroot` installed set-uid gives its command the environment
  the C tool gives it. glibc takes `LD_PRELOAD`, `LD_LIBRARY_PATH`,
  `LD_AUDIT`, `GLIBC_TUNABLES`, `TMPDIR` and the rest of its list out of
  the environment of a set-uid program before `main()`; a Go program
  has no such step, so the command got them all, and `GOTRACEBACK=none`
  besides, which the Go runtime puts in the place of whatever the
  caller had. The command runs as the caller, who gains nothing by it;
  a build under `xbps-src` saw variables it never sees under xbps
  0.60.7.
- `xbps-uchroot -O` holds the temporary directory it makes and no
  longer reaches it, or anything in it, by name. The directory is
  beside the one given, in a place that is usually the caller's: as in
  xbps 0.60.7, with its name turned into a symbolic link while the
  command ran, the tool removed, as root, every file below the
  directory the link pointed to, and `chown()` followed such a link to
  give the caller what it pointed to. See doc/divergences.md.

### Added

- `slxbps rebuild-db` (`rdb`) puts back a package database that is
  missing or cannot be read, from the copy that slxbps now keeps in
  `/var/db/slxbps/pkgdb.plist` after each operation it records and with
  `history --snapshot`. The copy is held against the lists of files on
  the disk first; where packages were changed since without slxbps they
  are named, and only `--force` goes on. Without a copy nothing is made
  up. A command that would change the packages of a root whose database
  is missing, while the lists and the copy are there, refuses to begin.

### Fixed

- `xbps-remove -O` removes nothing, names the repository and exits 1
  when a remote repository was never synced, or when an index that is
  there cannot be read. All that repository has was removed from the
  cache, as with xbps 0.60.7. A local repository without an index is an
  empty one, as before. See doc/divergences.md.

## [1.56.1] - 2026-12-28

`slxbps upgrade` and `slxbps install` do their work when the `slxbps`
package itself has a new version: it is updated first, then the rest.
`slxbps upgrade xbps` no longer puts the C xbps in the place of slxbps.

To come to this release from an earlier one, run
`xbps-install -Syu xbps`, once and while slxbps still has an update;
from here on `slxbps upgrade` does it.

### Fixed

- `slxbps upgrade` updates the `slxbps` package itself. Where that is
  installed in the place of `xbps`, the upgrade stopped with "The 'xbps'
  package must be updated" for as long as slxbps had a new version, and
  nothing was updated; `slxbps install` stopped in the same way. It is
  updated first now, and the rest after it, as `xbps` was. An upgrade
  from 1.56.0 or an earlier release still needs, once,
  `xbps-install -Syu xbps`.
- `slxbps upgrade xbps`, where the `slxbps` package is installed in the
  place of `xbps`, updates `slxbps`. When that was up to date, it was
  removed and the C xbps of the repositories installed. To change to
  that, `slxbps install xbps`.
- `slxbps -n upgrade slxbps` shows the update; it failed with the
  message above. That slxbps is on hold and has an update is said, as it
  is of xbps, and a way back that waits for the update names the package
  to upgrade.

### Tests

- The container case of a host that is a number no longer depends on
  what the DNS server of the machine answers for `127.0.0.1.`.

## [1.56.0] - 2026-12-28

A package database that cannot be read is an error to every command that
needs it, and nothing is changed over it: `xbps-install` stops before it
unpacks, and `xbps-remove -OO` no longer empties the package cache. The
`slxbps` command does not remove a package that an installed one needs
because another one replaces it, and finishes a way back in the history
that was interrupted when it is given again. Downloads behave as those of
xbps 0.60.7 in many more places, and certificates are verified as
strictly. New are `exclude=` in `/etc/slxbps.conf`, `history --long` and
its filters, `fetch --no-deps`, `files --long`, `--bandwidth-limit` and
more of what eopkg has. Installing and checking packages takes less time
and memory.

Read "Changed" before an update where scripts use these tools: some exit
statuses and messages are others, some servers are refused that were
accepted, and files of `xbps.d` whose name starts with a period are no
longer read.

### Security

- The user and the password of an `https://` URL are no longer sent in
  clear text when its server redirects to `http://` on the same host.
  They already stayed away from another host; a redirection that
  leaves https is now treated the same. xbps 0.60.7 sends them
  (`doc/divergences.md`).
- A package is not verified with an RSA key of less than 1024 bits.
  xbps 0.60.7 verifies with a key of any size, 512 bits included, which
  can be factored by anybody. slxbps already refused such keys, but
  only because the Go library does by default, and
  `GODEBUG=rsa1024min=0` in the environment of `xbps-install` made it
  accept them again. See doc/divergences.md.
- A signature file is read up to 64 KiB and no further. What a
  repository serves as `<package>.sig2` was read into memory whole
  before it was looked at, however large: a file of some gigabytes
  under that name took as much memory of `xbps-install` before it was
  found not to be a signature.
- The key of a repository whose signer's name has control characters
  is not offered for import. The name comes from the index, which is
  not signed, and is printed above the fingerprint when the user is
  asked: as in xbps 0.60.7, a name with a line break, a made-up
  fingerprint and an escape sequence that hides what follows showed
  the user another fingerprint than that of the key imported. See
  doc/divergences.md.
- `slxbps index` holds the signatures of a repository to what
  `xbps-install` holds them to: one made with a key of less than 1024
  bits stands for nothing, and a `.sig2` file is read up to 64 KiB. It
  verified by itself, without those two rules. `--sign-key` refuses such
  a key.
- The name of a signer is cut, with `...`, in the question about the key
  of a repository and in the table of `slxbps list-keys`: at the word
  "fingerprint", at "key id", "sha256" and the like with hexadecimal
  digits after them, at four pairs of such digits (`00:11:22:33`, or with
  any other separator), at three blanks in a row, at a character that
  turns the direction of the text, and to 56 characters when it has 60 or
  more; marks and letters that only look like others do not hide them. The
  name is the repository's to choose, and where the terminal breaks the
  line it could show another fingerprint on a line above the true one.
  It is a filter, not a guarantee: the fingerprint to compare is that of
  the last line before the question. See doc/divergences.md.
- A password in the URL of a repository is `***` too in what the tools
  print when `slxbps` runs them: "Updating repository", the question
  about a key, the errors of a download, `-v` and `-d`, dry runs, and
  whatever else `slxbps` reads of a tool and shows. Their output passes
  through `slxbps` for that only when a URL in use has a user or a
  password. The `xbps-*` tools by themselves print it, as those of xbps
  0.60.7 do. doc/slxbps.md says what is not hidden.
- `slxbps` as root makes its temporary directories (the repository of
  `install FILE.xbps`, an index that is compared, the root directory of
  a dry run with `--exclude`) only where no other user can replace them.
  A `TMPDIR` of a user's own, handed on by `sudo -E` or a service, let
  that user swap the directory for a link while root wrote there; the
  command says so and stops, and compares an index in `/tmp` instead.

### Added

- `history --long` shows each operation of the list with the packages it
  changed, as eopkg's `history` does; the table has how many, and
  `history N` shows one operation.
- On a terminal `upgrade`, `remove-orphans` and `configure-pending` say
  when there was nothing to do, with the packages on hold or left out
  that have an update, and `check` how many packages it found no error
  in, as eopkg does. The tools print nothing then, and so do these in a
  pipe.
- `fetch --no-deps PACKAGE` downloads the packages named and nothing
  else, as eopkg's `fetch` does. Without it all that they depend on comes
  with them, which is what `xbps-install -D` does and has no option for.
- `history --type OPERATION`, `--after DATE` and `--before DATE` list only
  the operations of a kind or of a time, with `--package`, `--last` and
  `--json` too. Two days with nothing between them are a usage error.
- An option of eopkg given by its letter is answered as the long one is:
  `slxbps upgrade -b` says that it is `--no-sync` here, `info -F` that it
  is `--files`, `-w 4` that XBPS downloads one package after another.
- `files --long PACKAGE` (`-l`), as eopkg's `info --files`: each file and
  link with its type, size, SHA256 and target, by path or as `--sort-by
  size` or `type` says; with `--json` too, and of a package in the
  repositories or in a file.
- `exclude=PATTERN...` in `/etc/slxbps.conf`, as eopkg's
  `/etc/eopkg/blacklist`: every `upgrade` leaves the installed packages
  whose name matches at their version, as `--exclude-from` does for one
  run, unless it names the package. `list-upgrades`, `status` and dry
  runs leave them out too, and `status` shows the setting
  (`settings.exclude` in its JSON). The patterns are of names: one with
  a comma, a quote, `#`, `<`, `>` or `=` is an error.
- An upgrade that cannot be, because it needs a newer version of a
  package that `exclude=`, `--exclude` or `--exclude-from` leaves out of
  it, says so, with the package and what leaves it out; `MISSING:
  a>=1.1_1` was all there was. `--json list-upgrades` gives an object
  then, with the `error` and the packages (`excluded`).
- `slxbps --json status` has `key_state` for a signed repository, the
  `state` that `list-keys` gives its key: a key that is too short to
  verify anything is not to be mistaken for one that was not accepted.

- `--bandwidth-limit KB` (`-L`), as eopkg's, for the commands that fetch
  indexes or packages: all their downloads together take no more than
  that many KB (of 1024 bytes) a second. The setting `bandwidth-limit`
  does so each time, and `-L 0` leaves it out for one run; `status` shows
  it (`settings.bandwidth_limit` in its JSON). XBPS has no such limit,
  and the tools are not changed: slxbps is the SOCKS proxy of the tools
  it runs, on 127.0.0.1 and with a password, and passes on what comes at
  that speed. It works over the C tools too. A process of its own does
  that, `slxbps-relay`, which ends with the command or, when `slxbps`
  alone is killed, with the tool that runs then: its downloads go on, with
  the limit, and nobody else can take the port meanwhile.
- `upgrade --dry-run` with `--exclude` and `--exclude-from`, as eopkg's:
  the plan of the upgrade without those packages, or what would stop it.
  It was refused, since XBPS leaves a package out by a hold in the
  package database, which a dry run does not write; the tool is now
  shown a copy of the database that has them on hold. `list-upgrades`
  takes the two options too.
- `check --json`, of all packages or of those named, with `--only` too:
  a list of what is wrong, each with the package, the kind (`missing`,
  `changed`, `unreadable`, `link`, `dependency`, `alternative`,
  `metadata`) and the file, dependency or group. It was for
  `--conf-files` and `--cache` only.
- `blame --json` and `alternatives --json`, of all groups, of one, or of
  one package; `blame` says when the package was built.
- `list-installed --from REPOSITORY`, the packages that came from it, and
  `--unavailable`, those that no repository has, which no upgrade will
  renew; with any subset and any of the views, and `--json`.
- `help COMMAND...` describes several commands, as eopkg's does.
- `slxbps delete-cache --keep-newest N` keeps the newest N versions of
  each package, by the order of XBPS, in the cache and among the package
  files kept for going back, those that stay anyway counted; with `--all` too, which then no longer
  needs the history to be shortened to keep a version or two.
- `slxbps delete-cache --uninstalled` (`-U`) also removes what a
  repository has and is not installed at that version, except what the
  history can go back with; with `--all` it is `xbps-remove -OO`, which
  the front end did not reach.
- `slxbps search --description` lists the packages that have the text, or
  the regular expression, in their description, as `--name` does for the
  name: with several patterns, `--installed`, `--from` and `--json`.
  eopkg's `--summary` is answered with it.
- `slxbps alternatives --available [GROUP]` lists the packages of the
  repositories that have a group of alternatives, installed or not (every
  package that can be a `vi`), with `--json` too: the repository mode of
  `xbps-alternatives`, which the front end did not reach.

### Changed

- Downloads behave as those of xbps 0.60.7 in more places (see
  "Fixed"). What somebody whose setup worked with 1.55.0 may notice,
  and what to do about it:
  - A server reached through an intermediate authority, or through
    its own certificate, in `SSL_CA_CERT_FILE` or `SSL_CA_CERT_PATH`
    is refused unless the chain goes on to a trusted certificate that
    is signed by itself: put the root into the file as well. What
    stands between is verified too.
  - A certificate with an RSA key of less than 2048 bits, of the
    server or of an authority above it, is refused: issue one with a
    longer key.
  - A server certificate whose `keyUsage` allows signing certificates
    or revocation lists only, or whose extended key usage is
    `anyExtendedKeyUsage` without `serverAuth`, is refused: issue one
    for a server.
  - A failed `https://` connection is "Operation not permitted", with
    the lines of libfetch before it on the standard error
    ("Certificate verification failed for ..", "SSL certificate
    subject doesn't match host ..") and no longer the text of the Go
    library. A script that looks for "x509:" finds nothing.
  - The text for a status is libfetch's: 302 is "Moved Temporarily"
    (was "Found"), 408 "Request Time-out", and 418, 429, 451 and 507
    are "Unknown HTTP error", for which `xbps-install` ends with 17
    (was 11). For a download that breaks off `xbps-install` says
    "Input/output error" and ends with 5 (was 17); `xbps-fetch` prints
    `(null)` for the reason (was "fetching NAME: unexpected EOF"). A
    write that fails has the status of its own error: with a `.part`
    in the cache that is a directory `xbps-install` ends with 21 (was
    16), and `xbps-fetch -o nodir/x` prints `(null)`. Match the status
    of the tool, not its text, where a script has to tell.
  - A path given to `xbps-fetch` or `xbps-uhelper fetch` without
    `file://` is taken as it is written: `/dir/sp%20ace` is the file
    with `%20` in its name and no longer `sp ace` ("No such file or
    directory"), and where `aAb` and `a%41b` both exist, `/dir/a%41b`
    copies the other one than before. Write the real name of the
    file, or a `file://` URL, where `%` quotes.
  - A password with an `@` in it has to be written `%40`, in the URL
    of a repository or of a file too: `http://user:p@ss@host/f` asked
    `host` and is "No address record" now, since the host is what
    follows the first `@`, as for xbps. For a proxy:
    with `HTTP_PROXY=http://user:p@ss@proxy:3128` the host is now
    `ss@proxy`, as for xbps, and the transfer fails with "No address
    record". `HTTP_PROXY=http://:3128`, without a host, fails the same
    way and no longer means this machine: write `127.0.0.1`. A host of
    a proxy written with `%2e` and the like is no longer unquoted,
    and nobody has that name.
  - A `#` in a URL that you write is part of the document that is
    asked for (it is sent as `%23`), not the start of something left
    out: remove it if it is not meant. `http://host?query` and
    `http://host:8080?query`, with no `/` after the host, are errors
    there ("No address record", "Invalid server port"): write
    `http://host/?query`. In the `Location` of a redirection both are
    read as before. A URL whose host is
    no name and no address (a second `@`, a blank, a backslash, a
    `*`) is "No address record".
  - Five requests are made for one URL at the most, redirections and
    the one after a 401 included (ten redirections were followed). The
    user and the password of a URL are not sent again when an
    `https://` server redirects to `http://`.
  - A file gets the time of the last `Last-Modified` header of an
    answer that has several, not of the first.
  - What was an error and is none any more: a host or a
    `FETCH_BIND_ADDRESS` written as `127.1`, `0x7f000001` or
    `2130706433`; a `%` in a URL that no two digits follow.
- `slxbps upgrade -c system.base` is refused, with why: `-c` is
  `--component` in eopkg and the directory of the cache here, and the
  upgrade was of every package, with a cache in a new directory
  `system.base`. So it is after `check`, `info`, `install`,
  `list-available`, `list-installed`, `list-upgrades` and `remove`.
  Refused is the form of a component alone, words of lower case letters,
  digits, `-` and `_` joined by dots (`system.base`,
  `desktop.kde.core`), when nothing of that name is there. Any other
  name is the cache as before, a new directory included
  (`-c pkgcache`); for one of that form write `-c ./NAME`. That holds
  for a `-c` among other letters and with its value joined to it as well
  (`-yc system.base`, `-csystem.base`).
- Unpacking and hashing files takes less: one buffer serves for all of
  them, where each file, however small, had 32 KiB of its own, and a
  file that comes in pieces is written at once. An install of 784
  packages with 41000 files takes 22% less processor time, and
  `xbps-pkgdb -a` over them 40% less.
- `xbps-pkgdb -a` hashes files a few packages ahead of the check instead
  of those of the whole system first: on a system of 784 packages it
  takes less than half the memory it took.
- `slxbps`: `info --json` with several names, one of which is no package,
  gives the others, and an empty list for none, as `why`, `provides` and
  `search-file` do; it gave no document at all. The status is 2, as it
  was. `blame --json` and `check --json` do the same. `check --conf-files`
  lists the packages that are installed of those named, takes a pkgver, a
  pattern or a virtual package as `check` does, and ends with 2 for one
  that is not installed; it stopped at that one.
- `slxbps` writes its own questions (`history --undo`, `--takeback` and
  `--revert`, `downgrade`, `check --reinstall`, `remove-key`, `index
  --remove-obsolete`, `merge-conf`) to standard error, as the tools
  write theirs. With the output in a file the question was not seen, and
  the command waited.
- Opening a package takes less: the read buffers of an archive, 64 and
  128 KiB, serve the next archive after it is closed, and zstd is
  decoded in the goroutine that reads, as libzstd does, with one block
  decoder where there were up to four. `xbps-rindex -a` over 785 small
  packages takes less than half the processor time, and over 156 real
  ones a third less memory.
- A file in `xbps.d` whose name starts with a period, such as
  `.old.conf`, is not configuration any more, as it never was for xbps
  0.60.7. Whoever has one loses what it sets, without a message: a
  repository in it is not used, `slxbps list-repo` does not show it, and
  `slxbps remove-repo` does not find it; the file stays on disk. To keep
  the settings, rename the file to a name without the period (`mv
  /etc/xbps.d/.old.conf /etc/xbps.d/old.conf`); otherwise delete it.
- `slxbps check PACKAGE` of a package that is not installed ends with
  status 2, with the names it is close to, as the documentation says; it
  ended with 0. The other packages named are checked all the same. A
  virtual package is checked as the one that provides it: it failed for
  a list of files under a name that has none.
  That a package is not installed is said on standard error, `slxbps:
  NAME is not installed`, and no longer by `xbps-pkgdb` on standard
  output, `Package NAME is not installed.` So it is on a root without a
  package database, and none is made there.
- `slxbps -r ""` is a usage error. An empty root directory, what
  `-r "$ROOT"` of a script gives when the variable is not set, was the
  running system, as it is to the tools of xbps, and stays so for those.
  So are `-C ""` and `-c ""`, which were the usual directories.

### Fixed

- `slxbps --json` writes DEL and the C1 control characters of a name as
  `\u007f` to `\u009f`: raw, a terminal could take them for commands.
- `slxbps`: the patterns of `--exclude-from` are read as the shell reads
  them. `[!2]` was "2 or !", so `python[!2]` kept python2 at its version
  and let python3 be upgraded, and a class as `[[:digit:]]` matched
  nothing. `gtk[+-]` was refused; a class that there is not
  (`[[:foo:]]`), a bracket that is not closed behind one and a range the
  wrong way round (`[9-0]`) are refused now, where they matched nothing
  and all was upgraded.
- `slxbps -n upgrade` with something left out of it (`--exclude`, or
  `exclude=` in the settings) whose output nobody reads to the end
  (`| head`) removes its directory `slxbps-dry-run-*` from `var/tmp` or
  `TMPDIR`, as it does when any other signal ends it.
- The help of `fetch` says that it brings all that a package depends on.
  It said "what is not installed": `xbps-install -D` does not look at
  what is.
- `-R 5`, eopkg's `--retry-attempts`, is answered with `--retry 5`,
  where the command takes that; it was a repository that is not there.
- `slxbps`, as root, says of a tool that is not in the directory
  `SLXBPS_TOOLS` names that it cannot run it, with status 126, as for any
  user. It said that the tool "was found and is refused", with 127.
- `slxbps status` interrupted while it works out the upgrades ends by
  that signal, as the tools do, after the tool has ended and after
  showing what it said; it printed the whole report and ended with
  status 0.
- `slxbps`: a signal that asks it to stop (Ctrl-C, SIGTERM) is not lost
  when it comes as a tool starts, is about to exit or has just ended, or
  when the tool could not be started. It ends `slxbps` when what the
  tool wrote is shown, or after a second. When packages were changed the
  operation is written down in the history first, also when the signal
  comes while that is done, and marks taken off for it are put back.
  `slxbps` waits five seconds at most; what puts the marks back is not
  stopped then, nor by a second signal, and the next operation looks
  after it.
- `slxbps`: a signal that asks it to stop (Ctrl-C, SIGTERM, a hangup)
  stops a command that runs several tools. It ended the tool that ran, and
  `slxbps info a b c` asked for `b` and `c` all the same, `blame` said
  that there is no such package, `check --reinstall` asked whether to
  install what the interrupted check had found, and a download was tried
  again: Ctrl-C was needed once for each. No other tool is started now,
  but for the one that puts marks back that were taken off for the
  command, and the status is 128 and the number of the signal. A signal
  that somebody sends to the tool alone ends that tool, as before, and not
  the command; the same signal sent to `slxbps` after that ends it, where
  for half a second it was taken for the one that had ended the tool.
- `slxbps`: a signal that comes while marks are put back (a package that
  `upgrade --exclude` held is released, the hold that a way back took off
  is set again) no longer ends the tool that does it. The marks were left
  for the next operation to put back.
- `slxbps`: a question to a tool that a signal ended has no answer.
  `history --takeback` took the dry run that says which step can go first
  for a no and removed packages before it installed the old versions; an
  install that stops for an update of the xbps package ended with the
  status 16, as if there were none; `downgrade` and the installation of
  package files said that `xbps-rindex` had failed, with status 1.
- `slxbps history --takeback`, `--undo`, `--revert` and `downgrade` that
  are interrupted or fail on the way can be gone again to their end. A
  package that had been unpacked and not configured stayed so, with "nothing
  to do" as the answer, and one half removed likewise; `--revert N` again
  took what it had put back for installed since by somebody, and left it
  unconfigured and without its automatic mark. Every package that got to
  its version now has its marks at once, and the message, which came only
  when the second step failed, says which command goes the rest of the way.
  When the last marks could not all be set, the next operation no longer
  puts a hold back that was to be off.
- `slxbps history --revert N` of an upgrade removes a package that the
  upgrade brought in for a new version, with that version. It said that
  the package was needed and left it, and a second `--revert N` removed it.
  One that a package which stays needs is left, and said, also when it is
  needed for a shared library alone, or for a virtual package that nothing
  else provides any more; `xbps-remove` is asked before the first step.
- `slxbps history --takeback`, `--undo` and `--revert` keep a package that
  another one replaces and that is to be there again. `xbps-remove` removes
  what a package replaces along with it, also when an installed package
  needs it, and the way back installed the one and then removed the other.
  The one that replaces it now goes first or, when something needs it, is
  left, and that is said.
- `slxbps remove`, `autoremove` and `remove-orphans` do not take away a
  package that an installed one needs because one that goes replaces it.
  `xbps-remove` removes the replaced package along, says nothing and ends
  with 0. The first two refuse, and say how to remove the one alone;
  `remove-orphans` leaves it and removes the others. `remove` and
  `autoremove` with `--force-revdeps` remove both.
- `slxbps`: a way back leaves a half removed package that another needs,
  and says so. It failed, with the advice to give the command again. When a
  tool fails on the way, the message says that what the tool said is to be
  put right first.
- `slxbps history` and the plan of a way back say `configured` of a package
  that was left unpacked and whose installation is finished, its `INSTALL`
  script run. They said `marked`. With `--json` such packages are in a list
  of their own, `configured`, and in `marked` only if their marks changed.
- `slxbps history --takeback`, `--undo`, `--revert` and `downgrade` that
  are killed (SIGKILL, no memory, no power) after they installed the old
  versions leave a note of the marks these are to have, and the next
  operation sets them. They stayed without the automatic mark, and
  `--revert N` again left them so, as installed since by somebody. A hold
  or a repository lock that somebody set in between stays, and so do marks
  that `slxbps` set while the noted ones could not be.
- `slxbps`: a way back that finishes the removal of a package left half
  removed by something else says so, in the dry run too. One that installs
  such a package again says `installed`, and so does the history; it was
  `marked`.
- `slxbps`: a tool that ends by itself with a status above 128 (an error
  number, or a wrapper's) is no longer taken for one that a signal ended,
  whose question has no answer.
- `slxbps`: a dry run with `--exclude` that a signal ends (Ctrl-C,
  SIGTERM) while no tool runs ends by that signal, as the tools do, and
  not with a status of 128 and more. A shell shows the same; who waits
  for the process can tell the two apart.
- `slxbps upgrade` and `list-upgrades` show a repository whose directory
  has a space in its name as it is, and count the sizes of its packages.
  They showed its name up to the space, and sizes of 0.
- A download that fails on the file it is written to (a directory that
  is not there for `-o dir/name`, a name that is too long, a `.part`
  that is a directory, a directory in the way of the name) is reported
  as xbps 0.60.7 reports it. `xbps-fetch` and `xbps-uhelper fetch`
  print `(null)` for the reason, as there, where they printed the text
  of the error; `xbps-install` ends with the error's own number
  (`EISDIR` is 21) where it ended with the number libfetch has for the
  category (16). A `.part` that is longer than the `file://` source is
  left empty and the run fails, and the next one copies the file; it
  was removed, with "partial answer cannot be used".
- `xbps-fetch` and `xbps-uhelper fetch` with no name to write to (a URL
  that ends in a slash, `-o ''`, `URL>`) say what is wrong with the URL
  first ("Malformed URL", "Invalid URL scheme", and "No address
  record" for one with no host or with a host that is no name:
  `http://`, `https:///x`, `http://:80/`, `http://a@b@c/`), as xbps
  0.60.7 does, and "invalid argument" only for a URL that is good.
  Nobody is asked and nothing is written, as before; xbps makes the
  transfer and leaves a file named `.part` in the current directory
  (`doc/divergences.md`).
- A URL with a scheme libfetch knows and no `//` after it (`http:/x`,
  `https:x`, `ftp:x`, `socks5:x`) is "Malformed URL" for `xbps-fetch`
  and `xbps-uhelper fetch`, as with xbps 0.60.7; it was "Invalid URL
  scheme", which is what any other scheme is (`foo:x`, `Http:x`).
- An `http://` or `https://` URL is taken apart as xbps 0.60.7 takes it
  apart, and the server is asked for the same document. All that
  follows the host and the port is the document, a `#` and what follows
  it included (it was left out), and a `?`; a space in what follows a
  `?` is sent as `%20` (it was sent as a space, which ends the
  document for the server); `[`, `]` and the like are sent as `%5b`,
  `%5d`, in small letters; and a `%` that no two digits follow is sent
  as it is (the URL was refused). The port may have zeros before it
  and may be left empty after the `:`, and brackets may be around a
  host that is no IPv6 address. A URL with no host (`http://`,
  `http://:8080/x`) is "No address record"; `http://:8080/x` reached
  this machine. A port that is no number is "Invalid server port".
- A host of a URL, or of a proxy, that is an IPv4 address written as
  `inet_aton(3)` reads one (`127.1`, `2130706433`, `0x7f000001`,
  `010.0.0.1`) is that address, as it is to xbps 0.60.7. It was a name
  that nobody knows: "No address record".
- A `.part` left where an empty `file://` source is copied to does not
  fail the copy: the file is there, empty, as with xbps 0.60.7.
- A download whose URL cannot be read ("Malformed URL", "Invalid server
  port") says so when the file it was to be written to cannot be
  written either, as xbps 0.60.7 does: the URL is read first.
- A URL without a host (`http:///x`, `http://:80/x`, `https://:8080/x`)
  is "No address record" when a proxy is set too, and the proxy is not
  asked for it. xbps 0.60.7 asks the proxy, for `http:///x` with an
  empty `Host` and for `CONNECT :8080`, and reports its answer
  (`doc/divergences.md`).
- `xbps-fetch /path/to/file` and `xbps-uhelper fetch /path/to/file` take
  a `%` of the path for the character it is, as xbps 0.60.7 does: only
  after `file://` is `%41` an "A". The file named `a%41b` was not found.
- The answer of a server that is an error is called what xbps 0.60.7
  calls it, and `xbps-install` ends with the status it ends with there.
  The names were those of the Go library: 302 was "Found" for "Moved
  Temporarily", 408 "Request Timeout" for "Request Time-out", 414, 504
  and 505 alike, and a status that libfetch has no name for (418, 429,
  451, 507) had the name the server gives it where xbps says "Unknown
  HTTP error". For these the exit status of `xbps-install` was 11,
  where it is 17.
- A redirection is followed as xbps 0.60.7 follows one. The request
  that follows has no `Referer`: the Go library added one with the URL
  that was asked for first, which told the server redirected to what
  that URL was, a token in it included. A `Location` with a scheme
  that is neither `http` nor `https` is "Invalid URL scheme" or
  "Malformed URL". 305 is followed;
  a redirection without a `Location` is "Moved Temporarily" and the
  like; and five requests are made for one URL at the most, where ten
  redirections were followed. What stays as it was is better than
  there (`doc/divergences.md`): 308 is followed, a relative
  `Location` is resolved and followed (a colon in it does not make a
  scheme of what stands before: `x?t=12:30`), a scheme may be in
  capitals, a `#` and what follows it is left out, a blank or a
  letter that is not ASCII in what follows the host is sent as `%` and
  two digits, and the `If-Modified-Since` of the first request goes
  with the one that follows, so that a file that has not changed is
  not transferred again.
  A request refused with 401 is made once more also when `HTTP_AUTH`
  is not of the form that is read, or when the URL has a user, as
  there.
- `xbps-install -S` from a server that answers 204 says "failed to
  fetch file ..: Success" and not "(null)", which is what `xbps-fetch`
  prints there; 1.55.0 said "No Content". xbps 0.60.7 prints the text
  of an errno that nothing has set: "Success" too, or what an earlier
  call left there (`doc/divergences.md`).
- The host of a `Location` is what stands before its first `/` or
  `?`, and no backslash, no blank and no letter that is not ASCII in
  front of an `@` makes another one of it. Since the URL is taken
  apart as xbps 0.60.7 takes it apart, a server could redirect to
  `http://host?@other/x` or `//host\@other/x` and have `other` asked,
  where 1.55.0 asked `host` or refused. A `Location` with a backslash
  in its host or its user, or with no host, is "No address record",
  one with a blank or a letter that is not ASCII in its user
  "Malformed URL".
- A redirection with an empty `Location` fails at once ("Moved
  Temporarily"). Since a relative `Location` is resolved again, the
  empty one stood for the URL that was asked, which was then asked
  five times before the same failure.
- The tools build for 386 and arm again: the change that gives a
  downloaded file the time of `Last-Modified` in whole seconds put a
  number of 64 bits where those machines have 32. There a time after
  2038 is the last second that fits, not what is left of it when the
  upper bits are cut off.
- A URL whose host can be no name and no address is not asked for, of
  a proxy either: one with a second `@` in front of it
  (`http://a@b@c.test/`), with a backslash, a blank, a `#`, a `*`, or
  a `%` outside the zone of an IPv6 address. Since the URL is taken
  apart as xbps 0.60.7 takes it apart, such a host went to the
  resolver and to a proxy as it stood, with an empty `Host` header;
  1.55.0 refused most of them. The error is "No address record".
- A root in `SSL_CA_CERT_FILE` whose own signature was made with MD5,
  as old private roots have it, is a root again. The check that a
  chain ends at a certificate signed by itself verified that
  signature, which the Go library does not do for MD5, and refused the
  server; xbps 0.60.7 does not look at the signature of a trusted
  root, and neither did 1.55.0. A signature that can be verified is:
  a certificate with the name of its issuer that another key has
  signed is no root, whatever key identifiers it has or lacks.
- A certificate whose extended key usage is `anyExtendedKeyUsage`
  without `serverAuth`, the server's or one of an authority above it,
  is refused ("Certificate verification failed for .."), as by xbps
  0.60.7. To the Go library that usage stands for every other.
- What stands above a trusted certificate that is not signed by itself
  is held to the rules as well, as in xbps 0.60.7: with an
  intermediate authority or the certificate of the server in
  `SSL_CA_CERT_FILE` beside the root, a root with an RSA key of 1024
  bits, an authority above that allows no further one, or whose name
  constraints leave the server out, or that is for clients, or that
  may not sign certificates, or that has a critical extension nobody
  knows, was not looked at and the connection was made. The chain is
  verified up to the root now, whatever is trusted on the way.
- A server whose certificate has a `keyUsage` without
  `digitalSignature`, `keyEncipherment` and `keyAgreement`, one for
  signing certificates only for instance, is refused ("Certificate
  verification failed for .."), as by xbps 0.60.7. The Go library
  does not look at that extension.
- A certificate with an RSA key of less than 2048 bits, the server's or
  one of an authority above it, is refused ("Certificate verification
  failed for .."), as by xbps 0.60.7 with the OpenSSL it is built with
  today (3.2 or newer, security level 2). The Go library takes a key
  of 1024 bits, and so did the tools.
- A certificate in `SSL_CA_CERT_FILE` or `SSL_CA_CERT_PATH` that is not
  signed by itself, an intermediate authority or the certificate of
  the server, no longer ends a chain: its issuer has to be trusted as
  well, up to one that is signed by itself, as in xbps 0.60.7. With
  only the intermediate in the file the connection was made here and
  is "Certificate verification failed for .." there.
- The certificate named in "Certificate verification failed for .." is
  the one xbps 0.60.7 names in three more cases: the certificate that
  signed the next one without being one of an authority, the one with
  a critical extension nobody knows, and the authority that is not
  for servers. It was the certificate of the server, or the last one
  it sent.
- A connection that breaks before the server has answered is reported
  with the error it broke with, as in xbps 0.60.7 ("Connection reset
  by peer"), and not with the text of the Go library (`Get
  "http://..": read tcp 127.0.0.1:47096->..: read: connection reset by
  peer`). A server that closes the connection without an answer is
  reported with the text of the Go library still
  (`doc/divergences.md`).
- The `CONNECT` that a proxy gets for an `https://` URL no longer has
  `User-Agent: Go-http-client/1.1`. xbps 0.60.7 sends no `User-Agent`
  there, so a proxy could tell the two apart, and one that lets only
  known clients through had a name to refuse.
- An `https://` connection that cannot be made is reported as xbps
  0.60.7 reports it. The reason is "Operation not permitted" for every
  tool, and the exit status of `xbps-install` the one of a failed
  authentication; before it, on the standard error, is what libfetch
  prints: "Certificate verification failed for /C=../O=../CN=.." with
  the subject of the certificate that is refused and "SSL_connect
  returned 1", or "SSL certificate subject doesn't match host NAME", or
  "Could not load client certificate FILE", "Could not load client key
  FILE", "Could not load CRL file FILE". Here the reason was the text
  of the Go library (`Get "https://..": tls: failed to verify
  certificate: x509: ...`) and nothing came before it.
- `FETCH_BIND_ADDRESS` takes an address as inet_aton(3) reads one
  (`127.1`, `0x7f000001`, `0177.0.0.1`), as in xbps 0.60.7. It was
  "failed to bind to '127.1'" and no transfer.
- The host of `HTTP_PROXY` is the one xbps 0.60.7 finds in it. With
  two `@` (`http://user:password@x@proxy:3128`) the host is `x@proxy`,
  a name nobody has, and the transfer fails with "No address record";
  here what stood before the second `@` was dropped and the proxy
  asked, with the password. And `HTTP_PROXY=http://` or
  `http://:3128`, a proxy without a host, fails the same way: here it
  was this machine, so whatever listened on that port of it got the
  requests.
- A server that sends more than its `Content-Length` says no longer
  puts a line of the Go library on the standard error of the tool
  ("Unsolicited response received on idle HTTP channel ..."), with a
  date in front of it. xbps 0.60.7 says nothing there.
- The time a downloaded file gets is the one xbps 0.60.7 reads in
  `Last-Modified`: the first of the three forms a date has in HTTP
  (`Tue, 14 Nov 2023 22:13:20 GMT`, or with `UTC`) is read as
  strptime(3) reads it, so with a day or an hour of one digit, in any
  case of the letters and with anything after `GMT`; a date like that
  which the Go library refuses gave the file the time 1970 here. The
  two old forms give the file its time as before, which they do not
  there (`doc/divergences.md`). Of several such headers the last one
  counts, not the first,
  and a year after 2262 no longer ends as one before 1970. The next
  run asks with `If-Modified-Since` for that time, so the difference
  decided whether a file was transferred again.
- A download that the server ends before all of it came is reported as
  xbps 0.60.7 reports it: `xbps-install` and the synchronisation of a
  repository say "Input/output error", and `xbps-install` ends with 5;
  `xbps-fetch` and `xbps-uhelper fetch` print `(null)`. The reason was
  "fetching NAME: unexpected EOF", and the status 17.
- `xbps-query -X` with a pattern that is none (`-X '*'`) says "invalid
  pkgpattern" once, as xbps 0.60.7 does. It said it twice: the package
  was looked up a second time to tell "not installed" from "required by
  nothing".
- `slxbps` with package files (`install FILE.xbps`, `info FILE.xbps`)
  removes the temporary repository (`slxbps-repo-*` in `$TMPDIR` or
  `/tmp`) that an earlier run left there when it was killed: one of the
  same user, a day old, whose process is gone. So does a run that
  compares indexes with the directory one was read from
  (`slxbps-index-*`).
- `slxbps list-keys` shows a key whose file is larger than 64 KiB, which
  only a very long name of its signer makes, as what it is, with the name
  cut. It was `unreadable`, and `status` counted it as faulty, though the
  tools read and use it.
- `slxbps` reads one line for the answer to a question of its own and
  leaves what is behind it to the next question, its own or that of the
  tool it runs. With the answers in a pipe (`printf 'y\ny\n' |`) the
  second was lost and taken for a no.
- `slxbps -R URL delete-cache --all` keeps what that repository has. It
  ran `xbps-remove -O`, which has no option for a repository, and which
  removed from the cache all that only the repository given has.
- `slxbps delete-cache` removes nothing, and names the repository, when
  the index of one is not here: never fetched, gone, or its directory
  missing. All that repository has counted as of no repository, and the
  whole cache went, but what the history needs, with status 0. A cache
  without packages is no failure: `delete-cache` says so and ends with 0,
  also with `--all` where the directory does not exist, which was 1.
- `slxbps -n delete-cache` lists every file that would go: the signature
  beside a package, and the package files kept for going back, were
  removed and not listed.
- `slxbps versions` shows a package file that cannot be read to its end
  as damaged, and has it under `damaged` with `--json`; `downgrade`
  without a version passes over it and goes to the newest older version
  that can be installed, where it chose the damaged one and was refused.
  The reason given for such a file is what the archive library says, or
  that it is not a package that can be read, and no longer the text of
  an error number ("invalid argument").
- `slxbps`: in a cache that another user may write (`-c DIR`), what is
  installed with `--unverified` is a copy, and the copy is now the file
  that is read to its end first; a FIFO or a link put in the place of a
  package file or its signature is refused, where a FIFO was waited on
  for ever, by `delete-cache --all --uninstalled` too. A package file is
  read once in a run, however often it is asked about.
- `slxbps`: when slxbps alone is killed while a tool installs, upgrades
  or removes packages, the tool finishes. A package's script that then
  wrote to standard error failed, and the transaction stopped half-way.
  A shell that holds the outputs of the tool open does that; `ps` shows
  it with `slxbps-keeper` at the end of its command line.
  With outputs that take nothing (`>/dev/full 2>&1`) the tool does not
  end with status 141 any more: it goes on, unless a script fails because
  its own `echo` did.
- `slxbps`: a daemon that the script of a package starts is not waited
  for any more when the tool has ended, and what it writes later still
  goes where the tool's output went.
- `slxbps`: a line that the script of a package prints is not taken for
  the error of a tool about a signature or a download, unless it is
  written as the tool writes it.
- `slxbps`: a package file that cannot be read to its end is said to be
  that, with its path and the reason, and is never installed.
  `history --takeback`, `--undo`, `--revert`, `downgrade` and `check
  --reinstall` said of a small one in the cache that the version is
  neither in the repositories nor in the cache, and offered to install
  a larger one with `--unverified`; `xbps-install` then failed in the
  middle of it, with some files of the new version there and some of
  the old. `install FILE.xbps` did the same. A damaged file kept by
  `--repack` is no way back either: `status` does not count it, and
  `repack` makes it anew.
- `xbps-rindex` gives the terminal its echo back when a signal comes
  while it asks for the passphrase of a key: Ctrl-C, Ctrl-\, SIGTERM or
  SIGHUP ended it and left the terminal without. As with xbps 0.60.7
  the signal is a passphrase that was not given: the question is put once
  more, and after the second time the tool fails. Ctrl-Z, which stopped
  it with the echo off, and a run in the background are the same.
- `xbps-install` and `xbps-remove` give back what they read ahead of their
  standard input when that is a file, as with xbps 0.60.7: with the
  answers of several runs in one file, only the first run got its own.
- A `<data>` element whose `size` does not fit in 64 bits is refused with
  "Numerical result out of range", and one whose size no memory can hold
  with "Cannot allocate memory", as with xbps 0.60.7, and not with
  "Invalid argument".
- A zstd frame with a window over 128 MiB is refused, as by xbps
  0.60.7. One of up to 512 MiB was read, with that much memory.
- Numbers in a property list are read as by xbps 0.60.7: `0b11` is 3,
  in `<integer>` and in the `size` of a `<data>`, and `-` behind a space
  takes a value over the signed range. Such a list was refused whole.
- A `<data>` with a `size` attribute, which proplib reads, is read; the
  repository index or package database that had one was refused whole.
- `xbps-remove -Oo` ends on a damaged package database with a `pkgver`
  that is none. The search for orphans ran without end and took all the
  memory, as it does in xbps 0.60.7.
- The size a member of an archive claims is no longer allocated before
  its bytes are read: a repository index or a package of a few hundred
  bytes could claim 1 GiB for an entry or a script, which ends a 32-bit
  tool. At most 64 MiB are set aside.

- A repository at an IPv6 address (`http://[::1]/repo`) can be used:
  it was refused as an "invalid repository url". The name of the
  directory its index is kept under is now that of xbps for every URL:
  for an address in brackets, a port too large for an int, a host name
  longer than 255 bytes and one that is not UTF-8.

- Property lists are read at their edges as proplib reads them, found
  by giving both the same input. What proplib refuses is refused too: a
  `<data>` whose base64 is not made of whole groups of four (unpadded or
  over-padded), and an `<integer>` of a sign without digits.
- `slxbps`: a name is the same package to every command. Where an
  installed package provides what is asked for and a repository has a
  package of that very name, `info` and `files` showed the
  repository's, and `info --json`, `depends --tree`, `rdepends --tree`
  and `graph` the installed one; where the repositories have only a
  newer version of the provider, `info`, `blame`, `depends` and
  `rdepends` showed that one, and `files` and `info --json` the one
  installed. A package that has the name comes first, installed or in a
  repository, as `xbps-query` and `xbps-query -R` find it, then the
  installed package that provides it, then one of the repositories.
  With `--available` it is the provider `xbps-query -R` finds: `depends
  --tree`, `rdepends --tree` and `graph` took that of the name of the
  installed one. A version of a virtual package that nothing provides
  (`info awk-9.9_9`) is no package, as to `xbps-query -R`; an installed
  provider of any version was shown for it.
- `slxbps status` counts under "To merge", and in `to_merge`, the files
  that `merge-conf` lists: one that two packages have was counted twice,
  and so was a path that is not a clean one, which `merge-conf` leaves
  out.
- `slxbps`: a mistyped command or option that is as near to several is
  told them all, in the order of their names (`holp`: "Did you mean one
  of: help, hold?"), where it was told the one that is first in the
  program. Two letters swapped (`hodl`) count as one mistake there too,
  as they do for package names.
- `slxbps`: `history`, `export`, `merge-conf`, `help`, `--version` and a
  dry run end with status 1 and say so when their output cannot be
  written (a full disk), as the queries do; `slxbps export >FILE` left
  an empty or cut file with status 0. `search-file` said "cannot run
  xbps-query" there, with status 126.
- `slxbps`: the notes of packages whose hold or repository lock an
  operation has changed for its run (`upgrade --exclude`, a way back of
  the history) are replaced whole and synced. Written over in place, the
  names an earlier run had left in them were gone on a full disk. A note
  that cannot be cleared is said; `install FILE.xbps` puts right what an
  interrupted operation left, as every other operation does; and whoever
  cannot take the lock leaves the notes alone.
  The files that a killed `slxbps` was writing in `/var/db/slxbps` go
  with the next operation. A note that is taken away, and what
  `list-newest` keeps, are synced with their directory.
- `slxbps`: a FIFO or a symbolic link in place of an entry of the
  history, or of another file of `/var/db/slxbps`, in a root directory
  that others can write, is refused as no regular file. `history`,
  `status` and every operation waited on a FIFO for ever.
  A notice (`/usr/share/slxbps/notices`) and the copy of an index are
  not waited on either.
- `slxbps`, as root, does not read `/etc/slxbps.conf` through a symbolic
  link that another user may have made; a link of root's own is followed,
  as before.
- `slxbps history --undo` refuses when the entry of the state to go back
  to cannot be read. It took the entry before that one, and so back more
  than the last change, without a word.
- `slxbps`: on a terminal, a control character that a package, an index
  or a file name brings is shown as "?" by every command that lists or
  explains, as `search` and the tables did: `info`, `list-installed`,
  `list-available`, `files`, `depends`, `search --property`,
  `alternatives`, `history`, `merge-conf`, `delete-cache --dry-run` and
  every message of `slxbps` itself; what is not UTF-8 is a "?" too, and
  a tab stays but in a table. An escape sequence in a description
  or in a file name could retitle the terminal or rewrite the screen. In
  a pipe the output is as it was, and so is the file of `show-file`.
  doc/slxbps.md says what is not covered. `list-available --uninstalled`
  is cut to the width of the terminal, as `list-available` is.
- `slxbps search-file` on a terminal shows each file when it is found.
  From the repositories, where every package may have to be fetched, the
  lines came some kilobytes at a time.
- `xbps-query` writes to a terminal by line in every mode, as the C tool
  does. It held up to 64 KiB back, so that what `-Ro` or `-L` found came
  at the end, and after the errors that it had come before.
- `slxbps list-newest --since` finds what was noticed since then also
  where the clock was put back in between: it stopped at the first
  earlier time.
- `slxbps check` of a pkgver or a pattern (`check bash-5.3_1`,
  `check 'bash>=5'`) checks the package it stands for; it failed, "cannot
  read .bash-5.3_1-files.plist".
- `slxbps history --last` with something that is no number is a usage
  error where nothing is recorded yet too.
- `slxbps search-file --regex` says that a regular expression is none; it
  ended with status 22 and no word.
- `slxbps`: with `--available`, a name that is no package is said not to
  be in the repositories, and no longer "installed or in the
  repositories", and only names of the repositories are proposed for it.
- `slxbps downgrade bash-5.2_1` goes to that version, as `downgrade bash
  5.2_1` and `install` do; it said that `bash-5.2_1` is not installed.
- `slxbps`: an unknown option that is a letter of several bytes (`-é`) is
  named as it was typed, not by its first byte.

- `xbps-rindex` that waited for the lock of a repository went on with
  the lock of a file that whoever had it had just removed, as xbps
  0.60.7 does, while a third one locked a new file: both wrote the
  index, and what one of them added was lost. The lock is taken again
  until it is of the file that is there, and a lock file made by
  another `xbps-rindex` is not removed. See doc/divergences.md.
- `xbps-rindex -s` wrote back the index as it was before it had the
  lock, as xbps 0.60.7 does: packages that were added while it waited,
  or while it asked for the passphrase, were gone from the repository.
  It reads the index again once it has the lock. See
  doc/divergences.md.
- `xbps-rindex -r` removed the file of a package that was put in the
  repository, and in its index, while it read the index, as xbps 0.60.7
  does. It lists the files first and reads the index after. See
  doc/divergences.md.
- `xbps-pkgdb`, for a symlink with `./` in it that was made to lead out
  of the root directory, printed the full path of what it leads to;
  xbps 0.60.7 cuts it by the length of the root directory's path. The
  message is the same again.
- A small package that is cut short or damaged behind its metadata was
  taken for a good one by `xbps-rindex -a`, which put it in the index:
  only as much was decompressed as was needed to find `props.plist`.
  xbps 0.60.7 decompresses 64 KiB or more before it looks at anything,
  and says "failed to open archive". So does slxbps now, for gzip,
  bzip2, xz and zstd. What follows the end of a gzip or bzip2 stream
  and is no other stream is left alone, as libarchive does, also when it
  starts like one.
- `xbps-rindex -a` put a package with an empty `INSTALL.msg` in the
  index, as `<data/>`, which the C library does not read: xbps 0.60.7
  then failed to open the whole repository ("failed to parse index").
  The package is left out, as the C tool leaves it out, and `slxbps
  index` counts it among the files it cannot read. See
  doc/divergences.md.
- `xbps-create --alternatives` with a group name of more than 128
  characters made a package that nothing could read. The group is left
  out, as xbps 0.60.7 does.
- A property list with a key of no characters (`<key></key>`) was
  refused, and with it a package, a repository or a package database
  that has one. xbps 0.60.7 takes it as any other key.
- An archive that is not compressed and ends in the padding behind a
  member was taken for a whole one. A repository index
  (`xbps-rindex --compression none`) that was cut there, before
  `stage.plist`, was read as an old index without a stage, and the next
  `xbps-rindex -a` lost the staged packages. It is refused, with the
  texts libarchive has for archives that are cut short, as xbps 0.60.7
  refuses it; one that is cut in the zeros at its end is read, as there.
  So is an archive that ends behind the extended header of a long file
  name: a package that was cut there was installed without the rest of
  its files, and no error. `xbps-query --cat` exits with the status of
  xbps 0.60.7 (84) for an archive that ends inside a header.
- A file that could not be unpacked to its end had the size of what was
  written and the mode it was made with. It has the size, owner, mode
  and times that the package gives it, as with xbps 0.60.7; that the
  package failed to unpack is said as before.
- A large package compressed with xz or zstd that was damaged at its
  very end, or had something behind it, was installed; xbps 0.60.7
  fails to unpack it. The data of every compression comes in blocks as
  large as libarchive's, and none of a block that has an error in it is
  used. (Damage that came after the package was put in the repository
  index is found by its hash before that.)
- A package database, or a repository index, with a number that does not
  fit in 64 bits is refused with "Numerical result out of range", as
  with xbps 0.60.7, and `xbps-query -l` ends with that status (222); it
  was "Invalid argument" and 234. `xbps-dgraph` names the reason a
  database could not be read in place of "No such file or directory",
  and `xbps-pkgdb -a` says once that it could not.
- A repository whose `stage.plist` is no property list is refused with
  "reading stage: (null)", the text of xbps 0.60.7, where "invalid
  property list" was printed.
- `xbps-alternatives -s` on a package database whose groups are no
  dictionary does nothing and ends with status 0, as with xbps 0.60.7;
  it failed with "No such file or directory" and 1.
- `slxbps list-keys` marks an accepted key of less than 1024 bits
  `too-short` and ends with status 1; it was `ok`, though nothing is
  verified with it. `slxbps status` says the same of a repository signed
  with one, in place of "NOT ACCEPTED".
- `slxbps index --signed-by` refuses a name with a control character:
  `xbps-rindex` signs with it, and no `xbps-install` of slxbps would
  import the key of that repository.
- A package whose signature XBPS calls not valid because the key of its
  repository was never accepted (`--yes` does not accept one) was
  explained as an old copy in the cache, with the advice to clear that.
  slxbps now names the repository and the command that asks about its
  key.

- `slxbps` run under `nohup`, or as a background job of a script, no
  longer makes its tools end on the hangup or the interrupt (SIGHUP,
  SIGINT) it was told to ignore: they ignore it too. For SIGQUIT and
  SIGTERM nothing changes: the Go runtime does not keep that they were
  ignored.
- `xbps-install A B C`, where a dependency needs a newer `A` than the
  first repository that has it and another repository has that one: a
  package asked for after `A` was passed over, so that what it depends
  on was not installed with it, or packages came before the ones they
  need. The packages asked for are now the ones that were named,
  whichever of them a newer version replaces, and the newer `A` is not
  marked as an automatic installation. xbps 0.60.7 does the same as
  slxbps did, or uses the entry it released (the package twice in the
  transaction, or a crash); see doc/divergences.md.
- A dependency that the installed version of a package does not
  satisfy and that the repositories have only as a virtual package of
  another one, which is not installed: that package was queued as an
  update, `xbps-install` printed "name ( -> version)" for it and the
  transaction failed before anything was unpacked (status 2). It is
  installed now, as an automatic installation.
  xbps 0.60.7 fails an assertion there; see doc/divergences.md.
- `xbps-uunshare` passes a signal on to its command only as long as the
  command has not been waited for. In the instant between the two the
  number could already be that of another process, which got the signal.
- On a terminal the percentage in front of a download of `xbps-install`
  is that of all that the transaction downloads, as with xbps 0.60.7. It
  was that of the file, which the second percentage of the line is
  already. When the server does not say how large a file is, it is 0 and
  not a large negative number. The time comes from the clock that nobody
  sets: when the time of day was set back during a download, no progress
  was shown until it had caught up.
- The progress of a download is counted in pieces of 4096 bytes, as with
  xbps 0.60.7, and not as the data happens to arrive: the first line for
  a small file could say `44%` where the C tool says `100%`.
- Ctrl-\ (SIGQUIT) ends an `xbps-*` tool as it ends that of xbps 0.60.7:
  killed by the signal, status 131 in the shell. It printed a dump of the
  goroutines and ended with status 2, which is also ENOENT. So do
  SIGABRT, SIGILL, SIGTRAP, SIGSTKFLT and SIGSYS.
- A fault in a tool (a panic) still prints where it was, and ends the
  tool as a crash ends a C one, by SIGABRT and not with status 2. One
  while a package was unpacked removed the files list of the version that
  was installed; it stays. A SIGSEGV, SIGBUS or SIGFPE that another
  process sent is no such fault: the tools and `slxbps` are killed by it
  and print nothing, as with xbps 0.60.7.
- `slxbps hold`, `unhold`, `mark`, `repolock`, `repounlock` and
  `configure-pending` fail, and say why, when the package database could
  not be written. On a full disk `xbps-pkgdb` and `xbps-reconfigure`, of C
  and of Go, change nothing, say nothing and end with status 0, which was
  taken for success; the marks and states are read again now. An
  `upgrade --exclude` that could not take its hold off again forgot that
  it had put it there; the next operation takes it off.
- Ctrl-\ at a question of `slxbps`, or a fault in it, ends it in the same
  way as the tools; it printed the same dump.
- A tool killed while it wrote the package database or a files list left
  its temporary file (`.plist.NUMBER`) in `/var/db/xbps` for ever. The
  next tool that takes the lock of the package database removes such
  files, those of the C tools (`.plistXXXXXX`) too, and a kill leaves one
  less often.
- The directory that `list-upgrades -x` or a dry run with `--exclude` left
  when it was killed is removed a day later also where another process
  has the number of that run by then. Its name says when the process
  began, in ticks since the boot, and which boot it was.
  So does that of a repository of cached files that a killed takeback or
  `downgrade` left under `/var/db/slxbps`. A file or a link with the name
  of one, and another user's directory, is left alone there too.

- `xbps-query --regex` (`-s`, `-s -p` and `-o`) takes the regular
  expressions of xbps, POSIX extended ones as glibc has them, instead of
  handing the pattern to Go's: `\<gtk\>` finds the word, `a**` and
  `[[.-.]]` are valid, `(?i)a` and `^*` are not, `\d` is a "d", `[\.]` has
  a backslash in it, and a mistake is named as regerror(3) names it. A
  letter is an ASCII one, and a byte a character, as in the C locale the
  tool runs in. Back-references are the exception: see
  doc/divergences.md.
- The files of `xbps.d`, and what `include=` and `preserve=` name, are
  those glob(3) finds, as in xbps. Hidden files are not among them (see
  "Changed"), and a pattern with a `[` that is not closed named nothing
  instead of the file of that name, so `preserve=` of it was lost.
- A path with `..` behind a symbolic link names the directory above what
  the link points to, as realpath(3) has it, and not the one the link is
  in: for the destination directory of xbps-create, where the target of a
  link with `./` in it was written wrong into the package, for `-D` of
  xbps-checkvers, the arguments of xbps-fbulk, and a relative repository.
- "invalid option -- '...'" names the byte that is no option, as
  getopt(3) does. One above 0x7f came out as the two bytes of a
  character that nobody wrote.
- xbps-fbulk: packages that need each other, one of which needs a package
  that fails, fail once each. The tool went around the loop, writing to
  the log in `deps/`, until its stack had 1 GB, and died.
- `xbps-install` with a package database that is there and cannot be read
  (damaged, or no permission) stops before it changes anything, as xbps
  0.60.7 does, with the errno as status. It went on, unpacked the
  packages, whose files then belonged to no package or replaced those of
  the version that was recorded, and failed when it was to record them.
- Over a package database that cannot be read, `xbps-install -n` and
  `-u`, `xbps-remove -o`, `-O` and `-OO` and `xbps-pkgdb -a` and
  `xbps-pkgdb PKG` end with an error. They said what was wrong and ended
  with 0, as if there were nothing to do. `xbps-remove -OO`, and so
  `slxbps delete-cache --all --uninstalled`, removed every package of the
  cache then: none was installed, by such a database. Over the tools of
  xbps, `slxbps check` and `delete-cache --all` refuse by themselves:
  `xbps-pkgdb` 0.60.7 can write an empty database over the damaged one.

### Tests

- The unit tests hold as root and as the root of a user namespace
  (`unshare -r`, a rootless container), and as root they leave nothing
  on the machine: they made the lock of slxbps under `/` and `/mnt`. They
  hold where `TMPDIR` has a space too, and skip
  what needs `127.0.0.1` where the loopback interface is down.
- `tests/perf` compares the processor time and the memory of the Go tools
  with those of the C tools, on an index of 8000 packages and a system of
  300, in the container of `tests/container`. It asserts ratios, and is
  run by hand.
- The comparisons of `tests/real` no longer pass when both sets of
  tools fail alike or print nothing alike. That of `xbps-rindex` in
  `builder.sh` had compared the hash of nothing with itself: the image
  lacked the `zstd` program `tar` needs.
- Three cases of the container suite that failed now and then no longer
  do: two printed the free space of the disk, which changes between the
  run of the C tools and that of the Go ones, and one depended on how the
  threads of the C `xbps-remove -O` take turns on standard error.

### Documentation

- `doc/divergences.md` lists a package installed with `--reproducible`
  and then locked to its repository (`xbps-pkgdb -m repolock`): xbps
  0.60.7 reads a pointer that nothing set and fails an assertion when
  it is null; slxbps says "not found in repository pool". Two container
  cases.
- `slxbps help`, its manual page and the zsh completion no longer say
  that `-y` answers every question: the import of a repository key is
  asked with it too, as by `xbps-install`.
- `tools/stats` counts the steps of the front-end suite as the suite
  runs them (541, not 532; the suite now checks the two agree) and no
  longer counts `TestMain` as a test.
- A tool run with standard input, output or error closed gets
  `/dev/null` there, so none of its own files can receive its messages;
  where the C tools then fail with `EBADF`, this is listed in
  `doc/divergences.md` and pinned by container cases.
- `doc/divergences.md` says what a `<data>` element with wrong base64 does
  to the package database and to the index of a repository: xbps 0.60.7
  may take either for a missing one and write a new one over it.

## [1.55.0] - 2026-12-27

What the repository index says, which is not signed, no longer decides
what a transaction does to the system: alternatives, the name and the
origin of a package, the marks of the package database, and what was
verified in the package must agree with it; nothing outside the root
directory is removed or written through a link. Downloads follow
libfetch's environment (HTTP_AUTH, proxies, SOCKS_PROXY, CA, CRL and
client certificates, CONNECTION_TIMEOUT). The slxbps command gains
graph, update-repo and list-available by repository, --from, fetch
from a local repository, and a history that records repository
updates. Several commands are faster. HTTPS_PROXY is no longer read,
as in xbps 0.60.7.

### Security

- The alternatives of a package that is installed or updated are those
  of the package, read once its signature or hash is checked, and not
  what the repository index says they are. The index is not signed: as
  in xbps 0.60.7, whoever served it could have root replace any path by
  a symlink (`/etc/shadow:x`) with a package that is validly signed,
  and again later from the package database, when the package was
  removed, updated or chosen with `xbps-alternatives -s`. See
  doc/divergences.md.
- The name of a package a transaction acts on is the name of its
  `pkgver`, and its origin the repository whose index has it, and not
  a `pkgname` and a `repository` that the index gives the entry. The
  index is not signed: as in xbps 0.60.7, an entry `T-1.0_1` with the
  `pkgname` of an installed package V had `xbps-install T` remove V's
  files and put T in its place in the package database, and an entry
  of a signed remote repository that named a configured local
  repository had the file of that name there installed on the word of
  the hash in the same entry, with no signature checked. See
  doc/divergences.md.
- An entry that a repository index has under another name than the
  one of its `pkgver` is not found. As in xbps 0.60.7, an index with
  `V-4.0_1` under the name T had `xbps-install -u`, with T and a newer
  V installed and V on hold, put V back to 4.0_1 and take its hold
  off: the version and the hold looked at were those of T. See
  doc/divergences.md.
- `hold`, `repolock`, `automatic-install` and `alternatives-update`
  in an entry of a repository index are dropped. These are the marks
  of an installed package, the user's and the library's, and the index
  is not signed: as in xbps 0.60.7, an index that put `hold` on a
  package kept it from being installed, or from ever being updated,
  with no message and status 0; with `automatic-install` a package
  asked for by name went with the next `xbps-remove -o`; with
  `alternatives-update` a removed package stayed the current provider
  of its alternatives groups. See doc/divergences.md.
- `replaced`, `install-date` and `metafile-sha256` in an entry of a
  repository index are dropped too: the library records them itself
  for an installed package. As in xbps 0.60.7, a package installed
  from an entry with `replaced` could be removed from under the
  packages that depend on it, with no word of it. See
  doc/divergences.md.
- An entry of a repository index whose `pkgver` or `architecture`
  has a slash is not found. The name of the binary package is made of
  the two: as in xbps 0.60.7, an entry `../x/E-1.0_1` had the file of
  that name in a directory beside the cache directory verified and,
  when its signature was not the repository's, removed with its
  `.sig2`. See doc/divergences.md.
- What a package depends on, provides, conflicts with, replaces and
  reverts, the shared libraries it needs and has, and whether the
  files of its old version stay, are compared with the `props.plist`
  of the package once it is verified: when the repository index says
  something else the transaction ends ("FILE: [files] KEY mismatch
  between repodata and binpkg.", status 234) before anything is
  removed or unpacked. The index is not signed: as in xbps 0.60.7, an
  index that had a package replace another had the other removed, one
  that had an old version revert the installed one had it put back,
  and one that changed dependencies, conflicts or `preserve` decided
  what else was installed, or removed. The `architecture` is
  compared as well: a package for another machine under the file name
  of one for this was installed. See doc/divergences.md.
- A package in the cache directory that its repository has built
  again since, under the same version and with other dependencies, is
  not installed in place of the new one: it is removed from the cache
  with its signature and the repository's is downloaded, once ("FILE:
  the cached package is not the one the repository has now (KEY),
  fetching it again..."). xbps 0.60.7 installs the old file with the
  dependencies of the new index. `xbps-install -D` replaces such a
  file as well. See doc/divergences.md.
- A link of an alternatives group that would be outside the root
  directory, by `..` or through a directory that is a symlink out of
  it, is refused before anything is made for that entry ("symlink LINK
  -> TARGET would be made outside the root directory", the transaction
  fails; the entries before it are linked by then), and is left alone
  when the group's links are removed, as is a symlink in a directory
  beside the root directory that xbps 0.60.7 takes for the link of an
  entry with a relative target. With `-r DIR`, xbps
  0.60.7 replaces a file outside `DIR` by the symlink and makes
  directories there. This holds for a package that says so itself and
  for a package database written before. See doc/divergences.md.
- Removing or updating a package under `-r DIR` removes nothing
  outside `DIR`. The paths removed are those of the package's files
  list in the package database of that root, followed from `DIR` as
  the kernel follows them: as in xbps 0.60.7, a path with `..` in a
  list that somebody else prepared, or a directory of the root that is
  now a symlink to a place outside it, had `xbps-remove -r DIR` and
  `xbps-install -r DIR -u` as root delete the file found there, on the
  system the tool runs on, when it had the recorded contents, and a
  symlink or an empty directory whatever it was. Such a path is left
  alone (`-d` says so); the package is removed as before. A symlink
  that stays inside the root directory is followed as before. See
  doc/divergences.md.
- A package whose name has a slash in it is not unpacked. Its files
  list is written in the metadata directory under its name: as in xbps
  0.60.7, a package of a local repository named
  `x/../../../../../outside/y` that brought the directory
  `var/db/xbps/.x` had `xbps-install -r DIR` write `y-files.plist`
  outside `DIR`. The transaction fails with "Invalid argument". See
  doc/divergences.md.
- The lock file of `slxbps`, `var/db/slxbps/lock`, was readable by all,
  and who can read a file can lock it: any user could have root's
  `install`, `upgrade` and `remove` wait for ever. It is made `0600`,
  and one that is there is made so by the next operation.

### Added

- Notices: `install` and `upgrade` print `/usr/share/slxbps/notices/NAME`
  before XBPS asks, of each package a dry run says is installed anew;
  a dry run prints them after the plan. A package says through it what
  another is to its system: Sunlight's `slinit-services` says that
  `runit-void` is an optional init and does not replace slinit.

- `update-repo REPOSITORY...`, as eopkg's: the indexes of the
  repositories named are fetched, by their names in `list-repo` or
  their URLs, and no other; that of a disabled one too.
- `upgrade --from REPOSITORY`, as eopkg's `upgrade --repository`: the
  versions that repository has, by its name in `list-repo` or its URL,
  and nothing of the others; `list-upgrades --from REPOSITORY` shows it
  first.
- `list-newest REPOSITORY...`, as eopkg's: only what came new to the
  repositories named, by their names in `list-repo` or their URLs;
  `--last N` counts the times one of them had something new.
- `list-installed --needed-by`: each package with one installed on
  request that needs it, the nearest, and the dependencies between them;
  with `-a` it is the parent that eopkg's `list-installed --automatic`
  names. `why` shows them all, for one package.
- `list-installed --long` and `list-available --long`, as eopkg's: each
  package described as `list-upgrades --long` does, what it is, its
  homepage and where its changes are told, from the package database or
  the indexes; with `--json` too.
- `index --compression FORMAT`, as `xbps-rindex` has it: the index is
  written with `none`, `gzip`, `bzip2`, `lz4`, `xz` or `zstd`, also when
  its format is all that changes.
- `list-available REPOSITORY...`, as eopkg's: the packages of several
  repositories, where it took one.
- `info --from REPOSITORY`, as eopkg's `info --repo`: the package as
  that repository has it, installed or not and whichever repository it
  would be installed from; with `--files`, `--property`, `--short` and
  `--json` too.
- `files --size` (`-s`), as eopkg's `info --files --sort-by size`: the
  files of a package with the size each has in it, the largest first,
  and the sum; of the installed package, one of the repositories or a
  package file, and with `--json`.
- `history` lists an `update-repo` that found an index changed, as
  eopkg's does: how many packages came to the indexes, are at another
  version and are gone; `history N` for each repository, `--json` with
  the SHA-256 of each index before and after. There is no way back from
  one: `--takeback` and `--revert` of it are refused and `--undo` passes
  over it. `--keep` and `history-keep` do not count them, and the newest
  50 are kept. The format of the entries is the same, and an earlier
  slxbps lists one as an operation that changed no package.
- `remove-repo`, `enable-repo` and `disable-repo` take several
  repositories, as eopkg's do. When one of those named is not there,
  or cannot be changed so, none is.
- `fetch` brings the packages of a repository that is a directory too,
  as eopkg's does: XBPS downloads none of those, and `fetch` left
  nothing and ended with 0. They are copied with their signatures, and
  only when they are the files the index has.
- `--from` can be given several times, to `fetch`, `upgrade`,
  `list-upgrades`, `info` and `search`: those repositories are asked, the
  first one first; only the last one counted.
- `graph`: the installed packages and what each depends on as one graph
  for Graphviz, or the packages named with all they need, or with
  `--reverse` all that needs them; `-o FILE` writes it to a file.
  `depends --graph` draws one package, as `xbps-dgraph` does.
- An option of eopkg that slxbps has not, as `--component`,
  `--security-only`, `--bandwidth-limit`, `--username` or `--exclude`
  of `install`, is answered
  with why and what comes nearest, as its commands are; more of those it
  has under another name are answered with that name: `--installdb`,
  `--files-path`, `--xml`, `--at`, `--ignore-comar`, and
  `--ignore-dependency` of the commands that remove.

### Changed

- The tools read package databases and repository indexes faster and in
  less memory: with the index of Void Linux, `xbps-query -Rs` and
  `xbps-install -un` take about half the time they took, and
  `xbps-query -Ro FILE` on a local repository and `xbps-query -RX` too.
  Their output is the same.
- `status` reads the indexes while `xbps-install -un` works out the
  upgrades, not before it, and `depends --tree` and `rdepends --tree`
  look each package up once: about half the time, and the same output.
- `history` reads each entry of the record once to list them, not twice:
  with the faster parsing, a list of 500 operations takes about a third
  of the time.

### Fixed

- A size from 2^63/100 bytes up, which no package has and a repository
  index can give as `installed_size`, was printed in full and with
  another sign than xbps 0.60.7 prints it ("need -84467440737095516B"
  where xbps says "need 999999"). The number wraps in the C code and
  is cut to six characters there; `xbps-install` now prints the same.

- A directory that the administrator has made a symlink to another
  directory of the same root (`/usr/share/fonts` to
  `/srv/fonts`) was replaced by a real directory whenever a package
  with files below it was installed again or updated, even when every
  such file already had the package's contents: `xbps-install` did not
  look at what is in a member's place through any symlink, and so
  extracted the member, which removes a symlink on the way. xbps
  0.60.7 finds the file, sees that its contents are the package's, and
  leaves it and the symlink. slxbps does again, for a symlink that
  stays inside the root directory; one that leads out of it is still
  not looked through (doc/divergences.md). A file with other contents
  is extracted and the symlink becomes a directory, in both.
- `--repository NAME`, with the name a repository has in `list-repo` as
  eopkg's `upgrade --repository` takes it, went to XBPS as a directory
  that is not there, and the command went on with every configured
  repository. It is refused, with the command that asks that repository
  alone (`upgrade --from NAME`). A URL, a path and what is there under
  that name are taken as before.
- `check --config PACKAGE`, eopkg's name of `check --conf-files`, took
  the package for the configuration directory, since `--config DIR` is
  a global option, and checked every package against it with status 0.
  After `check`, `--config` with a word that is no path is refused with
  the name of `--conf-files`; `--config=DIR` and `--config ./DIR` are a
  directory as before.
- `status` counted the packages on hold that have a newer version among
  those an upgrade would change: "2 packages would change", and
  `upgrades: 2` in the JSON, of which one stays as it is.
- `search` with several patterns gave a version that two repositories
  have the description of the last one; it is the first's, as with one
  pattern and with `--json`.
- `search` on a terminal cut a long line by bytes, as the tool does,
  which could leave half a letter ("é") before the dots, and cut lines
  that fit; it counts letters.
- `needs-restart` listed a process that ended while it was looked at,
  without a name and as of user -1.
- `needs-restart` where `/proc` is not mounted, in a chroot say, said
  "No running program uses a file that was replaced" with status 0; it
  is an error, status 1. `status` gives `restart.processes` as null.
- `check --conf-files` passed over a package whose list of files cannot
  be read, and could end with "Every configuration file is as its
  package has it"; when the package has configuration files that is
  said on standard error, and the status is 1.
- What packages and repository indexes say of themselves (names,
  descriptions, home pages) is printed on a terminal with its control
  characters made `?`, in the tables, `search`, `blame`, `why`,
  `info --short`, `depends --tree`, `list-available --uninstalled`,
  `list-upgrades --long`, `provides --hint` and "did you mean". An index
  is not signed, and could rewrite the screen. In a pipe the text is as
  it was; what `xbps-query` writes itself is as XBPS writes it.
- A query whose output could not be written, to a full disk say, ended
  with status 0; it says "write error" and ends with 1.
- A password in a repository URL is `***` in all that `slxbps` itself
  prints, as the manual said and only some commands did: `add-repo`,
  `list-repo`, `enable-repo`, `disable-repo`, `repo-priority`,
  `remove-repo` and their errors, `list-upgrades`, `list-installed -i`,
  `provides`, `blame` and `info --json`, tables and JSON alike. What
  the tools print themselves (`Updating repository`, the key question,
  `-v`, `-d`), their command line as `ps` shows it and the package
  database have it as before: the manual says where.
- `repo-priority`, and `disable-repo` of a repository of a system file,
  write a new file with the mode of the one the line comes from: a file
  made `0600` for a token in its URL became readable by everybody.
- `add-repo` makes the file of a repository whose URL has a token as
  its user (`https://TOKEN@host/`) `0600`, as one with a password.
- `-r DIR add-repo` with a link out of `DIR` on the way makes no
  directory there before it refuses.
- A repository file that is rewritten keeps its owner and group, not
  only its mode.
- The commands that change repositories take the lock of `slxbps`: of
  two at once on one file, `disable-repo` of one line and of another,
  the first change was lost.
- `merge-conf` gives the mode and owner of the file it replaces to the
  new version itself, and not through a link put in its place while the
  question waited: whoever may write in the directory of a
  configuration file could have the mode of any file changed by root.
- `-r DIR merge-conf` leaves alone, and says so, a configuration file
  whose directory is a link out of `DIR`: it merged the host's.
- As root, `slxbps` runs no tool that another user may change wherever
  it found it, in `PATH` or beside itself, not only in `SLXBPS_TOOLS`.
- `list-keys` shows the control characters of a signer's name, which the
  repository chose, as `?`: they could hide or forge lines of the table.
- A notice is shown as text: control characters as `?`, and no more than
  16 KiB of it, where a file of any size was read whole and printed.
- `downgrade` read the installed packages before it had the lock: when
  it waited for another slxbps, it went on from the state that one had
  found, and put back at an older version a package that one had just
  removed, or left a version that was no longer there. The state is
  read under the lock, as `history --takeback` reads it.
- `history --takeback`, `--undo`, `--revert` and `downgrade` with
  `--repack` (or `repack=true`) took the hold and the repository lock
  off the packages whose version changes before they repacked the
  versions that go. Repacking is done by slxbps itself: Ctrl-C during it
  ended slxbps with the marks off and nothing to put them back, and the
  next upgrade took a package the user had on hold. The marks come off
  after the repacking, just before the tools run.
- An operation whose state before could not be written to the history
  (a full disk, say) and whose own entry then could (the removal freed
  the room) was recorded against an older state, or as the first entry
  against none: a `remove` showed as "+N" packages installed, and
  `history --revert` of it offered to remove them. The state before is
  written first, as a snapshot or as "external"; when that fails again
  the operation is left for the next one to find.
- `depends --full` of a package with a dependency that nothing in the
  repositories satisfies ended with status 19 and not a word; it says
  which dependency, and of which package.
- `files` and `info --files` of a package whose file is gone from a local
  repository, or whose list of files is gone from beside the package
  database, said "no package foo, installed or in the repositories";
  they say that its files cannot be read. The status is 2 as before.
- `files`, `show-file`, `info --files` and `why` take the name of a
  virtual package for the package that provides it, as `info`, `depends`
  and `rdepends` do; they said there was no such package.
- `info --property` given twice showed the properties of the last one
  only; it shows those of each, as `check --only` runs the checks of each.
- With no repository configured, `files`, `info`, `depends`, `rdepends`
  and `show-file` of a name that is not installed printed nothing and
  ended with 95: they say that there is no such package, and end with 2.
- `info`, `depends` and `rdepends` of a virtual package that an installed
  package provides, and no repository has, said that there is no such
  package: they show the installed one, as `files` does.
- `search --property` given twice searched the last property only and
  dropped the others without a word: it is refused, as several patterns
  with it are, since XBPS searches one property a run.
- `upgrade -r NAME`, with the name of a repository as eopkg's `-r`
  takes it, worked on a root directory of that name, which was not
  there. It is refused with status 64 and the command that asks that
  repository (`upgrade --from NAME`). A directory that is there, a new
  one whose name no repository has, and `./NAME` are taken as before.
- `check --conf-files foo foo` listed the files of foo twice.
- A password in a repository URL is `***` too in the errors about an
  index that cannot be read, of the commands that read the indexes
  themselves (`info --json`, `status`, `depends --tree`), and when
  `import` says that a repository of the file is not configured.

- bash completion of `slxbps`: after `-s` (of `info`, say) and after
  `merge-conf -k` nothing was completed.
- `xbps-install` and `xbps-alternatives -s` with an alternative that is
  not `link:target` end as xbps 0.60.7 does: "Unknown error -1", and
  status 255 from `xbps-install`. They said "Invalid argument" and 22,
  which is what upstream returns only after 0.60.7.
- A package or repository index with a member that ends before the
  size its header gives is reported as xbps reports it, "Truncated tar
  archive detected while reading data", and fails with `EINVAL`
  (`xbps-query --repository=... -f`: status 22, was 5).
- A repository index whose `stage.plist` cannot be read is refused, as
  xbps refuses it; a read error there passed for the end of an index
  that has no stage, and the repository was used. For each of the three
  members of an index, the line that says which one could not be read
  is printed ("failed to open repository: ...: failed to read index:
  ...").
- `merge-conf` refuses a new version that is a hard link: put in its
  place while the question waited, it is a regular file and opens as
  one, and the file elsewhere it is got the mode and owner of yours.
- `-r DIR merge-conf` found the directory of a file in `DIR` before its
  question and walked the path again after the answer: a directory
  moved aside meanwhile, a link out of `DIR` in its place, had the
  host's file replaced. The directory is opened once, through no link
  out of `DIR`, and the answer carried out in it. A link with an
  absolute target on the way counts as one out of `DIR` now, wherever
  it leads.
- As root, `merge-conf` ran `diff` and `needs-restart` ran `slinitctl`
  from `PATH` wherever they were found, when the tools were no longer.
  One that another user may change is not run: `merge-conf` says that
  the files cannot be compared here, `needs-restart` names no service.
- The check that a tool is root's alone took `..` in the way to it as
  text: after a link, a target as `link/..` among them, it looked at the
  directory the link is in and not the one above where it leads, which
  is where the tool is run from.
- `-r DIR add-repo` and the other commands that change repositories,
  since they take the lock, made `var/db/slxbps/lock` where `DIR/var`
  leads when that is a link out of `DIR`: on the host. They make
  nothing there and go on without the lock.
- `info PACKAGE` and `info -p repository PACKAGE` printed the URL of the
  package's repository with its password, as `xbps-query` writes it:
  that output is shown with the password as `***`, as `info --json` has
  it.
- The password was hidden in the first URL of a sentence only: an error
  that names two repositories showed that of the second. And an `@`
  after the host, or further on in a sentence, was taken for the end of
  a password and the host before it hidden.
- A tool that root does not run because another user may change it was
  reported as "cannot find": the message says it was found and is
  refused, why, and that `SLXBPS_TOOLS=/usr/bin` says which to run.
- `merge-conf --use-new` gave the new version the mode of yours and not
  its access list (ACL). With a list, the group's bits of the mode are
  the mask: a file its group could not read, with a named user who
  could, was replaced by one the group reads. The list goes with the
  mode and the owner; when it cannot be set, both files are left as
  they were, with no `FILE.old` made.
- With one URL on two lines of a repository file, `disable-repo NAME#2`,
  `enable-repo`, `remove-repo` and `repo-priority` changed the first
  line that has the URL, not the one named.
- `merge-conf` gave `diff` the paths of the two files: a named pipe put
  in the place of one, after they were listed and while an earlier
  question waited, had `diff` and with it `merge-conf` wait for ever.
  The files are opened as regular files and `diff` reads those.
- `merge-conf` shows what `diff` prints of the two files with their
  control characters, but the tab, as `?` on a terminal: a file could
  rewrite the screen its changes are judged on. In a pipe it is as it
  was.
- `index` shows the names of the files of the directory, and what a
  package or the index says it holds, with control characters as `?`
  on a terminal, in its lists and in its complaints.
- `XBPS_PASSPHRASE`, the passphrase of a signing key, went with the
  rest of the environment to every tool, and from `xbps-install`,
  `xbps-remove` and `xbps-reconfigure` to the scripts of packages. Only
  `xbps-rindex` gets it, when `index --sign-key` has it sign.
- The history listed a file whose name has a sign where a digit goes
  (`+0000007.plist`) as the entry of that number, and after entry
  99999999 wrote the next one under a name of nine digits that it never
  listed again: the operation was recorded and lost. Only eight digits
  name an entry, and past the last number the record says that none is
  left.
- A new entry of the history was not on the disk when the operation
  ended: the file was synced and the directory that names it was not,
  so a power loss could take the record of an operation just made. The
  directory is synced too. A half-written entry that a killed slxbps
  left under a temporary name (`.new-*`) stayed for good; one older
  than an hour is removed when the next entry is written.
- With a root directory whose name has `*`, `?` or `[` in it (`-r
  'ro[o]t'`), the repositories that a killed takeback left under
  `var/db/slxbps` were looked for with the name as a pattern: those of
  that root were not removed, and those of a directory beside it that
  the pattern matches were, without its lock. The directory is read.
- `upgrade --repack` (or `repack=true`) made a package file of every
  installed package on hold that has a newer version, at each upgrade,
  though such a package stays as it is: XBPS's dry run names it with the
  version it would get and the action `hold`.
- `delete-cache` by a user with a cache of their own (`-c DIR`) cleaned
  it and then failed, status 1, with "permission denied" for each
  package file the system keeps for going back under `var/db/slxbps`;
  its dry run said it would remove them. Those files are said once to be
  left, for root to remove, and the command ends with 0.
- An operation whose lock file could not be opened ran without the lock
  and without a word: with `var/db/slxbps/lock` as a symbolic link
  (never followed), or where root could not make or open the file. Two
  slxbps could then change the packages at once, each recording the
  other's change as its own. It now says why and ends with 1 before
  anything runs. Somebody who is not root and may not write there, and
  anybody under a read-only root, goes on without the lock as before.
- `history --takeback`, `--undo`, `--revert`, `downgrade` and
  `check --reinstall` take the hold and the repository lock off the
  packages they install over, and put them back at the end. A slxbps
  killed in between (SIGKILL, out of memory, power) left the marks off
  for good, and the next upgrade took a package the user had on hold.
  The names are now written to `var/db/slxbps/hold-lifted` and
  `repolock-lifted` while the marks are off, and the next operation
  that changes packages puts them back on those still installed and
  says so, as for `upgrade --exclude`.
- `merge-conf --use-new` left on the new version an access list (ACL)
  it had from a default one of its directory when yours has none: with
  yours `0640`, a user named in that list read the merged file and
  could not read yours. Without a list on yours, the new version has
  none.
- `merge-conf --use-new` of a file with an access list set the mode of
  yours on the new version before the list: for that moment, and for
  good when the list could not be set, the file's group had what the
  mask allows. The group's bits stay off until the list is set.
- A repository or file URL whose password has a `?` or a `#`
  (`http://user:se?cret@host/`) was refused by the tools with "invalid
  port" where xbps takes it and sends the password. The user and the
  password are read as libfetch reads them: all before the `@` that
  comes before the first `/`, the user up to a `:`; `%XX` that is not
  hexadecimal is taken as written, and an empty `@` sends nothing.
- A pattern with an equivalence class or a collating symbol in brackets
  (`foo[[.-.]]1*`), with a character class that does not exist
  (`[[:alph:]]`) or that ends in a backslash matches what it does with
  xbps, which has fnmatch(3) of glibc.
- `xbps-uhelper`, `xbps-digest` and `xbps-fetch` buffer what they print
  on standard output as the C tools do, so that with `2>&1` in a pipe
  results and errors come in the same order.
- `xbps-uhelper fetch` with several files ends with the status of the
  last one also when that file is identical with the remote one: it was
  1 after a failure before it.
- `xbps-digest -m ""` is "unsupported digest mode", as any mode other
  than `sha256`; it was taken as not given.
- The text for a status that is no errno, as of a script that exits with
  255, is glibc's "Unknown error 255", not "Errno 255".
- An architecture of 64 characters or more, in `XBPS_ARCH` or a
  configuration file, and a `rootdir` or `cachedir` of 512 or more in a
  configuration file are errors, as in xbps.
- A transaction that only removes packages fails, with the status of the
  script, when a REMOVE script fails in its `post` or `purge` action: it
  was reported and `xbps-remove` ended with "N removed" and status 0.
- `xbps-rindex --sign` with a key file whose first private key is an EC or
  DSA key says that it cannot read the RSA key; it went on to an RSA key
  behind it.
- `xbps-install` writes out each line of the progress of a download when
  its output is no terminal, as xbps does. It kept them until the file
  was there, so that a log showed nothing for a slow download, and the
  error of one that was cut came before its progress.
- `-r`, `-C` and `-c` with a directory of more characters than the
  library has room for (512, for `-r` with `/usr/share/xbps.d` behind it)
  end with "No buffer space available". An absolute `-C` or `-c` that long
  is cut by xbps, and another directory used; see doc/divergences.md.

- A user or a password of more than 256 bytes in a URL is refused by the
  tools, as xbps refuses it, with its message and status; it was sent.
- `HTTP_AUTH` (`basic:REALM:USER:PASSWORD`) was ignored by the tools. As
  with xbps it is sent to a server that asks for credentials, when the
  URL has no user and password.
- The tools take the proxy from the environment as xbps does:
  `HTTP_PROXY` (or `http_proxy`) for `https://` URLs too, only an
  `http://` one, port 3128 when it names none, for the loopback as well;
  `HTTPS_PROXY` is not read. `NO_PROXY` has the ends of names. An https
  mirror with only `HTTP_PROXY` set was asked past the proxy. **Who has
  only `HTTPS_PROXY` set, or a proxy without `http://`, has to set
  `HTTP_PROXY=http://HOST:PORT`.**
- `HTTP_PROXY_AUTH` was ignored by the tools. As with xbps it goes to a
  proxy whose URL has no user and password.
- `SSL_CA_CERT_FILE` and `SSL_CA_CERT_PATH` were ignored by the tools: a
  mirror with a certificate of a private authority could not be used.
  They are read as xbps reads them. `SSL_NO_VERIFY_PEER` and
  `SSL_NO_VERIFY_HOSTNAME` still have no effect.
- `SSL_CLIENT_CERT_FILE` and `SSL_CLIENT_KEY_FILE` were ignored by the
  tools; as with xbps the certificate is shown to a server that asks.
- `CONNECTION_TIMEOUT` was ignored by the tools. As with xbps it is for
  how long a connection is waited for, in milliseconds.
- When a mirror refuses the connection, or cannot be reached,
  `xbps-install` ends with the status it has with xbps (3, or 12 when
  there is no way to it); it was 17.
- `FETCH_BIND_ADDRESS`, `FORCE_IPV4` and `FORCE_IPV6`, which libfetch
  reads, were ignored by the tools.
- `SOCKS_PROXY` was ignored by the tools, which went to the server
  directly and looked its name up themselves. As with xbps every
  connection is made by the proxy, or fails. `CONNECTION_TIMEOUT` is
  for the proxy's answers too, which xbps waits for without a limit.
- Of a directory of `SSL_CA_CERT_PATH` only the files OpenSSL looks for
  are trusted: `HASH.0`, `HASH.1` and so on without a gap, with the hash
  of the subject of the certificate in them.
- `SSL_CRL_FILE` was ignored by the tools, without a word. As with xbps
  every certificate of the server's chain, the authority's own too, has
  to have a list in force there that does not name it. A list of one of
  its issuers that does not verify, or has a critical extension,
  refuses the connection.

## [1.54.0] - 2026-12-10

list-upgrades shows, with --install-info, what the package database
says of each version installed beside the one that comes, as eopkg's
list-upgrades --install-info. The xbps-* tools are those of 1.53.0.

### Added

- `list-upgrades --install-info` (`-i`), as eopkg's: each package of the
  upgrade with what the package database says of the version installed,
  as `list-installed --install-info` has it: why it was installed, hold
  and lock, when, and from which repository; `install_info` in the JSON.
  Not with `--long`.

## [1.53.0] - 2026-12-10

The slxbps command takes back one operation of the history and keeps
what came after it (history --revert), tries again a run a download
stopped (--retry and download-retries), exports and imports the
packages asked for, shows the versions a package can be had in and
downgrades to one, says what the history records of one package, and
fetches the index of a repository as it is added (add-repo --sync).
Of the xbps-* tools, xbps-uunshare and xbps-dgraph fail as upstream's
do on two more kinds of kernel.

### Added

- `add-repo --sync` (`-S`): the index of the repository added is
  fetched at once, and its key asked about, as eopkg's `add-repo`
  does; the others are not fetched.
- `history --revert N`: what operation N did is taken back, and nothing
  else, as `dnf history undo N`. What it installed is removed, what it
  removed comes back, what it upgraded or rebuilt returns to the version
  and build before, a mark it changed is put back; what was done since
  stays. A package whose version, build or presence is no longer what N
  left is not touched, and named on standard error; so is one N
  installed that was marked or held since, or that a package which
  stays depends on. It goes the way of
  `--takeback`, with its options, and is recorded as `revert`.
- `history --package NAME` (`-p`): every recorded operation that changed
  a package, oldest first, and how: installed, upgraded or downgraded
  from one version to another, rebuilt, marked (hold, repolock,
  automatic or manual, its state), removed; `present` where the record
  starts with a snapshot that had it. Several names add a column;
  `--last N` keeps the last N changes; `--json` gives
  `{id, date, type, status, command, name, change, old, new, marks}`.
  A change made since the last entry, outside slxbps, is said after the
  list; a name in no operation and not installed is said with the names
  it is close to, status 2. As `dnf history list NAME`.
- `export` and `import FILE`: the packages asked for, their marks, the
  dependencies on hold or locked, the repositories and the alternatives
  chosen, written as a file of one directive a line (`package NAME
  hold`, `repository URL`, `alternative GROUP PACKAGE`; a password in a
  URL as `***`), and brought onto another system: what is missing in
  one transaction, then the marks and the alternatives. Nothing is
  removed and no repository is added (a missing one is said); a line
  not understood stops it with its number before anything is done, as
  does a control character. A virtual name gets its marks on the
  package installed for it; an alternative is chosen after the install,
  its package come as a dependency too. One operation of the history;
  `-n` shows the plan; `export --json`.
- `versions PACKAGE` (`vs`): the versions of a package that can be had,
  newest first, and where: installed, the repositories that have it,
  the cache (with a signature that stands, or not), the files slxbps
  kept. As `dnf list --showduplicates`. `--json`; a package with no
  version anywhere is said, status 2, with `--json` too (`[]`).
- `downgrade PACKAGE [VERSION]`: installs the version given, or the
  newest one older than the one installed, from where `versions` found
  it, the way `history --takeback` goes back: a cached file only with a
  signature by a key of a repository in use (`--unverified` otherwise),
  the marks kept, `--hold` to stay there, one operation of the history.
  A newer or the same version is refused and says so. Completions offer
  the versions after the package.
- `search-file --quiet` (`-q`): the names of the packages only, once
  each, as eopkg's; `search-file --json`: `{pattern, package, pkgver,
  path, type, target}` a line of `xbps-query -o`.
- `--retry N` and the setting `download-retries=N`: a run of
  `xbps-install` that stopped because a package or its signature could
  not be downloaded is run again, up to N times (0 to 10), after 2 s,
  then twice as long each time, at most a minute. XBPS downloads and
  checks every package before it unpacks one, so such a run changed
  nothing; what came whole stays in the cache. Any other failure is
  not tried again, and the question, answered once, is not asked again.
  Given to a command that downloads no package, `--retry` is an error. eopkg's `--retry-attempts`. `status` shows the
  setting.
- eopkg's `--repo`, `--output-dir` and `--explicit` are answered with
  the names they have here (`--from`, `--output`, `--manual`) where the
  command has them; `search --repo` offered `--regex` before. eopkg's
  `search --summary` is answered with `--property short_desc`, the
  option and the value it takes.
- `fetch --from REPOSITORY`: from that repository alone, by its name in
  `list-repo` or its URL, as eopkg's `fetch --repo`.
- Completions of `history -t`, `--since` and `history N` offer the
  numbers of the operations recorded; zsh with the kind and the date of
  each.

### Changed

- `history --takeback` and `--undo` go back through a function of their
  own that `downgrade` shares: no change in what they do or say.
- `search-file`: a path that no package has is said ("no installed
  package has /x", as eopkg does), and the status is then 2 (ENOENT)
  where it was 0. The other paths are looked for all the same.

### Fixed

- `xbps-uunshare` under AppArmor's restriction of unprivileged user
  namespaces (`kernel.apparmor_restrict_unprivileged_userns=1`, as on
  Ubuntu): the re-exec of `/proc/self/exe` that the profile refuses is
  made by the executable's path, and the tool fails as upstream does,
  "failed to write to /proc/self/uid_map (Operation not permitted)",
  status 1, not "failed to unshare ... (Permission denied)", status 99.
- `xbps-dgraph -c DIR`: the errno of a directory given as the
  configuration file is what the kernel's mmap() says, as proplib's is
  (`ENODEV` on newer kernels, `EACCES` on others), not always `EACCES`.
- bash completion: `depends -t`, `rdepends -t` (`--tree`, which takes
  nothing) completed no package after them, as if `-t` took a value as
  history's does; and the commands with one operand counted options as
  operands (`depends --full <TAB>` offered nothing). They count the
  operands now.
- `upgrade --exclude-from FILE` asked what FILE is and then opened it:
  one swapped for a FIFO between the two had it wait for a writer. It
  is opened without waiting and asked about through the descriptor, as
  `import` does.

## [1.52.0] - 2026-12-09

The slxbps command finds the package of a command or a library, says
what still runs replaced files after an upgrade, draws the trees of
dependencies and of what depends on a package, merges the new versions
of configuration files, and answers a mistyped package name with the
names it is close to. The xbps-* tools are those of 1.51.2.

### Added

- `provides` (`pv`): the packages that have a command (`htop`, or
  `/usr/bin/htop`), a shared library (`libssl.so.3`, or
  `/usr/lib/libssl.so.3`) or a virtual
  package (`awk`), from the repository indexes alone, which list the
  commands of every package as `cmd:NAME`: no file list is fetched, as
  `search-file --available` does. The name is matched whole and as
  written (the tools search without regard to case: `LS` is not `ls`),
  a package is listed from the first repository that has it, as XBPS
  installs it, and `[*]` marks the version installed; `--installed` asks the package
  database, `--json` gives `{name, kind, pkgver, installed,
  repository}`. A name nothing provides is said, with status 2.
- `needs-restart` (`nr`): the processes that still run code from a
  file an update or a removal took away (`/proc/PID/maps`, an
  executable mapping, " (deleted)"; a cache a trigger wrote anew is data
  and not counted),
  under `/usr`, `/opt`, `/lib*`, `/bin` or `/sbin`, with the package
  that has the file now and, under slinit, the service each process
  belongs to (`slinitctl whoami PID`, a column only when one is named);
  and a reboot when the running kernel's modules are gone while other
  kernels are installed. As root all
  processes, otherwise the user's (said, also under hidepid);
  processes of containers or other root directories are left out and
  counted; names are printed with control characters as `?`; `--json`. As xtools'
  xcheckrestart, built in. After an operation that changed the
  packages of `/`, on a terminal, a faint line says how many processes
  that operation left running replaced code, and that it made a reboot
  needed, when there is something to say; `status` has a `Restart:` line then, and `--json` a
  `restart` object.
- doc/slxbps.md: "Coming from apt, dnf or pacman", the usual tasks
  side by side with the slxbps command for each, and the two things
  XBPS does its own way (the xbps package first; the first repository
  wins).
- A command-not-found hook for bash and zsh,
  `/usr/share/slxbps/command-not-found.sh`: sourced in `~/.bashrc` or
  `~/.zshrc`, it says which package has a command that was not found
  (`"slxbps install htop" installs it`), that the installed package
  that has it is out of `PATH`, or that an upgrade of an installed one
  brings it. It runs `provides --hint`, which prints that one line or
  nothing.
- `rdepends --tree` (`-t`): the whole tree of what depends on a
  package, and on those, drawn as `depends --tree` draws: what goes
  with it, and through what. From the package database, or from the
  indexes with `-a`, where an index of the dependencies of every
  package is made once: xbps_rpool_get_pkg_revdeps() goes through all
  of them for each package, which for glibc's 74505 lines took
  more than two minutes on a test machine; now a second, with the same packages for each (checked
  against it for 612 names and pkgvers of the Void and Sunlight
  indexes).
- `search` lists once a version that two repositories have: with a
  mirror of Void beside its own repository, `search vim` listed vim,
  gvim and the others twice. Another version stays listed. On no
  terminal the lines are those of the tool, as they were, but for
  that; `--property` is still the tool's own output.
- A package name not found gets the names it is close to, after the
  error: "slxbps: pyhton3: did you mean python3, python or python2?".
  For `install`, `remove`, `info`, `depends`, `why`, `check` and the
  others that take a package; installed names for what must be
  installed, those of the repositories too otherwise. One or two
  letters off, or two swapped (Damerau-Levenshtein), the reach
  growing with the name; read only after a failure.
- `merge-conf` (`mc`): the configuration files that an update left a
  `FILE.new-VERSION` beside, because they were changed here: `diff -u`
  of each, then keep yours, use the new one (yours kept as
  `FILE.old`; the file replaced at once, never missing), or leave
  both; `--keep` / `--use-new` for all without asking, `-n` to see
  what they would do; with several new versions the newest is merged.
  As pacdiff or etc-update. `status` points to it for "To merge".
  The bash and zsh completions offer the files that have a new
  version waiting.
  Only `.new-VERSION_REVISION` is taken, not a copy such as
  `.new-1.0_1.bak`; a file named twice is merged once; yours is kept
  as `FILE.old`, or `FILE.old.1` and on when that is taken, never
  removed; the new version gets the mode and owner of yours.
- `depends --tree` (`-t`): the whole tree of dependencies drawn, a
  package a line under what needs it, as pactree does; a package that
  comes again is marked `(above)`, one nothing satisfies, absent or of another version, `(nothing satisfies it)`,
  a cycle so. Read from the package database or the repository indexes
  (47 ms for firefox), the same packages as `--full`.
- `list-newest --since DATE`, as eopkg's: what was noticed from that
  day on (`2026-12-01`, or `2026-12-01 18:00`, local time), in place of
  the last N times of `--last`.
- `list-upgrades --long` (`-l`), as eopkg's: after the table, each
  package that comes with what it is, its homepage and where its
  changes are told (the `changelog` of the index, which xbps-src
  fills in for most packages); `--json` has them as `short_desc`,
  `homepage` and `changelog`.

## [1.51.2] - 2026-12-09

slxbps, where it replaces xbps, is kept from removal as xbps is.

### Fixed

- `slxbps` itself was not kept from removal where it replaces xbps: the
  package manager was the package named xbps alone, so on a root
  without a base meta package `slxbps remove slxbps` took the tools
  away. slxbps is the package manager as xbps is now; the one goes
  where the other comes in its place in the same operation (`install
  xbps` to go back to the C tools, a takeback to a state that had it,
  `install slxbps`), and nowhere else.

## [1.51.1] - 2026-12-09

What the first system that runs slxbps in place of xbps found: a
signature that XBPS says is not valid is explained.

### Added

- When XBPS stops at "the RSA signature is not valid!", slxbps says
  what it most often is: a copy of the same version from another
  repository in the cache (Void's, from before the repository in use
  had a build of its own), which XBPS removed; that `delete-cache`
  removes the others like it; and that a new download failing the
  same way is not to be installed. Found on a system whose cache had
  Void's `tree-2.3.2_1` after the Sunlight mirror published its own.

## [1.51.0] - 2026-12-09

The `slxbps` command made safe to run as root and checked on real
upgrades: nothing of its own written through another user's links, no
tool run from a directory another user may change, what the system
needs not removed. eopkg's options are recognised, `info` and `status`
say more, and going back stops before it is left half done.

### Security

- As root, slxbps writes nothing of its own through a symbolic link
  under the root directory that another user may have made: a command
  is refused when a path of its state (`var`, `var/db/slxbps` and what
  is in it) is a link that user owns or in a directory that user may
  write (a `/var` of root's on another disk is taken), and the note of
  what `upgrade --exclude` holds is opened with `O_NOFOLLOW`, as is the
  lock. Under a root directory that another user may write, a link
  there had root create or truncate files wherever it pointed.
- `--purge` takes no path of the package database out of the root
  directory, by `..` or through a directory that is a link.
- A repository file that is a link out of the root directory, or in a
  configuration directory that is one (`etc/xbps.d` a link to the
  host's), is not written through by `add-repo`, `disable-repo`,
  `enable-repo`, `remove-repo` or `repo-priority`; a `-C` directory
  given out of the root directory is written as given. A new
  repository file with a password in its URL
  is made readable by its owner alone (0600).
- A FIFO in place of `/etc/slxbps.conf` is refused instead of waited
  on.
- As root, a tool in `SLXBPS_TOOLS` is run only when it and every
  directory above it may be changed by root alone: `sudo -E` keeps a
  user's environment, and the variable would have root run what that
  user put there. A link on the way is followed, and where it leads
  asked the same. In a user namespace (a container, `unshare -r`), a
  file of an owner the namespace does not map, as the system's root
  is, counts as root's; one of another user of the namespace does
  not.
- `history --takeback`/`--undo` and `check --reinstall` install a file
  of the cache that another user may change (a `-c DIR` of a user's)
  from a copy, made in slxbps's own directory, whose signature must
  still be there and stand: a file changed, or its signature taken
  away, between the check and the installation is not what gets
  installed. A cache that root alone may change is linked to, as
  before.
  The repository of copies a killed takeback left under
  `var/db/slxbps` is removed by the next operation that takes the
  lock.

### Added

- `slxbps check --only CHECKS`: some of the checks of xbps-pkgdb,
  `files`, `dependencies` (`deps`), `alternatives`, `pkgdb`;
  `--only deps` is quick.
- `slxbps configure-pending --deps` (`-x`) configures the dependencies
  of the packages named too; `--ignore PACKAGE` (`-i`) leaves one out
  when all are configured.
- `slxbps alternatives --package PACKAGE`: the groups of one package.
- `slxbps help COMMAND` shows examples, a few command lines with what
  each does; slxbps.1 has them all under EXAMPLES. A test runs every
  example, so that none is refused.
- A command of eopkg that slxbps has not (`clean`, `rebuild-db`,
  `list-components`, `delta`, `build`, `emerge`, or a short name of
  one) is answered with why and what comes nearest, not with "unknown
  command".
- `slxbps status` says of a remote repository when its index last
  changed, by the time its server gave it ("index of 2026-12-05
  10:00"; `dated` in `--json`): a mirror no longer kept up shows as
  an old date however often `update-repo` fetches it.
- The bash and zsh completions of `slxbps install` and `fetch` offer the
  packages of the repositories, as upstream's do for xbps-install,
  once something is typed; `install` still offers package files when
  what is typed is a path.
- On a terminal, `slxbps info` of an installed package ends with what
  the repositories have of it, as eopkg shows both: "In the
  repositories: nano-9.3_1, an update", "the same version", an older
  one, or not there. In a pipe the output is the tool's alone.
- A long option mistyped is answered with the nearest one, as a
  command is: `unknown option --dyr-run`, `Did you mean "--dry-run"?`.
  An option of eopkg's that slxbps has under another name is answered
  with that name: `--reinstall` is `--force`, `--bypass-update-repo`
  `--no-sync`, `--fetch-only` `--download-only`, `--destdir`
  `--rootdir`, `--yes-all` `--yes`.
- On a terminal, an operation that slxbps records ends with a line
  that says its number and how to take it back ("Recorded as operation
  12: ... "slxbps history --undo" takes it back."); nothing is added
  in a pipe.
- `slxbps update-repo --force` (`-f`), as eopkg's: every index is
  fetched whole again, which mends a damaged copy; XBPS fetches only
  an index newer than the copy. Each copy is dated to the epoch for
  the fetch, and stays meanwhile for whatever else reads it; when the
  fetch fails, a copy not fetched gets its date back.
- `slxbps depends --graph PACKAGE`: the whole dependency tree as a
  graph for Graphviz (`xbps-dgraph -f`), installed or in the
  repositories; not with `--repository`, which xbps-dgraph does not
  have, and with its default colours whatever `./xbps-dgraph.conf`
  the current directory has.
- A command that changes the system, run by a user who may not write
  where it changes (the package database, `/etc/xbps.d`, the cache,
  the keys), says so before it asks or runs anything, and that it is
  for root: "install changes /var/db/xbps, which this user cannot
  write: run it as root". `--download-only` asks it of the cache
  alone, which may be the user's own. The tools said "failed to check whether the root directory is
  writable", and `history --undo` asked its question first.
- `slxbps remove`, `autoremove`, `remove-orphans` and `history
  --takeback`/`--undo` refuse to remove what the system needs to work,
  as eopkg refuses what is in `system.base`: the base meta packages
  (`base-system`, `sunlight-base`, ...) with all they depend on,
  `xbps`, `slinit`, and the package of the kernel that runs. They say
  which and why; `--ignore-safety` removes them all the same. `install`
  and `upgrade` refuse the same way a new package that replaces one of
  them, by a dry run made after the indexes are fetched, so that what
  is checked is what is done. A package needed only as one provider of a virtual package
  (`awk`) may go while another provides it.
- Colours on the terminal, as eopkg has them: table headers, the
  actions of a plan, the states of `check`, `list-keys` and
  `list-pending`, the installed mark and the matches of `search`, the
  `slxbps:` of errors. Never in a pipe or a file; `--no-color`,
  `NO_COLOR` and `TERM=dumb` turn them off. On a terminal `search`
  cuts its lines to the width as `xbps-query` does, with several
  patterns too.
- `slxbps list-installed --install-info` (`-i`), as eopkg has: a table
  of version, why each package is there, hold and lock, the date and
  the repository; `--json` too. `slxbps info --short` (`-s`): one line
  a package, `pkgver - description`.
- `slxbps list-available REPO` and `slxbps search --from REPO`: only
  that repository, by its name in `list-repo` or its URL, as eopkg's
  `list-available REPO` and `search --repository`.

### Fixed

- `history --takeback`/`--undo` refused to remove what only the newer
  versions of a base meta package's dependencies needed, though going
  back puts the older ones back (a real image upgraded and gone back
  to). What a base meta package that stays needs is asked of the state
  gone back to now; the meta packages themselves, the package manager
  and the kernel that runs are refused as before. Versions that cannot
  be had are said before that, as --ignore-safety would not help.

- `history --takeback`/`--undo` while the xbps package had an update
  removed what it had to remove and then stopped, XBPS installing no
  old version before that update: the way back was left half gone. It
  stops before changing anything now, and says to `slxbps upgrade
  xbps` first.

- The Go fetch asked a server with `If-Modified-Since: Thu, 01 Jan 1970`
  of a copy of the epoch, and took a file of the epoch for unchanged,
  where libfetch asks nothing (`last_modified > 0`, http.c and
  file.c) and fetches it whole.

## [1.50.0] - 2026-12-08

The `slxbps` command: a front end in the style of Solus's eopkg, in
front of the `xbps-*` tools, which are unchanged. It works over the C
tools as well. See doc/slxbps.md.

### Added

- `slxbps remove --purge`, and `autoremove`, `remove-orphans`, as eopkg
  has: the files changed since installation go too, configuration files
  among them (the tool's `-f`), and so do the files
  `<file>.new-<version>` XBPS left beside configuration files at
  upgrades, which belong to no package and which nothing removed: once
  the packages are gone, and only with a version for a suffix. `-n`
  names them.
- `slxbps search` takes several patterns, as eopkg's does: the
  packages each of them finds, each looked for as it would be alone.
- `slxbps search-file` takes several paths, as eopkg's does, and
  `--regex`, which `xbps-query -o` has.
- `slxbps`, a command in front of the tools, with the subcommands and
  short names of Solus's eopkg (`slxbps install`, `it`, `upgrade`,
  `up`, `list-upgrades`, `lu`, ...): 44 commands, each naming the xbps
  tool it runs in its help. It works over the C tools as well. The
  `xbps-*` tools themselves are unchanged. See doc/slxbps.md.
- `slxbps history`: a record of the operations that changed the
  packages, changes made outside slxbps included, and `--takeback N`
  to bring the packages back to the state after an operation. Old
  versions come from the repositories or from the package cache, there
  only with a signature that verifies.
- `slxbps history --undo` goes back to the state before the last
  change; `history --keep N` removes all but the newest N entries of
  the record.
- `slxbps delete-cache` keeps the cached packages that a state of the
  history has and no repository has any more, which `xbps-remove -O`
  removes: they are what a takeback needs. `--all` cleans as XBPS
  does.
- `slxbps list-upgrades --sync` fetches the indexes in a run of its
  own: `xbps-install -n -u -S` fetches nothing, and the list was that
  of the old indexes. `list-upgrades`, `upgrade` and `update-repo` say
  that no repository is enabled instead of finding nothing to do.
  `add-repo` accepts the URL of a disabled repository.
- `tests/real/frontend.sh`: the `slxbps` command on an old Void Linux
  image, upgraded and then changed and gone back with real packages.
- `slxbps install FILE.xbps` installs package files, as `eopkg
  install` does: through a temporary repository of links to them,
  before the others. The package, version and architecture are read
  from the file's properties; no signature is asked, as for a local
  repository; a file older than the installed package needs `--force`.
  A copy of what was installed is kept in `/var/db/slxbps/files`, so
  that `history --takeback` can go back to that version;
  `delete-cache` removes the copies no state of the record needs.
- A second review of the `slxbps` command: `delete-cache` also keeps
  the cached packages of the versions installed now, and removes
  nothing when an entry of the history cannot be read; a repository
  command given a URL that two repositories have acts on the enabled
  one, or asks for the name; `history --undo` passes over entries it
  has nothing to do for; `-n upgrade` and `-n install --sync` say
  that a dry run fetches no index.
- `slxbps status`: the packages, pending ones and orphans, the
  repositories with whether each is indexed and signed, the upgrades
  waiting, the cache and the last operation, in a few lines or as
  JSON. It changes nothing and fetches nothing.
- `slxbps search --regex` and `--property PROP`, `info --property
  PROP,...` (with `--json` too) and `configure-pending [--force]
  PACKAGE...`: options of `xbps-query` and `xbps-reconfigure` that
  the command did not pass on.
- One `slxbps` changes the packages of a root directory at a time: a
  lock on `/var/db/slxbps/lock` is held from before the state is read
  until the operation is recorded, and a second one waits and says
  so.
- A third review, of package files: a file is kept only when the
  package database has its version with its hash, so that another
  build of an installed version is never kept as that version; kept
  also when the transaction failed after installing it; a signed
  cached package comes before a kept file in a takeback; half-made
  copies are cleared; the copy is checked again before it is
  installed; odd characters in a file's version are refused;
  `search` passes its pattern after `--`; `-n list-upgrades --sync`
  says that it fetched nothing.
- `slxbps history --since N` shows what changed since an operation;
  `list-installed --size` lists the packages, or a subset, by the
  space they take; the bash completion of `install` completes
  package files.
- `slxbps history --takeback`, `--undo`, `--snapshot` and `--keep`
  and `delete-cache` read the state and the record after they have
  the lock, not before: one that had waited for another slxbps went
  on with the state from before that one's change, and a takeback
  could end in a state that was not the one asked for, or
  `delete-cache` remove the file an installation had just kept.
- Packages that an interrupted `upgrade --exclude` left on hold are
  released one by one: a name that was removed since no longer keeps
  the others on hold, and what cannot be released stays noted and is
  said each time. `upgrade --exclude xbps`, or the xbps package on
  hold, while it has an update is explained instead of tried twice.
- Fuzz targets for what the `slxbps` command reads of its own:
  `FuzzRepoConf` and `FuzzHistoryEntry`.
- `slxbps check --conf-files` lists the configuration files that were
  changed since their package installed them, or are missing.
- The history records the build of each package, the hash XBPS keeps
  of its list of files. A version built again and installed over
  itself is recorded as a change (`rebuilt`, also in the JSON), and
  `history --undo` and `--takeback` go back to the build that was
  there: a cached or kept file of another build is not taken for it,
  and the kept files hold more than one build of a version. Entries
  written before this tell no builds apart. A going back that could
  only install another build says so and fails; `delete-cache` keeps
  cached packages of a recorded build.
- `slxbps status` says when the list of `list-newest` cannot be read:
  nothing more is written to it until it is put right, and the fetches
  that would add to it say nothing.
- `slxbps info`, `files`, `depends` and `show-file` take a package
  file (`slxbps info ./foo-1.0_1.x86_64.xbps`), as eopkg's `info`
  does: asked through a repository made of the file for that run, as
  `install` makes one.
- `slxbps check --cache` holds every downloaded package of the cache
  against the signature beside it (made with an accepted key of a
  configured repository) or, failing that, against the SHA-256 an
  index has for that version, and fails when a file has a signature
  that does not stand: what `history --undo` would install from,
  checked before it is needed. `--json` gives the state of each file.
- `slxbps index [DIRECTORY]`, as eopkg has: one command that makes or
  brings up to date the index of a directory of package files, in
  front of the modes of `xbps-rindex`. It adds the files that are new
  or newer, drops from the index what is no longer there, with
  `--remove-obsolete` names and, after a question, removes the files
  the index does not name, and with `--sign-key FILE --signed-by NAME`
  signs the repository and the packages that have no signature made
  with that key. It says what is not as it should be (a file that is
  no package, a package without a signature in a signed repository)
  and ends with status 1 then. `-n` shows what
  would be done.
- A dry run (`-n`) of `install`, `upgrade`, `remove`, `autoremove`,
  `remove-orphans` and `fetch` shows what would be done as
  `list-upgrades` does, a table and the sum of what is downloaded and
  what the disk gains or loses, in place of the tool's lines. A run
  that only downloads (`fetch`, `--download-only`) says "download" and
  nothing of the disk; a package that goes has no new version; a
  package file is named as such, not by the temporary repository made
  for it.
- `slxbps list-newest`, as eopkg has: the packages that came new to
  the repositories, or at a new version, since their indexes were
  fetched before. An index of XBPS has no dates, so slxbps remembers
  what each repository had and notes the differences when an index
  changes (`internal/reponews`).
- `slxbps config`: the configuration as XBPS ends up with it after
  every file of `xbps.d`, which no tool shows; `--json` too.
- `slxbps list-keys` and `remove-key`: the repository keys accepted on
  the system, which XBPS has no tool to show or take away. Each key
  with its fingerprint, size, signer and the repositories it signs;
  a key file that holds another key than its name says is reported,
  which XBPS does not check. `remove-key` ends the trust in one.
  `status` says when a signed repository's key is not accepted, or a
  key file is faulty; its JSON has `keys` and, for a repository,
  `key_accepted`.
- `slxbps --json search` and `--json list-available`: the packages
  found as `{name, version, pkgver, installed, description}`.
  `--json depends`, `rdepends` and `files`: their lines as a list,
  a file as `{path, target}`.
- `slxbps search --name`, as eopkg has: only the packages that have
  the text in their name or version, not those that have it in the
  description alone.
- `slxbps list-installed --date`: the packages, or a subset, with when
  each was installed or last updated, the latest first; `--json` has
  `install_date`.
- `slxbps upgrade --exclude-from FILE`, as eopkg has: the installed
  packages whose name matches a line of the file (`linux*`) stay at
  their version for the run. Unlike eopkg, a file that is named and
  cannot be read stops the upgrade.
- The help of `slxbps` and of each command fits a terminal of 80
  columns: the descriptions of options and commands are folded.
- `slxbps install` and `upgrade` take `--unpack-only`, `--staging` and
  `--reproducible`, the `-U`, `--staging` and `--reproducible` of
  `xbps-install`. The run that updates the `xbps` package first is
  given them too, and `--ignore-file-conflicts`, which it was not.
- `slxbps upgrade --download-only` and `install --download-only` no
  longer install an update of the `xbps` package when a download
  fails: `xbps-install` ends such a failure with the status it has for
  "update xbps first".
- When `xbps-install` ends with status 16 and the `xbps` package has
  no update, `slxbps` no longer tries to update it: the tool's own
  error stands (a signature that cannot be fetched ends that way).
- `slxbps --ignore-conf-repos` and `--memory-sync`, the `-i` and `-M`
  of `xbps-install` and `xbps-query`: only the repositories given
  with `-R`, and remote indexes fetched into memory without being
  written. What slxbps reads itself follows them too. `--memory-sync`
  is refused with `update-repo` and `--sync`, which write the indexes,
  and `--ignore-conf-repos` with `delete-cache`.
- `slxbps check --reinstall` installs again the packages whose files
  are missing or not what the package had, at the version and in the
  build that is installed, from the repositories, a signed package of
  the cache or a kept file, and checks them again. XBPS can say that
  a file is broken and has nothing that puts it right short of
  `xbps-install -f`, which takes whatever version the repositories
  have now. `-n` shows what would be done.
- `slxbps list-upgrades` ends with how much there is to download and
  how much more or less the disk holds afterwards; the JSON has
  `download_size` and `installed_size` for each package.
- `<rootdir>/etc/slxbps.conf` holds settings of the `slxbps` command.
  `repack=true` makes every operation that has `--repack` work as if
  it were given; `--no-repack` leaves it out for one run. A file that
  cannot be understood stops the operation before it starts.
  `history-keep=N` leaves the newest N operations in the history
  each time one is recorded. No operation that changes the packages
  starts while the file is wrong.
  `slxbps status` shows the setting, or what is wrong with the file
  (`settings` in the JSON). `history --takeback` and `--undo` take
  `--repack` and `--no-repack` too, and follow the setting.
- `slxbps check --conf-files` also lists the `<file>.new-<version>`
  files that XBPS left beside changed configuration files (column
  TO MERGE, `new` in the JSON), so that what an upgrade asked to be
  merged can be found afterwards.
  `slxbps status` says how many files have one waiting (`to_merge`
  in the JSON).
- `slxbps history` refuses `--last` with anything but the list, and
  `--unverified` without `--takeback` or `--undo`, instead of ignoring
  them.
- `check --conf-files` does not follow a link, or wait on a pipe, put
  in the place of a configuration file: it is reported as changed.
- `slxbps status` says whether the last change can be undone: where
  `history --undo` would go and how many of the versions it needs are
  nowhere to be had (`history.undo` in the JSON).
- `slxbps repack PACKAGE...` makes the package file of an installed
  version again, out of its files, and keeps it for `history
  --takeback` and `--undo`; `--repack` given to `upgrade`, `install`,
  `remove`, `autoremove` or `remove-orphans` does it for every
  version the operation replaces or removes. Going back no longer depends on
  the old version being in the cache. A package is repacked only
  when its files are the ones installed, by the hashes of the
  package database, and its links lead where the package had them;
  one with changed files is refused. A file of the same version and
  another build does not count as being there already.
- Options of eopkg that had no counterpart: `slxbps upgrade
  --exclude PACKAGE` (on hold for the run, released after it, or by
  the next operation when the run was killed),
  `upgrade --download-only`, `--ignore-file-conflicts` for `install`
  and `upgrade`, `list-installed --automatic`, `list-available
  --uninstalled`.
- `slxbps add-repo`, `remove-repo`, `enable-repo`, `disable-repo`,
  `repo-priority`, `list-repo`: repositories by name, kept as files of
  `xbps.d` that XBPS reads as before; files a package owns are
  overridden, not edited.
- `slxbps depends`, `rdepends`, `files`, `show-file`: what
  `xbps-query -x`, `-X`, `-f` and `--cat` give, of the installed
  package or of the repositories' as `info` does. `mark auto|manual`,
  `repolock`, `repounlock`: `xbps-pkgdb -m`, recorded in the history.
  `alternatives`: lists the groups and with `--set` chooses the
  current one.
- `slxbps why PACKAGE`: whether a package was installed on request or
  as a dependency, and the requested packages that need it, each with
  the chain of dependencies.
- `slxbps --dry-run` is honoured or refused: the commands that
  install, remove, upgrade, fetch and clean the cache show what they
  would do; one that changes something and cannot show it first
  (`hold`, `mark`, `configure-pending`, the repository commands)
  refuses the option instead of making the change.
- `slxbps --json`: `list-installed`, `list-upgrades`, `list-pending`,
  `list-repo`, `info`, `history` and `why` give their result as a JSON
  document, for scripts; the tables are for people.
- `slxbps(1)`, and completions of the command for bash and zsh,
  installed by `make install`. A test fails when a command or option
  of the code is missing from them.
- `tests/frontend`: the command tried in the Void container over both
  sets of tools.

## [1.49.0] - 2026-12-08

The first release: all 16 tools of XBPS 0.60.7. `xbps-uhelper -V`
reports the XBPS version, as scripts expect, and this release after
`GIT:`. What the tools have and have not been tried on is in
[SECURITY.md](SECURITY.md#what-has-not-been-done).

### Security
- Hardening beyond xbps 0.60.7, each in doc/divergences.md: nothing
  outside the root directory is removed or changed on the way to
  extracting a hostile member; a script that the unsigned repository
  index carries for a package is not run; members without `./` are
  refused.

### Fixed
- The tools build for 32-bit targets (i686, armv7); `pkg/xbps` did not
  compile there.
- A pax global header in a package or an index is read past, as
  libarchive does; it was reported as an invalid member.
- HTTP requests carry the headers libfetch sends: `User-Agent:
  xbps/2.0` (or `HTTP_USER_AGENT`), `Accept: */*`, `Referer` from
  `HTTP_REFERER`, and no `Accept-Encoding`. Void's mirrors answered
  "Too Many Requests" after some twenty files to the User-Agent slxbps
  sent before.
- A file that is not a tar archive is refused when it is opened, with
  libarchive's error (EILSEQ), as upstream; before, a damaged package
  or index gave "unexpected EOF" later or no error.
- "unrecognized option" and "is ambiguous" print the whole word,
  `=value` included, as glibc's getopt_long.
- Writing a property list over a directory reports EISDIR, as proplib.

### Dependencies
- `github.com/dsnet/compress` (bzip2 writer) and `golang.org/x/crypto`
  (scrypt, for encrypted private keys); both BSD-3-Clause, pure Go.

### Added
- `pkg/plist`: the proplib object model and XML format, reading what
  the C library reads and writing byte-identical output.
- `pkg/xbps`: the read side of libxbps — configuration (`xbps.d`),
  package database, repository indexes and pool, version comparison
  and package patterns, virtual packages, dependency trees, orphans,
  archive access (gzip, bzip2, xz, lz4, zstd; local or over HTTP).
- `pkg/xbps`: RSA signature verification of binary packages
  (`xbps_verify_signature`, `xbps_verify_file_signature`) against the
  key imported for the repository; fails closed. Checked against a
  signature made by the Void build servers.
- `pkg/xbps`: downloads (`xbps_fetch_file_dest`, with SHA-256) over HTTP
  and HTTPS: written to `<file>.part` and renamed when complete, resumed
  with `Range`, conditional on the local file's time, progress
  callback. A server that ignores `Range` restarts the file instead of
  corrupting it (doc/divergences.md).
- `xbps-fetch`: every option, upstream's progress lines and error
  texts. `-v` is accepted and prints no connection trace.
- `xbps-uhelper fetch`.
- `pkg/xbps`: repository sync (`xbps_repo_sync`, `xbps_rpool_sync`), the
  state callback, and key import (`xbps_repo_key_import`): a
  repository's key is stored only when the callback is shown its
  fingerprint and answers yes.
- `xbps-pkgdb`: the checks, the modes (`auto`, `manual`, `hold`,
  `unhold`, `repolock`, `repounlock`) and `-u`. The first tool that
  writes the package database: under the lock, only when something
  changed, in the bytes the C tool writes. `-a` hashes files on all
  processors and reports in the database's order (doc/divergences.md).
- `pkg/xbps`: the alternatives framework (`xbps_alternatives_set`,
  `xbps_alternatives_register`, `xbps_alternatives_unregister`).
- `xbps-alternatives`: listing, repository mode, setting; what it does
  is also sent to the system log, in the format of syslog(3), unless
  `syslog=false`.
- `pkg/xbps`: running a package's INSTALL and REMOVE scripts
  (`xbps_pkg_exec_script`, `xbps_pkg_exec_buffer`) and configuring
  packages (`xbps_configure_pkg`, `xbps_configure_packages`).
- `xbps-reconfigure`: every option. The first tool that runs code that
  came with a package.
- `pkg/xbps`: transactions (`xbps_transaction_install_pkg`,
  `_update_pkg`, `_update_packages`, `_remove_pkg`,
  `_autoremove_pkgs`, `_prepare`, `_commit`): dependency resolution,
  the checks for replaces, reverse dependencies, conflicts, shared
  libraries and files, obsolete files, download and verification,
  unpacking, registering and removing packages.
- `pkg/xbps`: extraction of package archives with the rules upstream
  asks of libarchive: a member path with `..` is refused, an absolute
  one too, a symlink on the way to a member or in its
  place is removed, never followed; owners by name, set-id bits only
  when the owner could be set.
- `xbps-install` and `xbps-remove`: every option. A package is
  verified, by its signature for a remote repository and by its hash
  for a local one, before any package of the transaction is unpacked.
- `xbps-create`: every option; packages byte-identical to those of
  xbps 0.60.7 when not compressed, and the same tar stream under zstd,
  gzip, bzip2, xz and lz4.
- `xbps-rindex`: add, clean, remove obsoletes, sign a repository, sign
  packages. Repository data and `.sig2` files byte-identical to the C
  tool's; the same lock on `<arch>-repodata.lock`.
- `xbps-checkvers`, `xbps-dgraph`, `xbps-fbulk`: every option.
- `xbps-uchroot` and `xbps-uunshare`: every option. The tools
  re-execute themselves in the new namespaces, a Go program being
  unable to fork without exec.
- `tests/container`: cases that need a privileged container
  (`PRIVILEGED=1`, `cases/*.pcases`).
- `tests/real`: real packages of Void Linux installed, reinstalled,
  reconfigured and removed with the C tools and with the Go tools; the
  two roots must be the same in every path, mode, owner and content.
  The files of each package are packed again by both `xbps-create`
  and indexed by both `xbps-rindex`, with the same bytes expected.
  `tests/real/src.sh` has `xbps-src` build packages with the C tools
  and with the Go tools, on the host and inside the masterdir, through
  `xbps-uunshare` or `xbps-uchroot`, natively or cross, and compares
  them. `tests/real/builder.sh` runs `xbps-checkvers` over the whole
  void-packages tree, `xbps-dgraph` on the real repository and
  `xbps-rindex` with signing on real packages, with both.
  `tests/real/update.sh` brings a Void Linux image of 2024 up to date
  with both and compares the two systems.
- Fuzz targets: `FuzzArchive` (any bytes as a package) and
  `FuzzExtractEntry` (no member name, link target or type changes
  anything beside the root).
- `Makefile`: `make`, `make check`, `make compare`, and `make install`
  with the layout of upstream's (binaries, manual pages, completions,
  configuration and the repository key).
- `file:` URLs and bare absolute paths in downloads (`xbps-fetch`,
  `xbps-uhelper fetch`), with libfetch's rules for them.
- `tests/upstream`: upstream's 295 shell tests, run in the reference
  container with the C tools and with the Go tools in front of them.
- `xbps-digest`, `xbps-uhelper` and
  `xbps-query` (every mode).
- `tests/container`: the Go tools compared, command by command, with
  the C xbps 0.60.7 of a stock Void Linux container.
