# Divergences from the C xbps

slxbps aims to be indistinguishable from the C implementation: same
output, same diagnostics, same exit status. This file lists every place
where it knowingly is not. A divergence that a command line can show has
a case in `tests/container` marked with a leading `! `, so the suite
fails if it disappears as well as if a new one appears; an entry without
such a case says why, or what else holds it.

## A corrupt package database is an error

`pkgdb-0.38.plist` exists but does not parse.

- C xbps 0.60.7: treated as if no database existed. `xbps-query -l`
  prints nothing and exits 0. This is not a decision upstream made: the
  parse failure leaves a stale `errno` behind and the caller reads it as
  ENOENT.
- slxbps: reports that the database cannot be read and fails.

Two mistakes in it have an errno of their own, and both say it, "cannot
access to pkgdb: Numerical result out of range" say, and fail with it: a
number that does not fit in 64 bits, ERANGE, the `size` of a `<data>`
element too, and such a size that there can be no memory for, ENOMEM
(from 2^48 on; what the system refuses below that is EINVAL here). There `xbps-install -u` ends with
a segmentation fault and `xbps-alternatives -l` with an assertion in C,
and with the error alone here.

Wrong base64 in a `<data>` element, `<data>YWJ</data>` say, is such
damage: both refuse the same ones, and both read blanks and line breaks
inside it. The `errno` left behind is that of whatever was done before,
and reading an `<integer>` clears it:

- before the first `<integer>` of the database, C mostly takes it for a
  missing one, as above. `xbps-pkgdb -a` then writes an empty database
  over it, says nothing and exits 0. slxbps says what is wrong, leaves
  the file as it is and exits 1.
- behind one, C says "cannot access to pkgdb: Invalid argument" and ends
  with a failed assertion, status 134; slxbps says the same and goes on
  to its own error.

`xbps-install -y PKG` of both stops before it unpacks anything, with the
`errno` as status, 34 for the number above. With wrong base64 before the
first `<integer>`, and with a file that is empty, cut short or no
property list at all, that is up to the `errno` left behind: C exits 25,
"Inappropriate ioctl for device", when its output is no terminal, and on
a terminal installs the package and writes a database with only that one
over the old one, status 0. slxbps exits 22, "Invalid argument", in both.
A dry run ends the same way in both, without a plan.

What only reads such a database, or takes it for one without packages,
fails too, where C goes on:

- `xbps-pkgdb -a` and `xbps-pkgdb PKG` exit 1 and leave the file. C
  exits 0, and writes an empty database over a file that it takes for a
  missing one, as above; one it has no permission to read stays.
- `xbps-remove -o` exits 1. C finds no orphan and exits 0.
- `xbps-remove -O` and `-OO` exit 1 and remove nothing. To C no package
  is installed, and `-OO` removes every file of the cache, those the
  system could be repaired with among them, and exits 0.
- `xbps-install -u` without a package exits 255, "Unexpected error:
  Invalid argument". C ends with a segmentation fault.

The index of a repository is read the same way. With such a `<data>`
before its first `<integer>`, `xbps-rindex -a` of C says "failed to parse
index: No such file or directory" and writes an index with nothing but
the packages of the command line in it, status 0. slxbps says "Invalid
argument", changes nothing and exits 1, as C does behind an `<integer>`.

Ten cases in `query.cases`, two each in `pkgdb.cases`, `remove.cases`
and `install.cases`, one in `rindex.cases`.

Reason: on the write side, "no database" means "start a new one", which
would replace a damaged database with an empty one.

Two cases in `query.cases`.

## A server that ignores `Range` does not corrupt a resumed download

A `<file>.part` exists from an interrupted run, the request asks for the
rest with `Range: bytes=N-`, and the server answers `200` with the whole
file.

- C xbps 0.60.7: appends the whole file to the `.part` and reports
  success. Observed with `xbps-fetch` on a 16000-byte file and a
  5000-byte `.part`: exit status 0 and a 21000-byte file that begins
  with the old 5000 bytes.
- slxbps: starts the file again from the answer it got.

Likewise, a `206` whose `Content-Range` does not start where the request
did, or does not give the total size, is an error here rather than
something to write to disk.

Reason: a download that reports success must be the remote file. When a
package is installed its hash and signature catch this; a file fetched
by `xbps-fetch` for a build has no such net.

There is no `! ` case for it: the container has no server that
misbehaves on demand. `TestFetchServerIgnoresRange` in `pkg/xbps` holds
it.

## No connection trace from `xbps-fetch -v` and `xbps-uhelper fetch`

- C xbps 0.60.7: `xbps-fetch -v`, and `xbps-uhelper fetch` always, make
  libfetch trace the connection on stderr (name lookup, addresses
  tried, TLS version and cipher, certificate subject and issuer).
- slxbps: no trace. `-v` is accepted and changes nothing. Errors,
  stdout and the exit status are upstream's.

Reason: the trace is libfetch's and OpenSSL's own wording about their
own steps; slxbps uses neither, and a look-alike would report things
that did not happen. The `! ` case is a failing `xbps-uhelper fetch`,
whose stderr has the trace before the error.

## What a killed tool was writing is removed

Both write the package database and the files list of a package into a
temporary file in `/var/db/xbps`, `.plistXXXXXX` in C and `.plist.NUMBER`
here, and rename it. A tool killed in between leaves that file.

- C xbps 0.60.7: it stays for ever, and each such kill adds one.
- slxbps: the next tool that takes the lock of the package database
  removes those of both. Whoever writes there holds the lock, so none is
  in use.

A file is known by its name alone: one that a user put into
`/var/db/xbps` is removed too when it is called `.plist` with exactly six
letters or digits behind it (`.plistbackup` is one), or `.plist.` and a
number. A directory or a link of such a name stays.

One case in `install.cases`.

## `xbps-pkgdb -a` reports in the database's order

The C tool checks all packages on several threads and prints from each
of them. Which package's messages come first changes from run to run,
and two messages can land inside one another (`ERROR: ERROR: lua54:
...` with the rest of the first on a later line).

slxbps reads and hashes the files on all processors, then checks the
packages one after another in the order of the package database. The
messages are the same; each is whole, and their order is the same on
every run. The exit status and what is written to the database do not
differ. The container cases for `-a` compare the set of messages, not
their order.

## `xbps-remove -O` takes the cache's files one by one

The C tool hands the files of the cache directory to several threads,
and the "Removed ... from cachedir (obsolete)" lines come in an order
that changes from run to run. slxbps takes the files one after another,
in the order the directory lists them. The lines and what is removed
are the same. The container cases for `-O` sort the output.

## `xbps-remove -O` needs to know what every repository has

A cached package goes when no repository has it. The C library drops a
repository whose index it cannot open from its list, and all that this
repository has is then of none. With a remote repository that was never
synced, or an index that is damaged or may not be read, `xbps-remove -O`
removes from the cache what that repository has, and exits 0; or two of
its threads drop the repository at once, which takes another one off the
list as well or fails an assertion (`prop_array_remove`).

slxbps opens every index first. When it does not know what one of these
has, it says `ERROR: URL: the index of this repository is missing or
cannot be read, not cleaning the cache`, removes nothing and exits 1,
with `-n` and with `-Oo` too.

A local repository whose directory or index does not exist is an empty
one, as in C when the threads do not meet: xbps-src configures
directories that are made with the first package built into them. `-OO`
asks the package database and no repository, and a cache without packages
needs no index. The cases are at the end of `remove.cases`.

## Conflicts are reported in the database's order

The C library looks for conflicts between the transaction and the
installed packages on several threads, each adding to the list that
`xbps-install` prints. slxbps goes through the package database in
order, so that the same conflicts are printed in the same order on
every run. With one conflict, which is what the container cases have,
there is nothing to tell apart.

## `xbps-create --alternatives` with a malformed entry is an error

An entry without a group name or without a colon (`--alternatives foo`,
`--alternatives ":"`) makes xbps-create 0.60.7 crash: a segmentation
fault, or a failed assertion with a later entry. slxbps prints
`xbps-create: ERROR: invalid alternative` and exits 1, which is what
upstream does since commit 7277357c. Three cases in `create.cases`.

## `xbps-create` with a hard link whose path is long

xbps 0.60.7 keeps the files of a package in a dictionary by their path,
whose keys have a limited length, and ignores that a path of more than
about 128 characters did not get in. When a file of such a path has a hard
link in the package it ends with "Inconsistent results from
xbps_dictionary_t and linked list!" and makes no package. slxbps
makes it. One case in `create.cases`.

## Removing a package whose alternative is malformed

A package can carry an alternative that is not `link:target`
(`xbps-create --alternatives "group:nocolon"` writes one), and it can
come to provide its group: installed into a group that had a provider,
which is then removed. Removing that package makes xbps-remove 0.60.7
end with a segmentation fault where it looks for the colon, before
anything is written: the package cannot be removed. Upstream after
0.60.7 (commits 5f654692, 31ee668c) fails an assertion there instead.
slxbps has no link to remove for such an entry, removes those of the
other entries and removes the package. One case in `remove.cases`.

## `xbps-remove` as another user: why a file cannot be removed

Before it removes a package, a user who is not root is told of every
file that belongs to somebody else: "cannot remove `FILE': REASON".
xbps 0.60.7 takes the reason from `errno`, which no call has set when
the file is there and only its owner is wrong: for the first such file
it is whatever an earlier, unrelated call left ("File exists" in the
reference container), for the others "Operation not permitted". Were
that leftover ENOENT, the first file would not be reported at all.
slxbps says "Operation not permitted" for each, as upstream does since
commit dff0e9a0. The package stays and the exit status is 1 in both.

There is no `! ` case for it: what is left in `errno` depends on what
ran before. The same command gave "File exists" from the C tool when
run alone in the reference container and "Operation not permitted" in
the middle of the suite. A case in `remove.cases` compares the output
without the line of the first file.

## `xbps-rindex -c` and `-r` report in the index's order

Upstream checks packages on one thread per processor and the messages
come as the threads finish. slxbps takes the index in order. The cases
sort the output.

## `xbps-rindex` does not undo what another one did meanwhile

Who has the lock of a repository removes the lock file when it is done.
Upstream takes the lock of a file that is no longer there, while the
next `xbps-rindex` makes and locks a new one: two write one index, and
the packages the first of them added are lost. slxbps looks, once it
has the lock, whether the file it locked is still the one in the
repository, and otherwise waits for the new one. Its own lock file is
the only one it removes.

`xbps-rindex -s` of xbps 0.60.7 writes the index it read before it had
the lock, and what was added while it waited, or while it asked for the
passphrase, is gone. slxbps reads the index again under the lock.

`xbps-rindex -r` of xbps 0.60.7 reads the index and then lists the
directory: a package that comes in between, to both, is taken for an
obsolete one and its file is removed. slxbps lists the directory first.

Three cases in `rindex.cases`.

## `xbps-checkvers`: the reason a `$(command)` failed

Upstream ends "Shell cmd failed: ... for template ..." with the text of
an errno left by an unrelated call: "Function not implemented" in a
Docker container, "No such file or directory" on a plain system.
slxbps always prints the second. One case in `checkvers.cases`.

Where upstream reads past the end of a string, for a directory name
longer than the version found, slxbps takes the missing part as empty.

## `xbps-fbulk` builds what became ready last

Upstream's final loop can end with packages left that had just become
ready, when the builds they waited for were collected by the
non-blocking wait: the C tool left one unbuilt in 6 of 40 runs of a
three-package tree with `-j3`, and exits 0. slxbps leaves the loop only
when nothing runs and nothing can be started. There is no case: the C
result changes from run to run.

Packages that need each other, or themselves, are not built by either
tool. When one of them also needs a package that fails, xbps 0.60.7 goes
around the loop until an assertion fails (`processCompletion: Assertion
`xitem->dcount > 0' failed`, status 134): the packages of the list that
were not built yet stay so, and builds that run lose their parent. slxbps
fails each package of the loop once and goes on with the others. One case
in `fbulk.cases`.

With `-s`, upstream collects the manually installed packages on several
threads and takes them as they come; slxbps takes them in the order of
the package database.

## Signals the tool was started with ignored, and SIGUSR1

A C program is killed by a signal it does not handle, unless it was
started with that signal ignored (`trap "" USR1` in a script). A Go
program finds the handlers of its runtime installed before `main()`, and
cannot learn what was there before; only SIGHUP and SIGINT that were
ignored stay so.

| Signal, and how the tool was started | C xbps 0.60.7 | slxbps |
|---|---|---|
| SIGUSR1, SIGUSR2, SIGALRM, SIGVTALRM, SIGXCPU, SIGPROF, SIGIO, SIGPWR | killed | goes on |
| SIGPIPE, SIGXFSZ | killed | goes on; the write fails, and the tool says so |
| these, ignored at the start | goes on | goes on |
| SIGQUIT, SIGTERM, SIGABRT, SIGILL, SIGTRAP, SIGSTKFLT, SIGSYS, SIGSEGV, SIGBUS, SIGFPE | killed | killed |
| these, ignored at the start | goes on | killed |

Nothing sends the first group to a tool by itself, except SIGXCPU at the
soft limit of `ulimit -t`; the hard limit kills both. To end on them
would end a tool that was told to ignore them, in the middle of a
transaction. This is about the `xbps-*` tools other than the two below.
Two cases in `install.cases`.

## `xbps-uchroot`, `xbps-uunshare`: signals that were ignored

A Go program keeps an inherited "ignored" only for SIGHUP and SIGINT:
the runtime installs its handlers for the others before `main()`. The
tools and the commands they run therefore do not inherit it for, say,
SIGQUIT, which `sh` ignores in background jobs; upstream's command
does. Three cases in `uchroot.pcases` and `uunshare.pcases`.

## `xbps-uchroot -O`: the temporary directory is held, not named

With `-O` the tool makes `<dir>.XXXXXXXXXX` beside the directory,
gives it to the caller, has `upperdir`, `workdir` and `masterdir` made
in it, and removes all of it when the command has ended. The directory
it is made in is usually the caller's, so the caller can rename what
is in it, and put something else under a name.

- C xbps 0.60.7: every step names the directory by its path again, as
  root. The removal walks `<dir>.XXXXXXXXXX` with `scandir()` and
  `lstat()`: with the name turned into a symbolic link while the
  command runs (`mv dir.XXXX elsewhere; ln -s /victim dir.XXXX`), the
  files and directories below `/victim` are removed, as root, and the
  directory that was made stays. A directory inside the tree that is
  replaced by a link between its `lstat()` and its `scandir()` is
  followed the same way. `chown()` of the temporary directory, and of
  the three in it after the temporary directory is already the
  caller's, follows a link too, and gives the caller the file it points
  to.
- slxbps: the directory is opened when it is made, without following a
  link, and must be the tool's own. What is removed at the end is what
  that descriptor holds, entry by entry from the descriptor of each
  directory, no link followed; a directory that became something else
  cannot be read and the tool ends with "Failed to remove directory
  tree" and status 1. The child opens the temporary directory the same
  way, checks that it is the one its parent holds, makes the three
  directories from there and changes their owner without following a
  link; the temporary directory becomes the caller's last, when
  nothing in it is root's to give away any more. Upstream gives it away
  first: when that `chown()` fails, upstream stops before anything is
  mounted and slxbps after.

Without interference the two do the same and leave the same behind.
Two cases in `uchroot.pcases`, one as root and one with the tool
set-uid and the link made by uid 99: the files of a directory of
root's are gone after the C tool and there after slxbps.

## `xbps-uunshare`: the command is a child of the tool

Upstream unshares its own process and executes the command in it. A Go
process has several threads and cannot unshare a user namespace, so
slxbps executes itself again in the new namespaces, and that process
becomes the command. The tool's own process stays and waits: it exits
with the command's status or dies by the signal that killed it, passes
on SIGTERM, SIGHUP, SIGUSR1, SIGUSR2 and SIGALRM, and not SIGINT and
SIGQUIT, which a terminal sends to the command as well. The command's
process id is not the tool's.

There is no `! ` case of its own: the cases of `uunshare.pcases` that
signal the tool end the same with both.

## Nothing outside the root is touched before a member is extracted

Before it extracts a member, the C library looks at what is in the
member's place, by the name the archive gives: it removes it if it is
of another type, and gives it the package's owner and mode if its
contents already match. libarchive's checks come after. A member named
`./../outside/victim`, or `./x/victim` after a symlink `./x` to a
directory elsewhere, makes xbps-install 0.60.7 delete or change the
file outside the root directory; the extraction then refuses the first
and replaces the symlink for the second.

slxbps does that looking only for a name the extraction accepts and
that reaches its place through no symlink out of the root directory.
Such a member goes to the extraction alone, which ends as upstream's
does; the file outside stays. A directory of the root that is a
symlink to another directory of the root is followed, as upstream
follows any: a file below it that already has the package's contents
is not extracted again, and the symlink stays. Through such a link
a member reaches whatever is at that place in the root, a file of
another package included, and what is there is removed when it is of
another type, or given the member's owner and mode when its contents
match: that is what upstream does through any link, kept here for the
ones that stay inside. Under the root directory `/` nothing is
outside. Two cases in `install.cases`.

## Nothing outside the root directory is removed with a package

The files a package removes, when it goes and when another version
replaces it, are the paths of its files list in the package database
of the root directory, taken from the root directory as the kernel
follows them. Under `-r DIR` such a path can lead out of `DIR`: with
`..` in it (`/../outside/victim`, which no xbps-create writes but a
files list of a root that somebody else prepared can hold), or through
a directory of the root that is now a symlink to a place outside it
(`DIR/usr/share/t` to `/srv/t`, or to `../../../srv/t`). xbps 0.60.7
removes the file it finds there when its hash is the recorded one, and
a symlink or an empty directory whatever it is: `xbps-remove -r DIR`
as root deletes files of the system it runs on. slxbps removes no such
path, and says so with `-d` only; the rest of the package is removed
and the package leaves the database, as before. The path is asked
again at the moment it is removed: a package unpacked earlier in the
same transaction may have brought the symlink that leads out. A
symlink that stays inside the root directory is followed as before,
and under the root directory `/` nothing is outside. Two cases in `remove.cases`, two in
`install.cases` for an update.

## A package whose name has a slash in it is not unpacked

The files list of an installed package is kept in the metadata
directory as `.NAME-files.plist`. The name is the part of `pkgver`
before the version, and nothing in xbps 0.60.7 says what it may hold:
xbps-create makes `x/../../../../../outside/y-1.0_1` when the
directories on the way are there, xbps-rindex indexes it, and
xbps-install unpacks it and then writes
`DIR/var/db/xbps/.x/../../../../../outside/y-files.plist`, through the
directory `var/db/xbps/.x` that the package itself brought: a file
outside the root directory `DIR`. slxbps refuses to unpack a package
whose name has a slash, with `EINVAL` ("[unpack] failed to unpack
files from archive: Invalid argument", the transaction fails), and
when a package database has an entry of such a name, removes the
package without removing a files list, and reads none for it:
`xbps-query -f` lists nothing and `xbps-pkgdb -a` says that the list
cannot be read, where the C tools read the file the name leads to. No package of Void's index
(14850 entries, 2026-12-27) or of Sunlight's (14939, 2026-12-26) has a
slash in its name. Two cases in `install.cases`.

## The scripts of a package are those inside it

The repository index is not signed; packages are. The C library takes
INSTALL and REMOVE from the verified package into the dictionary the
index gave for it, and leaves what the index already put under
`install-script` or `remove-script` when the package has no such
script: whoever serves the index can have a script run as root with a
package that is validly signed. slxbps drops those two keys before it
reads the package. One case in `install.cases`.

## The alternatives of a package are those inside it

The same holds for `alternatives`. The C library registers the groups
the index gave for the package, makes their symlinks as root and
stores them in the package database, from where they are read again
when the package is removed, updated or chosen with
`xbps-alternatives -s`; the `props.plist` of the verified package is
not asked. Whoever serves the index can have any path replaced by a
symlink (`/etc/shadow:x` under the root directory `/`) with a package
that is validly signed. slxbps takes `alternatives` from the package
once it is verified, and drops the key when the package has none. An
index made by xbps-rindex says what the package says, so nothing
changes for it. This does not make the index harmless: `replaces`,
`reverts`, `run_depends`, `preserve` and the other keys of an entry
are still the index's, in slxbps as in xbps. Two cases in
`install.cases`, an installation and an update.

## The name and the origin of a package are not the index's to give

A package found in a repository gets two properties the index does
not have: `pkgname`, the name of its `pkgver`, and `repository`, the
repository it was found in. The C library sets them unless the entry
has both already, which it takes to mean that it set them before; an
index, which is not signed, can carry both. The transaction then
acts on that name and that origin. With `pkgname` of another package
(entry `T-1.0_1`, `pkgname` `V`), `xbps-install T` of xbps 0.60.7
takes T for an update of the installed V: V's files are removed, V's
entry in the package database is replaced, T is unpacked, and the
transaction ends with status 2. With
`repository` of a local repository that is configured before the
remote one, the binary
package is looked for in that directory and verified against the
SHA-256 the same entry gives, not against the signature of the remote
repository the index came from. slxbps sets both from the `pkgver`
and from the repository that has the entry, whatever the entry says.
The index is a dictionary of entries by package name, and the name is
asked of it the same way. An entry kept under another name than the
one of its `pkgver` (`V-4.0_1` under `T`) is what xbps 0.60.7 finds
for T: it compares the version with the installed T, reads the hold
and the repository lock of T, and then updates V. With T-1.0_1 and
V-5.0_1 installed and V on hold, `xbps-install -u` puts V back to
4.0_1 and V is no longer on hold. slxbps does not find such an entry,
under either name; the other repositories are asked as for a package
that is not there.
No entry of Void's index (14815 packages and 55 staged, 2026-12-07)
or of Sunlight's (14939, 2026-12-26) has either key, or is under
another name than its own. Three cases in `install.cases`.

Four more properties are not the index's to give: `hold`, `repolock`
and `automatic-install`, which are the user's marks on an installed
package and are kept in the package database, and
`alternatives-update`, which the library puts on an installed package
while it is updated. The C library copies those of the installed
package into the entry it found, leaves there what the index put, and
stores the entry in the package database. With `hold` in an entry,
`xbps-install A` of xbps 0.60.7 installs nothing, says nothing and
ends with status 0; an installed A is not updated by `xbps-install -u`
for as long as the index says so, and is not shown as held; as a
dependency A is installed, and on hold from then on. With `repolock`
and `automatic-install` the package asked for by name is registered as
locked to that repository and as installed automatically, and
`xbps-remove -o` removes it. With `alternatives-update` the package
stays in its alternatives groups when it is removed, as the current
provider: `xbps-alternatives -l` of xbps 0.60.7 then fails an
assertion, and the next package of the group gets no links. slxbps
removes the four from an entry it finds in an index; the marks of the
installed package are copied in as before. No entry of Void's index
(14850, 2026-12-27) or of Sunlight's (14939) has any of them. Two
cases in `install.cases`.

Nor are three records that the library keeps of an installed package:
`replaced`, put on a package while another takes its place,
`install-date` and `metafile-sha256`, the hash of its files list. The
C library stores what the index says of them where it does not set
them itself. With `replaced` in the entry of A, the A that xbps
0.60.7 installs can be removed from under a package that depends on
it: `xbps-remove A` does not say "A-1.0_1 in transaction breaks
installed pkg `B-1.0_1'", and removes it. With `metafile-sha256` in
the entry of a package without files, `xbps-pkgdb -a` reports an
error for it; with `--reproducible`, the `install-date` of the index
is kept. slxbps removes the three from an entry too. No entry of
either index has one. One case in `install.cases`.

The binary package of an entry is the file
`<pkgver>.<architecture>.xbps`, in the repository when that is a
directory and in the cache directory otherwise. The C library puts
the name together from what the index says, so that an entry with the
`pkgver` `../x/E-1.0_1` has it look in the directory `x` beside the
cache directory: the file of that name there is the one whose
signature is checked, and when the signature is not the
repository's, xbps 0.60.7 removes that file and the `.sig2` beside it
("removed pkg archive and its signature"). slxbps does not
find an entry whose `pkgver` or `architecture` has a slash, as it does
not find one under another name; the other repositories are still
asked. No entry of Void's index or of Sunlight's has one. One case in
`install.cases`.

## What the index says of a package must be what the package says

A transaction is put together before any binary package is there,
from the repository index: what each package depends on
(`run_depends`, `shlib-requires`), what it provides (`provides`,
`shlib-provides`), what it conflicts with, which installed packages
it replaces, which versions it reverts, and whether the files of its
old version stay (`preserve`). xbps-rindex copies all of that from the
`props.plist` of the package. The index is not signed, the package
is, and the C library never compares the two: it acts on the index
and then stores the entry of the index in the package database. With
`replaces` of A in the entry of E, `xbps-install E` of xbps 0.60.7
removes A and its files; with `reverts` of the installed version, an
older signed version is put back by `xbps-install -u`; with
`run_depends`, other packages come with it, or the ones it needs do
not; with `provides`, the package stands for another and is removed
in its place later; with `conflicts` taken out, two packages that
exclude each other are installed; with `preserve` taken out, the files
of the old version of a package that keeps them, as a kernel does,
are removed.
The name of the file is made of the `architecture` of the entry too,
and the signature is of what the file holds, not of its name: a
package built for aarch64, under the name `Q-1.0_1.x86_64.xbps` and
with `x86_64` in the index, is installed on x86_64.

slxbps reads the `props.plist` of every package of the transaction
once all of them are downloaded and verified, and before anything is
removed, unpacked or run: the properties above must be the same
there as in the entry the transaction used, or the transaction ends
with "FILE: [files] KEY mismatch between repodata and binpkg." and
status 234, as it does for a `pkgver` that differs, and nothing was
changed. What the library itself changed in the entry is not counted:
the package replaces itself, and a dependency of a package on itself
is taken out of the index's array, which ends the walk of that
package's dependencies. For such a package the array as the index had
it is the one compared, so that an index cannot put a dependency of G
on G before the others and have G installed without them, as xbps
0.60.7 does.

A repository may build a package again under the same `pkgver`, with
other dependencies. The file of the older build that is still in the
cache directory, with its valid signature, is what xbps 0.60.7
installs then, with the dependencies of the new index, and it stays
installed until the version changes. slxbps finds that such a file is
not the one the index describes, says "FILE: the cached package is not
the one the repository has now (KEY), fetching it again...", removes
it and its signature, as it does a file whose signature is not valid,
and downloads, verifies and reads what the repository has now, once,
before anything of the transaction is done. A package that was just
downloaded and differs is refused; nothing of a local repository is
removed or fetched. `xbps-install -D`, which only downloads, replaces
such a cached file too, so that the package it leaves for a later
installation is the one that will be asked for; it refuses nothing.
In two samples each of
Void's repository (450 and 700 packages) and of Sunlight's (600 and
1000), read on 2026-12-27, with every package that has `preserve` and
over a hundred in all for each of `reverts`, `replaces`, `conflicts`
and alternatives among them, these properties, and every other
one the index and the package both have, were the same. The other
properties of an entry (`short_desc`, `homepage`, `license`,
`installed_size`, `install-msg` and the rest) are not compared, and
are still stored in the package database as the index has them: 768
entries of Void's index have a `build-date` that their packages have
not. Nine cases in `install.cases`, and one that an honest index is
used as before.

## A key of less than 1024 bits verifies nothing

A remote repository is signed with an RSA key of 512 bits; the user
accepted the key.

- C xbps 0.60.7: OpenSSL's `RSA_verify()` takes a key of any size. The
  packages verify and are installed.
- slxbps: "the RSA signature is not valid!", the downloaded package and
  its signature are removed and the transaction fails with EPERM, as
  for any signature that does not verify. The question about the key is
  still asked, and the key stored, as upstream does.

Reason: a modulus of 512 bits was first factored in 1999 and one of
768 bits in 2009; a signature made with such a key does not say who
made it. The Go library refuses them
by default too, but lets `GODEBUG=rsa1024min=0` in the environment
take the limit away; here the limit is the tool's own. `xbps-rindex`
still signs with any key, as upstream does: what a signature is worth
is decided where it is checked. One case in `install.cases`.

## A signer's name with control characters is not asked about

The index of a remote repository names a key and who signed
(`signature-by`), and the name has an escape sequence, a newline, a
carriage return or another control character in it.

- C xbps 0.60.7: prints the name as it is in the question about the
  key, above the fingerprint. A name that ends in

  ```
  "
  Fingerprint: 00:11:...
  Do you want to import this public key? [Y/n] <ESC>[8m
  ```

  shows the user a fingerprint of the index's choosing and the
  question, and hides the true fingerprint and the true question that
  follow it; `y` imports the key.
- slxbps: the repository is treated as one with incomplete signing
  data. `xbps-install -S` prints "Failed to import pubkey from ...:
  Invalid argument" and fails; nothing is asked or stored, and no
  package of that repository verifies. A key that was accepted before
  is not asked about and stays accepted, whatever the index calls its
  signer now.

Reason: the index is not signed, and the fingerprint shown at this
question is the only thing that ties a key to what the user knows.
Text in UTF-8, and the letters of ISO 8859, are kept: only the control
characters of ASCII and the C1 set are refused. A byte 0x80-0x9F that is
not part of a UTF-8 character counts as a C1 control, so a name written
in Windows-1252 or Shift-JIS can be refused. One case in `install.cases`.

`xbps-rindex --sign --signedby NAME` writes any name into the index, as
upstream does: whoever signs decides nothing for whoever imports. `slxbps
index --signed-by` refuses such a name.

## The name of a signer is cut where it reads as a fingerprint

The name of who signed has one of these in it:

- the word "fingerprint", or "finger" and "print" with no letter or digit
  between them;
- "key id", "sha256", "sha1", "md5", "digest" or "hash", and after it a
  word of two hexadecimal digits, or of eight or more;
- four or more pairs of hexadecimal digits with no other letter or digit
  between them, whatever separates them (`00:11:22:33`, `00-11-22-33`,
  `00 11 22 33`);
- three blanks one after the other;
- a character that turns the direction of the text;
- 60 characters or more.

It is looked for in any case, without the characters that do not show and
the marks over and under letters, and with the wide forms and some letters
that look like those of ASCII (a dotless i, an accented one, a Cyrillic
one, `1`, `l` or `|` for an i) taken for what they look like.

- C xbps 0.60.7: prints it whole. The terminal breaks a long line, and
  where the text before the name fills whole lines, or blanks in the
  name fill the rest of one, a name of `Fingerprint: 00:11:...` shows a
  line like the true one, above it.
- slxbps: the question has the name up to there and `...`, and no more
  than 56 characters of one of 60 or more. The line with the fingerprint,
  the question, and what is stored when the answer is yes are upstream's.
  `slxbps list-keys` cuts the name too, but not with `--json`.

A time (`12:30:45`), a date (`2026-12-27 12:30`) and an IPv6 address in
groups of three or four digits are left as they are. A MAC address has six
pairs, and is cut; so are a version or an address of four two-digit parts
(`10.20.30.40`), and maybe a date written otherwise (`27.12.26 12:30`).

Reason: that of the entry before. This is a filter, not a guarantee. A name
can still say anything else, a sentence about a key among it, and there are
more letters that look like others, and more ways to write a digest (in
groups of four digits, say), than are known here. The fingerprint to
compare is the one of the last line before the question, which is of the
key itself. Two cases in `install.cases`.

## An alternative's link outside the root directory is refused

The path of a link is the root directory, the directory of the target
when the link is relative, and the link, put together as text. With
`..` in an entry (`../outside/victim:x`, `l:/../outside/dir/x`), or
through a directory that is a symlink out of the root directory,
xbps 0.60.7 removes what is at that path outside the root directory,
makes the symlink and the directories on the way to it there, and
removes a symlink there when the package goes. slxbps follows the path
the way the kernel will, before it makes anything for that entry: an
entry whose link, or whose target's directory, would be outside the
root directory is refused (the entries before it are linked by then)
with "ERROR: alternatives group 'g': symlink LINK -> TARGET
would be made outside the root directory" and `EPERM` (the transaction
fails as it does for an alternative that is not `link:target`;
`xbps-alternatives -s` says "failed to update alternatives group:
Operation not permitted"), and such a link is left alone on removal.
A relative link with a relative target is looked for, when the links
are removed, at a path that has no slash after the root directory
(`DIR/root` and `localtime:2/etc/x` give `DIR/root2/etc/localtime`):
xbps 0.60.7 removes a symlink it finds there, in the directory beside
the root directory; slxbps looks at no such path. Under `-r` neither
removes the link it made for such an entry.
Symlinks that stay inside (`/bin` to `usr/bin`) are followed as
before. Under `-r DIR` a symlink to an absolute path that is not
under `DIR` (`DIR/bin` to `/usr/bin`) leads out: the kernel would
make the link in the `/usr/bin` of the system the tool runs on, which
is what xbps 0.60.7 does; slxbps refuses the entry. Under the root
directory `/` nothing is outside, and nothing is refused. None of the 1496 alternatives of Void's index (2026-12-07,
223 packages) is refused. Four cases in `install.cases`.

## A member whose name does not start with `./` is refused

xbps-install 0.60.7 extracts it, finding the name for its checks after
the first dot wherever that is. slxbps prints "invalid archive entry"
and skips it, as upstream does after 0.60.7 (commit b8345365). One
case in `install.cases`.

## A member whose path is longer than a path can be is refused

libarchive extracts a member whose path is longer than `PATH_MAX`
(4096 bytes) by going into its directories one at a time, and so
xbps-install 0.60.7 installs a package with a file 25 directories of
200 characters down. slxbps gives the whole path to the system, which
answers `ENAMETOOLONG`: "[unpack] failed to extract file `...': File
name too long", and the transaction fails with status 36; the
members before it are extracted by then, as with any member that
fails. A file name of more than 255 bytes is refused by both. One
case in `install.cases`; `TestExtractOddMembers` holds the error.

## A package whose metadata cannot be read fails the transaction

Before it unpacks anything, the library reads `props.plist`,
`files.plist` and the scripts of every package of the transaction.
When one of the two property lists is missing or cannot be read,
xbps-install 0.60.7 prints why and then fails an assertion
(`prop_object_release: Assertion `obj' failed`, status 134, what it
had written to standard output lost): `internalize_binpkg()` releases
the dictionary it did not get. slxbps prints the same reason, then
"Transaction failed! see above for errors.", and exits with the
negative errno the function returns, as the C tool does for the
failures that leave it both dictionaries (a package of another version
than the index says). Nothing is unpacked in either. One case in
`install.cases`, a package that ends inside `files.plist`.

## A gzip member whose checksum is wrong is refused

libarchive does not look at the CRC and the length at the end of a gzip
stream, so that xbps 0.60.7 takes a package or a repository that was
damaged in a way that can still be decompressed. slxbps says
"failed to open archive: ... Invalid argument", as both do for the
other compressions. One case in `rindex.cases`.

That is what a small package gives, which is decompressed whole when it
is opened. A large one is opened and indexed by both, and slxbps finds
the wrong checksum when it reads the last block: `xbps-query --cat` of
a file that is not found before it ends with "Truncated input file" and
status 22, and `xbps-install` fails to unpack it. xbps 0.60.7 installs
it, with whatever the damaged data decompresses to. This is about a
package that was damaged before it was indexed or signed: with another
sha256 than the index has, or another signature, both refuse it before
they unpack it. One case in `install.cases`.

The same holds for the checksum that the header of a gzip member may
have, and a file name or comment of more than 511 bytes in a header is
refused as well. No package has either.

## How much of a damaged xz package is written

A package compressed with xz that has a wrong byte in it, and was indexed
like that, fails to unpack with both: the same messages, status 22, and
no package registered. The files unpacked before the damage stay, and the
one that has it is there with its size, owner, mode and times. How much
of its content is written, before the zeros that fill the size, may
differ by a block of 64 KiB.

- C xbps 0.60.7: liblzma gives what it decompressed before it found the
  error, which may complete a block that libarchive then hands over.
- slxbps: the xz library drops what it decompressed last before the
  error, and the block is not complete.

Reason: none but the library; the file is damaged in both cases, and
installing the package again replaces it. One case in `install.cases`.

## A small zstd frame that asks for a window over 128 MiB is refused

Both refuse a repository index or a package with such a window, "Invalid
argument": reading it could take that much memory.

- C xbps 0.60.7: libzstd does not look at the window when the frame says
  how large its content is, the frame is in the first piece that is read,
  and the content fits in the 128 KiB of the output. It is read.
- slxbps: the frame is refused by its header, whatever its size.

Reason: zstd does not write such a frame, as it makes the window no
larger than a content whose size it knows; and what is refused does not
depend on how the input came in pieces. One case in `query.cases`.

## An archive that ends inside a long pax attribute

When an archive ends inside an attribute of a pax header that has more
than 512 bytes, libarchive says "Truncated tar archive detected while
completing pax attribute" where slxbps says "... while reading pax
attribute name", as both do for a shorter one. The status is the same.
One case in `query.cases`.

## A package with an empty data in its metadata is not indexed

The C library writes a data of no bytes, such as `xbps-create` makes of
an empty `INSTALL.msg`, as `<data/>`, and fails to read a property list
with that in it. `xbps-rindex -a` of both leaves such a package out:
"failed to read props.plist metadata". Written as `<data></data>`,
which another program may do, the C tool reads it and writes `<data/>`
into the index, and no C xbps opens that repository again. slxbps
leaves the package out then too. One case in `rindex.cases`.

The other tools of slxbps read `<data/>`, in an index and in the
package database, as they always did. One case in `query.cases`.

## A property list of more than 1 GiB inside an archive is refused

`index.plist`, `index-meta.plist` and `stage.plist` of a repository,
`props.plist`, `files.plist` and the scripts of a package are read
into memory whole. xbps 0.60.7 allocates what the member's header says
its size is, whatever that is, and then reads; upstream after 0.60.7
(commit d5dafd96) refuses only a size that does not fit the type.
slxbps refuses a member whose header says more than 1 GiB before it
allocates anything, with EOVERFLOW: the largest real ones are tens of
megabytes. For a repository index the message is "failed to open
repository: URI: failed to read index: Value too large for defined
data type". One case in `install.cases`, an index whose header says
3 GB: the C tool allocates that and then finds the archive truncated.

## A package asked for that a dependency needs in a newer version

`xbps-install bb` takes `bb` from the first repository that has it,
`bb-1.0_1`. When a dependency of the transaction then needs `bb>=1.5_1`
and a later repository has `bb-3.0_1`, the library puts that one in the
transaction and takes `bb-1.0_1` out of it. `xbps_transaction_prepare()`
of xbps 0.60.7 does not expect that: it goes over the packages asked
for by their place in an array that has just lost one, and holds the
entry of the one it is at.

- The dependency is one of `bb` itself: the entry was released and is
  used. What follows depends on what the allocator does with it: most
  often `bb-3.0_1` is in the transaction twice, which `xbps-install -n`
  shows and `xbps-install -y` ends with "file ... already installed by
  package bb-3.0_1" (status 17); with other sets of packages the tool
  ends on a segmentation fault.
- It is one of a package asked for after `bb`: the package asked for
  next after that one is passed over. Its dependencies are not looked
  at, and it is installed without them.
- It is one of a package asked for before `bb`: every package gets its
  dependencies, and one entry more is taken for a package asked for and
  moved behind the packages that depend on it.

In all three the newer `bb` is an automatic installation, which
`xbps-remove -o` removes once nothing depends on it.

slxbps goes on with the packages that were asked for: one that was
superseded is not put back, the others get their dependencies, and the
newer `bb` is, like the one it replaces, a package the user asked for.
A package comes after the dependencies that were found for it, which
is not always after the version that is installed in the end: with
`ff` that needs `bb>=2`, `kk` that needs `bb>=4` and repositories that
have `bb-1.0_1`, `bb-3.0_1` and `bb-4.0_1` in that order, `bb-3.0_1`
comes for `ff` and `bb-4.0_1` takes its place for `kk`, so the order is
`ff`, `bb-4.0_1`, `kk`. xbps has the same order for `xbps-install ff
kk`; for `xbps-install bb ff kk` it passes over `kk` and installs it
with `bb-3.0_1`, which is not the `bb>=4` it needs (`xbps-pkgdb -a`
says so, status 1).

What is the same in both is that the result depends on the order of
the names. A package asked for has its own dependencies looked at when
its turn comes, in the version it then has: with `cc-1.0_1` that needs
a `nn>=3` no repository has, `bb` that needs `cc>=2` and `cc-2.0_1` in
a later repository, `xbps-install cc bb` ends with "MISSING: nn>=3"
(status 19) and `xbps-install bb cc` installs `cc-2.0_1` and `bb`. When
`cc-1.0_1` needs an `oo` that exists, `xbps-install cc bb` installs
`oo` too, which nothing installed depends on: an orphan from the
start. Eight cases in `install.cases`, two of them for what is the same.

## A dependency that an installed package no longer satisfies and another package provides

`dd-1.0_1` is installed, an update needs `dd>1.0_1`, and the
repositories have no newer `dd` but a `cc-2.0_1` that provides
`dd-9_1`. xbps 0.60.7 takes `cc-2.0_1` for the dependency and, because
a `dd` is installed, queues it as an update, with the installation
mode of `dd`. When `cc` is not installed there is nothing to update:
`xbps-install -n` lists "cc-2.0_1 update", and `xbps-install -y` fails
an assertion while it prints the summary (`show_package_list:
Assertion `ipkgd' failed`, status 134). slxbps 1.55.0 printed
"cc ( -> 2.0_1)" and failed the transaction before it unpacked
anything (status 2). Now `cc-2.0_1` is installed, as an automatic
installation, next to `dd-1.0_1`. With an older `cc` installed it is
an update in both.

The files of `cc` are not compared with those of the `dd` it stands in
for. When `cc` has a path that `dd` owns and does not replace `dd`, it
is installed over that file with status 0, and `xbps-pkgdb -a` then
says "dd: hash mismatch". A plain `xbps-install cc` does the same in
both tools; what is new is that an `xbps-install -u`, which stopped
before it changed anything, now gets there. One case in `deps.cases`,
and one for the update.

## A package installed with `--reproducible` and locked to its repository

`xbps-install --reproducible` records no `repository` for the package.
After `xbps-pkgdb -m repolock`, xbps 0.60.7 looks for a newer version
in the repository the package came from, through a pointer that
nothing set (`trans_find_pkg()`, and `assert(repoloc)` behind it). When
it happens to be null the assertion fails (status 134): `xbps-install
PKG-VERSION` in the container, `xbps-install -u` in some of the
generated sequences that found this. Otherwise what it points at is
taken for the name of a repository, none has that name, and the package
is "not found in repository pool" (status 2), or passed over by `-u`.
slxbps knows of no repository without a name: not found, every time.
One case in `install.cases`, and one for a form where the two agree.

## A virtual package that the configuration sets twice

Two `virtualpkg=` lines for the same virtual package, in one file of
`xbps.d` or in two (what a package ships in `/usr/share/xbps.d` and
what the administrator puts in `/etc/xbps.d` to choose another
provider), are in xbps 0.60.7 a memory error: `vpkg_map_add()` reads a
flag it did not set when the virtual package is already known, and
releases a dictionary that stays in use. With an installed package
that provides the virtual package, every tool then says "failed to set
dictionary entry" when it opens the package database, and a lookup of
the virtual package ends in an assertion (`vpkg_user_conf: Assertion
`iter' failed`, status 134) or reads what is no longer there ("WARNING:
invalid: ..."). slxbps keeps both lines; for the same name and version
the later line is the provider, as the dictionary the lines go to has
it. One case in `install.cases`.

## Metadata that makes the C tools fail an assertion

Some damage in what the tools read ends the C tools on `assert(3)`
("Assertion `...' failed", status 134), with whatever they had not
written yet lost:

- `xbps-pkgdb`: a hash in a package's file list that has not 64
  characters. slxbps says "hash mismatch" for the file, as for any
  other wrong hash, and goes on to the other checks.
- `xbps-reconfigure`: an `install-script` in the package database that
  is empty or no data. slxbps has nothing to run and configures the
  package.
- `xbps-rindex -a`: a package whose `props.plist` has no `pkgver` or no
  `architecture`. slxbps ignores it, as it does a package of another
  architecture, and adds the other packages of the command line.
- `xbps-create`: a symlink with `./` in its target that leads to an
  existing file outside the destination directory, whose path is
  shorter than that of the directory, or to that directory itself. xbps
  0.60.7 reads past the end of the path in the first case, and an
  assertion fails if there is nothing there. slxbps takes what is there
  as empty.

- `xbps-install`: a package that depends on another version of itself
  (`xx-1.0_1` needs `xx>=2`, which another repository has), after a
  dependency that has none of its own. `repo_deps()` takes a dependency
  of a package on itself out of the list of the package it looked at
  last, and that one has no list. slxbps ignores the dependency, as
  xbps does when there is a list, and installs the package.

One case in `pkgdb.cases`, two in `reconfigure.cases`, three in
`rindex.cases`, two in `create.cases`, one in
`install.cases`.

## `xbps-pkgdb` with a root directory given through a short symlink

To compare a relative symlink with the target recorded for it, upstream
cuts the path of its directory, which starts with the root directory as
it was given, by the length of the resolved root directory. When that
is longer (`-r r`, with `r` a symlink to `root`) and the symlink is
near the top, it reads past the end of the path and prints what is
there: "modified symlink /bin points to in/usr". slxbps has nothing
there. Both report a symlink nobody touched. One case in
`pkgdb.cases`.

## A directory of 512 characters or more is refused

The library has 512 bytes for each of its directories. What it joins or
puts in front of a relative one is checked ("No buffer space available",
status 1), in slxbps as in xbps. An absolute directory given with `-C`
or `-c` is not: xbps 0.60.7 cuts it to 511 characters and uses the
directory of that name, if there is one, for the configuration or the
cache. slxbps refuses it with the same error. That holds for `-r` too,
where the cut root directory passes in xbps only if it gets shorter when
it is cleaned (`/./././...`). One case in `uhelper.cases`, one in
`query.cases`.

## A configuration value that is too long stays an error

`architecture` of 64 characters or more, and `rootdir` or `cachedir` of
512 or more, end `xbps_init()` with "Cannot allocate memory". xbps 0.60.7
keeps that error in a variable that a later `virtualpkg=` or `include=`
line of the same file sets anew, and has stored the value cut: with such
a line behind it the tools run, with the cache or root directory, or the
architecture, of the shorter name. slxbps ends with the error whatever
follows. One case in `uhelper.cases`.

## A pattern with a bracket behind `*?`

glibc's fnmatch(3) with `FNM_PERIOD` says that `*?[.]` does not match
`a.`, though only a period at the start of the name is special; slxbps
says that it does, which is what POSIX has. 19 of 304 million random
pairs of a pattern and a name differ, all of this kind. One case in
`uhelper.cases`.

## Back-references in a regular expression

`xbps-query --regex -s '(s)\1'` finds a double "s" with xbps 0.60.7:
glibc has back-references in extended regular expressions, where POSIX
has none. slxbps says "failed to compile regexp: (s)\1: Back references
are not supported" and fails; with `-o` it fails without a message, as
for any pattern that is not valid. Without them a match takes a time
that grows with the text and not without a limit. One case in
`query.cases`.

Two more things of glibc's matcher are not followed. A `^` in the middle
of a pattern matches there after a newline that the part before it
matched, and a `$` before one, though a newline does not separate lines
for these tools; no case has that. And an anchor (`^`, `$`, `\<`, `\>`,
`\b`, `\'`) in a group that a bound repeats twice or more is tested by
glibc for one of the copies only: `(a$){2}` finds "aa", `(^a){2}` and
`(\<a){2}` find "aab", `((ab\b)){2}` finds "abab", and `a($|b){2}` finds
"abc". Written out, as `(a$)(a$)`, glibc finds nothing either, and slxbps
takes the bound for what it stands for. One case in `query.cases`.

## The size of a regular expression

A bound is written out when the expression is compiled, here as in glibc:
`(a{1000}){1100}` is 1.1 million times "a". slxbps compiles up to
1048576 (2^20) steps and says "failed to compile regexp: ...: Memory
exhausted" beyond, status 1. glibc has no such limit but the memory:
`xbps-query --regex -s 'xbps|(a{1000}){1100}'` takes 240 MB with xbps
0.60.7 and prints the packages, and `((a{1,100}){1,100}){1,100}` takes
1.2 GB. The other way around, slxbps answers where glibc does not:
`(){32767}` ends the C tool with a segmentation fault, and
`[a-z]{1,32767}Q` with "Memory exhausted" when it may not have more than
4 GB. One case in `query.cases`.

## `SSL_CRL_FILE`: which revocation lists are used

As with xbps 0.60.7, every certificate of the server's chain, the
authority's own too, has to have a list in force from its issuer that
does not name it. The lists are checked here and not by OpenSSL, and
these are the differences.

Refused by slxbps, accepted by xbps:

- a list in the file that has the name of an issuer of the chain and
  does not verify with its key, even when a newer good one is there.
  OpenSSL looks at the signature of the newest only. Two authorities of
  one name, as after a change of keys, cannot both have a list there;
- lists that are not in this file but in `SSL_CA_CERT_FILE` or, as
  `HASH.rN`, in a directory of `SSL_CA_CERT_PATH`;
- a list of an issuer whose name is not byte for byte the one in the
  certificate, or of an authority without `basicConstraints` (an old
  root of version 1);
- a list of an issuer of the chain with a critical extension, one of
  some certificates only or of the changes since another, even when a
  full one is there. OpenSSL knows some of these extensions. Only the
  full list of an authority can be in the file.

Accepted by slxbps, possibly refused by xbps: a server whose certificate
has several chains to an authority, when one of them passes.

Reason: Go's crypto/x509 has no check for revocation, and this one is
kept small. One case in `fetch.cases`, an old list signed by another key
beside a good one.

## A download with no name to write to

`xbps-fetch` and `xbps-uhelper fetch` take the name of the file from the
end of the URL, or from `-o` and `URL>NAME`. For a URL that ends in a
slash, for `-o ''` and for `URL>` there is none. xbps makes the
transfer all the same, into a file named `.part` in the current
directory, and fails with `(null)` when that is to get the empty name;
the file stays. slxbps asks nobody and writes nothing: "invalid
argument", with the same status 1.

What is wrong with the URL itself is said first by both, in the same
words: a scheme that is not known, a port that is no number, and a URL
with no host or with a host that cannot be a name (`http://`,
`http://:80/`, `http://a@b@c/`), which is "No address record". A host
that only a resolver can tell is not there (`http://./`) is "No address
record" with xbps, which asks, and "invalid argument" here.

Reason: a file nobody asked for, under a name that hides it, in
whatever directory the tool was started in. Two cases in `fetch.cases`.

## A URL without a host is not asked of a proxy

- C xbps 0.60.7: with `HTTP_PROXY` set, `xbps-fetch http:///x` (and
  `http://:80/x`, `http://@/x`, `http://`) sends the proxy
  `GET http:///x HTTP/1.1` with an empty `Host:`, and
  `xbps-fetch https://:8080/x` sends it `CONNECT :8080 HTTP/1.1`; what
  the proxy answers is what is reported, and a page it answers with is
  written to the file. Without a proxy the same URLs are "No address
  record".
- slxbps: "No address record" with a proxy too, status 1; the proxy is
  not asked and nothing is written. So it is when a server redirects to
  such a URL.

Reason: there is no host the proxy could ask, so nobody is meant by
the request, and RFC 9110 (4.2.1) forbids a sender to make an `http`
URL with an empty host. What comes back is the proxy's own page, or an
error of its, under the name that was to hold the file. One case in
`fetch.cases`.

## The name in the certificate of a server

Whether a certificate is the one of the host asked for is decided by
Go's crypto/x509 here and by fetch_ssl_verify_hname() of libfetch
there. The same certificates were given to both, for the same hosts,
and these are the differences.

Refused by slxbps ("SSL certificate subject doesn't match host NAME"),
accepted by xbps:

- a certificate without a `subjectAltName` that names the host, or its
  address, as the common name of its subject only. Certificates have
  not been issued like this for years; an old one of a private mirror
  may be;
- a name with letters next to its `*` (`a*.example.org`,
  `*a.example.org`);
- an address written in another way than the certificate has it
  (`https://127.1/` for a certificate of 127.0.0.1).

Accepted by slxbps, refused by xbps:

- a host with a `_` in the label a `*` stands for (`a_b.example.org`
  for `*.example.org`);
- the address `[::ffff:127.0.0.1]` for a certificate of 127.0.0.1;
- a host written with a dot at its end (`https://example.org./`);
- `*.org`, a `*` right under a top-level domain;
- a `*` for a label of the host that starts with `xn--`.

Reason: no code of slxbps's own decides whom a certificate stands for.
What crypto/x509 takes is what RFC 6125 and RFC 9525 say, and what
every other program written in Go takes. A host with a `*` in its own
name (`https://*.example.org/`), which a certificate with that very
name would stand for, is never asked for: see the hosts that are no
names, below. One case in `fetch.cases`, a
certificate with a common name only.

## The HTTP client is not libfetch

- `SSL_NO_VERIFY_PEER` and `SSL_NO_VERIFY_HOSTNAME` have no effect:
  certificates are always verified. A private authority goes in
  `SSL_CA_CERT_FILE`.
- `SSL_ALLOW_SSL3`, `SSL_NO_TLS1`, `SSL_NO_TLS1_1` and `SSL_NO_TLS1_2`
  have no effect: TLS 1.2 and 1.3 are used, whatever they say.
- A server has 30 seconds for the TLS handshake and 30 for the header of
  its answer; libfetch waits without a limit.
- The cipher suites offered are those of crypto/tls, fewer than OpenSSL
  offers: a server that has nothing but
  `ECDHE-RSA-AES128-SHA256`, AES in CBC mode with SHA-256, is talked
  to by xbps and not by slxbps ("SSL_connect returned 1"). Of eighteen
  servers with one protocol version or one kind of suite each, this
  was the one that differed; there is no case for it, the server of
  the container would have to offer that suite alone.
- `CONNECTION_TIMEOUT` is shared out between the addresses of a server;
  libfetch starts with one every 250 ms and gives the last all of it.
- `CONNECTION_TIMEOUT` is also the limit for what a SOCKS proxy says
  before the connection is made; libfetch waits without one.
- A SOCKS proxy may give its address as a name, and a user or password
  for it may have 128 to 255 bytes; libfetch fails with either.
- The user and the password of a URL (`http://user:password@host/`) go
  with a redirection that stays on that host, and not to another host
  the server redirects to; libfetch sends them to wherever it is
  redirected. Nor do they go with a redirection from `https://` to
  `http://`, on the same host either, where libfetch sends them in
  clear text.
- A host of a URL that can be no name and no address is not asked for:
  one with a second `@` in front of it (`http://a@b@c.test/`, whose
  host is `b@c.test` to libfetch), with a backslash, a blank, a `#`, a
  `*`, or a `%` that is not of the zone of an IPv6 address. The error
  is "No address record", which is what xbps says of them too when the
  resolver is asked; but there a proxy, or a SOCKS proxy, is given
  such a host as it stands, and the server gets it in `Host`.
- A host of numbers that is no address, such as `127.0.0.1.` with a
  period at its end, is "No address record" and the DNS is not asked.
  xbps asks it, and connects where a DNS server has an answer.
- The zone of an IPv6 address in a URL (`http://[fe80::1%eth0]/`) is
  for this machine, which connects by it, and is not sent on: a proxy
  is asked for the address without it, and so is the `Host` header
  written. libfetch sends the zone in both.
- A redirection to an `ftp://` URL is refused as an invalid scheme;
  libfetch goes on as an FTP client.
- Three things of a redirection are better than libfetch has them,
  which is the one that is wrong there. A `308` is followed; libfetch
  does not know it for a redirection and fails with "Permanent
  Redirect". A relative `Location` (`../pool/file`, `file?x`), which
  RFC 9110 allows and mirrors and CDNs send, is resolved against the
  URL that was asked and followed; libfetch reads an absolute path or
  a whole URL only and fails with "Invalid URL scheme"; and
  `//host/path` is the host of another URL, as RFC 3986 has it, which
  gets no password of this one when it is another host, where
  libfetch asks this host for that path. The host of a `Location`
  ends at the first `/` or `?`, as that of any reference does
  (`http://host?x@other/y` is `host`, asked for `/?x@other/y`), where
  libfetch reads on to an `@` and asks `other`, as it does for a URL
  that somebody wrote, and as slxbps does for those; a `Location`
  with a backslash in its host or its user, with no host (`///host/b`),
  or with a blank or a byte that is not ASCII in its user is refused. The
  scheme of a `Location` may be in capitals
  (`HTTP://host/x`), which libfetch refuses; what follows a `#` in it
  is left out, and a blank, a control character or a byte that is not
  ASCII (`/ü`) in what follows the host is sent as `%` and two digits,
  where libfetch puts all of these into the request as they came. And the
  `If-Modified-Since` of the first request goes with the one that
  follows, so a file that has not changed is not transferred; libfetch
  drops it and transfers the file again at every run.
- A user or a password with a byte over 127 (`http://caf%c3%a9:p@host/`,
  or in `HTTP_AUTH` and `HTTP_PROXY_AUTH`) is sent as it is, in
  base64. http_base64() of libfetch reads its bytes as signed numbers
  and sets bits of the byte before such a one, so the server gets
  another user.
- A value of `HTTP_USER_AGENT` or `HTTP_REFERER` with a control
  character other than a tab fails the transfer ("invalid header field
  value"); libfetch writes it into the request as it is, a newline and
  the header line it starts included. Blanks at either end of such a
  value are not sent; libfetch sends them.
- The `CONNECT` a proxy gets for an `https://` URL has a `Host` header
  with the same host and port as its first line; libfetch sends the
  line and, when there is one, `Proxy-Authorization`, and no `Host`,
  which HTTP/1.1 asks for.
- An answer that ends in the middle of a chunk, or after its status
  line, is an error. libfetch takes the first for the end of the file
  and the second for an empty file, and the tool reports success with
  what it has.
- An answer in chunks that also has a `Content-Length` is read to the
  end of its chunks; libfetch stops after that many bytes of them.
- An answer is refused when its header is not one: a line without a
  colon or with a control character, a `Content-Length` that is no
  number or two of them that differ, a status of other than three
  digits, a `Transfer-Encoding` other than `chunked`. libfetch reads
  past each of these and writes the file.
- A `Last-Modified` in one of the two old forms HTTP has for a date
  (`Tuesday, 14-Nov-23 22:13:20 GMT`, `Tue Nov 14 22:13:20 2023`) gives
  the file its time. libfetch reads the first form only: the file is
  of 1970 there, and since the next request asks with that time it is
  transferred again at every run, the index of a repository too.
- An answer `100`, `102` or `103` before the real one is passed over;
  libfetch fails on it.
- A server that closes the connection before its header, or in the
  middle of it, or that answers with something that is no HTTP, is
  reported with the text of the Go library (`Get "http://..": EOF`,
  `malformed HTTP response ".."`). libfetch has no error of its own
  for these: `xbps-fetch` prints `(null)` there, and `xbps-install`
  the text of whatever errno was left, "No such file or directory" or
  "Broken pipe" among them.
- For an answer that is no error and gives no file (204),
  `xbps-install` says "Success". The library of xbps has no text for
  it and prints that of errno, which nothing has set for it: "Success"
  on one machine, "No such file or directory" in the container of the
  tests, where an earlier call has left it. One case.
- A status line that says `HTTP/2.0 200` over a connection of
  HTTP/1.1 is taken; libfetch asks for `HTTP/1.` there.
- Over `https://` the request may go by HTTP/2, which libfetch does
  not speak. A URL with a `%` that no two digits follow, which is sent
  as it is, is then answered by the server's HTTP/2 with an error of
  the protocol and not with a status.
- An RSA key in a certificate has to have 2048 bits. OpenSSL counts
  the bits of security of a key, 112 for its level 2, which a key of
  1964 bits already has: xbps takes a certificate with a key of 2000
  or 2047 bits and slxbps does not. No authority issues such keys.
- An extended key usage of Server Gated Crypto alone (the object
  identifiers of Netscape and Microsoft) stands for a server to
  OpenSSL and not to crypto/x509.
- When the certificates a server sent and the trusted ones make more
  than one chain, crypto/x509 looks for one that is good and OpenSSL
  judges the first it builds: with a second root in
  `SSL_CA_CERT_FILE` that has expired, or has a key that is too small,
  and that an intermediate the server sent leads to, xbps refuses a
  server that slxbps takes by its other, good chain. The same holds
  for a certificate with the name of its issuer, an authority that
  got a new key under its old name or a server certificate named as
  its authority is: OpenSSL takes the wrong one of the two for the
  issuer and stops there, where crypto/x509 goes by the signatures.
- A root is a certificate that its own key has signed, which is
  verified unless the signature was made with MD5, which crypto/x509
  does not verify. OpenSSL tells a root by the names and the key
  identifiers alone: a certificate with the name of its issuer and no
  key identifier to tell them apart, trusted by itself in
  `SSL_CA_CERT_FILE`, is a root to xbps and none to slxbps, which
  refuses the server until the certificate that signed it is trusted
  too. The other way round for one case: an authority that another
  one of the same name has signed with MD5, which names its issuer by
  name and serial number and has no key identifier, trusted by
  itself, is a root to slxbps and none to xbps.
- The trusted certificates are also read from `SSL_CERT_FILE` and
  `SSL_CERT_DIR` when neither `SSL_CA_CERT_FILE` nor
  `SSL_CA_CERT_PATH` replaces those of the system: crypto/x509 goes
  by them, and libfetch, which gives OpenSSL its own two, does not. A
  block in `SSL_CA_CERT_FILE` that cannot be read, beside a good one,
  is passed over, where OpenSSL refuses the file; and a block `TRUSTED
  CERTIFICATE`, which OpenSSL reads, is not read.

Reason: the tools use Go's net/http and crypto/tls. The limits are there
so that a server that says nothing does not hold an update for ever. Two
cases in `fetch.cases`: `SSL_NO_VERIFY_PEER` with a certificate nobody
vouches for, and a SOCKS proxy that never answers. The password of one
host is not for another one to see, whatever the first one says: one
more case there, a redirection to the same server under another name,
and one with a redirection from https to http.
A mirror that answers with 308 or with a relative `Location` worked
with slxbps and has to go on working, and a repository index behind a
redirection is not to be fetched whole at every synchronisation: four
cases there, one for each and one for the password.
What net/http refuses in an answer it refuses for every program written
in Go, since a client and a proxy that read such a header differently
can be played against each other; and a file that stops in the middle
of a chunk is not the file. One case there with such answers, and one
with a user of the URL that is not ASCII and a `HTTP_USER_AGENT` of two
lines, and one with the headers of a `CONNECT`.

## A closed standard descriptor reads and writes as `/dev/null`

A tool started with standard input, output or error closed (`<&-`,
`>&-`, `2>&-`).

- C xbps 0.60.7: the descriptor stays closed, so a read or a write on it
  fails (`EBADF`): `xbps-digest <&-` exits 1, and `xbps-query
  --cat=FILE PKG >&-` exits 9. The next file the tool opens also gets
  that number: after `xbps-rindex -a ... <&- >&- 2>&-` the index it
  wrote cannot be read ("failed to open repodata: Invalid argument").
- slxbps: the Go runtime opens `/dev/null` on each of the three that is
  closed before any code of the tool runs. `xbps-digest <&-` prints the
  digest of nothing, `--cat` exits 0, and the index is a good one.

Reason: no file of the tool's own, a database or an index it writes
among them, can get one of the three numbers and receive its messages.
Nothing tells such a descriptor from a `/dev/null` the caller passed, so
the C error cannot be given without also giving it to them.

Two cases in `digest.cases`, one in `rindex.cases`, one in `query.cases`.

## The search for orphans ends on a damaged database

A package database with a `pkgver` that is none (`c-1_x`) cannot be
read, and both xbps 0.60.7 and slxbps say so at the first look only.
`xbps-remove -Oo` looks twice, with the cleaning of the cache first.
The search for orphans then finds no package by such a `pkgver`, and
xbps adds it again at every turn until the memory is gone. slxbps has
it once, fails with "Failed to queue package orphans: Invalid argument"
and leaves the database as it is. One case in `remove.cases`.

## Not implemented yet

Not divergences in behaviour, but the tool says so instead of doing the
work:

- `ftp://` URLs and repositories (refused as an invalid scheme)

## Blanks before a key and behind its value

In a line of the configuration such as `  repository=/repo  `, xbps
0.60.7 counts the blanks in front of the key as if they stood behind the
value, looks for blanks to take away that far behind the end, and leaves
those of the value: the repository is `/repo  `, which does not exist.
slxbps takes them away, as both do when the line starts with the key.
One case in `uhelper.cases`.

## `preserve=` of what is right under the root directory

With `/` as the root directory xbps 0.60.7 looks for `//etc/...` and cuts
one character off each path that glob(3) gives back. glob(3) gives back
one slash when the first directory is a pattern (`preserve=/et*/passwd`),
or when the file is in `/` itself: the list then has `etc/passwd`, which
is no path of a package, and the file is not preserved. slxbps has
`/etc/passwd` and preserves it. One case in `uhelper.cases`.

## The order of the files in a package

xbps-create 0.60.7 adds the files of a directory in the order of
`strcoll(3)`, the one of the user's locale: with `LC_ALL=en_US.UTF-8` a
directory with `a`, `B` and `_c` gives another package than with
`LC_ALL=C`. slxbps always takes the order of the bytes, which is what
both do in the locales C, POSIX and C.UTF-8. What is in the package is
the same; only its order, and so the checksum of the file, depends on
the locale. There is no case: the container has no other locale.
