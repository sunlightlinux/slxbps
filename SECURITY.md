# Security Policy

## Supported Versions

The latest release, 1.57.1 at present. Fixes go to `main` and into the
next release.

What a fix is allowed to change is a separate question, answered in
[STABILITY.md](STABILITY.md).

## Reporting a Vulnerability

If you discover a security vulnerability in slxbps, please report it responsibly.

**Do NOT open a public GitHub issue for security vulnerabilities.**

Instead, please send an email to: ionut_n2001@yahoo.com

Include:
- Description of the vulnerability
- Steps to reproduce
- Potential impact
- Suggested fix (if any)

You should receive a response within 48 hours. We will work with you to understand the issue and coordinate a fix before any public disclosure.

A problem that the C xbps has too belongs upstream as well
(https://github.com/void-linux/xbps); say so in the report and it will
be coordinated.

## Scope

A package manager runs as root and installs what it downloads.
Security-relevant areas:

- Parsing of data slxbps did not write: property lists (package
  database, repository index, package metadata), archives and their
  compression layers, `xbps.d` configuration. Repository data arrives
  over the network; none of it may crash or hang a tool, or make it
  read or write outside the directories it was pointed at.
- Paths taken from package metadata and archives (file lists, archive
  members, alternatives, `noextract`, `preserve`).
- Repository signatures and package hashes.

### How trust is decided

A repository's index is not signed; its packages are. The index names
the public key they are signed with, so anybody who can serve an index
can propose a key. What makes a key trusted is the user:

- `Repo.KeyImport` stores a key under `<metadir>/keys` only after the
  state callback has been shown its fingerprint and the signer's name
  and has answered yes. No callback, or any other answer, stores
  nothing. A stored key is never replaced. The signer's name is the
  index's to choose: one with control characters, which could draw
  another fingerprint on the terminal than the one asked about, is not
  shown and its key not offered
  ([doc/divergences.md](doc/divergences.md)).
- `Repo.VerifyFileSignature` checks a package against its `.sig2` with
  the stored key for the fingerprint the index declares, never with the
  key in the index. An unsigned repository, a key that was not
  imported, a missing or malformed key or signature all count as not
  verified. So does a key of less than 1024 bits, which OpenSSL and
  upstream verify with ([doc/divergences.md](doc/divergences.md)).
- A repository that starts serving another key gets a new question with
  the new fingerprint, and verifies nothing until it is answered.

`TestTrustChainOverHTTP` in `pkg/xbps` runs this end to end, including
the change of key.

### The slxbps command

`slxbps` installs and unpacks nothing itself: it runs the tools.
Five things are its own.

- **The history** (`<rootdir>/var/db/slxbps/history`) is written by
  root and trusted as the package database is. An entry is still
  validated when read, since what it says becomes arguments of
  `xbps-install` and `xbps-remove`: every package name must be the name
  of its version string, and names are passed after `--`.
- **The copy of the package database**
  (`<rootdir>/var/db/slxbps/pkgdb.plist`), which `rebuild-db` puts back,
  is written by root and trusted as the database is; whoever may not
  read the database may not read the copy. It is not written through a
  symbolic link that another user may have made.
- **Going back** installs old versions. From a repository that is the
  usual installation, with the usual verification. From the cache, a
  package is used only when its `.sig2` verifies with the stored key of
  a configured repository (`Repo.VerifyFileSignature`); it is then
  installed through a temporary local repository, made in a directory
  that only the user running it can write to. `--unverified` skips the check and says so in
  its name. Somebody who can write to the cache directory between the
  check and the installation is root already.
  When the installation and the removals cannot be ordered, or a
  version cannot be had, nothing is changed. A signal that asks slxbps
  to stop while a tool runs is the tool's first: slxbps passes it on and
  waits for it. After a tool that the signal ended no further one is
  started, but for one that puts marks back; an operation that changed
  packages is written down in the history, for which slxbps takes five
  seconds at most, the temporary repository is removed, and slxbps ends.
  An old version is an old version: going back can reinstall a package
  with a vulnerability that an update had fixed. Nothing warns of that.
- **Repository files**: a name becomes part of a file name and a URL a
  line of configuration. Names are letters, digits, `.`, `_`, `+`, `-`,
  starting with a letter or a digit; a URL is `http://`, `https://`, `ftp://`
  or an absolute path, without blanks or control characters, so it
  cannot carry a second configuration line. Files of
  `/usr/share/xbps.d` are never written, a file that exists is not
  replaced by a new repository, and a rewritten file keeps its mode,
  which may be what hides a password in a URL. The history, which
  everybody can read, has such a password replaced in the command
  lines it keeps.
- **Package files**: `slxbps install FILE.xbps` installs a file with
  no signature asked, exactly as XBPS installs from a local
  repository; whoever runs it vouches for the file. The package name,
  version and architecture are read from the properties inside the
  file and must be made of letters, digits and `. _ + -` before they
  become part of a file name or are printed. The file is then copied
  to `<rootdir>/var/db/slxbps/files`, the copy is checked to be that
  same package, and it is the copy that is installed: a file
  exchanged after it was looked at, by somebody who can write where
  it lies, is refused or is simply what gets checked. When the copy
  cannot be made nothing is installed. (A dry run and
  `--download-only` install nothing and read the file in place.)
  The copy stays only if it is what was installed: the package
  database must have that version with the hash of the copy, so a
  file of a version that was installed already, from elsewhere, is
  never kept under that version's name. It is as readable as the
  file was. A kept copy is trusted as the package database beside it
  is, and is what going back to that version installs, without a
  signature again, unless the cache has that version with a valid
  signature, which comes first.
  `slxbps repack` and `upgrade --repack` put package files there that
  slxbps made itself, from the files of an installed package: only
  when the list of files has the hash the package database recorded
  and every file has the hash that list gives, so that what is kept
  is what was installed and not what the system has become. They are
  written with mode 0600, since a package may hold files that not
  everybody may read. Paths of the list that are not clean absolute
  paths are refused, and each file is opened without following a
  link in its last component.

- **The download limit** (`--bandwidth-limit`): slxbps is then the
  SOCKS proxy of the tools it runs, on a TCP port of the loopback that
  every user of the machine can connect to. Nothing is passed on
  without a password that the tools get in `SOCKS_PROXY`, and with them
  the scripts of packages that they run; the guide says what another
  local user can still do
  ([doc/slxbps.md](doc/slxbps.md#a-limit-for-the-downloads)). The tools
  keep checking signatures and TLS themselves. The proxy is a process of
  its own (`slxbps-relay`), which gets the limit and the password over a
  socket pair, not as arguments, and of the environment only what says
  how to connect. It holds the port until the tool has ended, also when
  slxbps is killed: whoever took the port before that
  would be given the password, the names of the hosts, and what is sent
  without TLS, `HTTP_AUTH` included. Two things remain. After the command
  the port is anybody's, and a program that the script of a package left
  running still has `SOCKS_PROXY` in its environment and may talk to
  whoever has it: the tools hand their environment on to the scripts, and
  slxbps cannot change that from outside. And where that process cannot
  be started, is itself killed, or cannot be told when the tool ends
  (Linux before 5.3, or slxbps killed in the instant between the start
  of the tool and telling it of that), the port is free while a tool that
  outlived slxbps still runs.

### Scripts

`xbps-reconfigure` runs the INSTALL script of a package, with the
privileges of whoever runs the tool. The script is the one recorded in
the package database when the package was installed; the database is
the system's own state, writable by root only, and is trusted as such.
The script is written to a file created for this user alone
(`O_EXCL`, mode 0600, then 0750), run with umask 022, and removed. When
the root directory is not `/`, the tool runs as root and that root has
a `bin/sh`, the script runs chrooted into it; otherwise it runs where
the tool is, in the root directory, as the C tool does.

### Installing

`xbps-install` does, in this order, what the C tool does:

- Every package of the transaction is checked before the first one is
  unpacked. From a remote repository: downloaded with its `.sig2` and
  verified with the stored key, as above; a package already in the
  cache is verified again, and one that fails is deleted with its
  signature. From a local repository: its SHA-256 against the index.
  A failure ends the transaction with nothing unpacked.
- The package file must be the package the index promised: its
  `pkgver` is compared, so that a repository cannot serve an older,
  validly signed package under a newer name.
- Unpacking never writes, removes or changes anything outside the
  root directory. A member whose path has a `..` component or is
  absolute is refused; a symlink found on the way to a member, or in
  its place, is removed and replaced, never followed; a hard link's
  target goes through the same rules. What is in a member's place is
  not looked at through such a name, or through a symlink that leads
  out of the root directory, either, where the C library does
  ([doc/divergences.md](doc/divergences.md)). Set-uid and set-gid bits
  are given only when the file's owner was set to the one in the
  archive, or is that one anyway. `TestExtract*` in `pkg/xbps` and the "what is in the way"
  cases of `tests/container/cases/install.cases` hold this.
- INSTALL and REMOVE scripts run as described under Scripts, and are
  the ones inside the verified package: a script the unsigned index
  carries for a package is dropped, where the C library would run it.
- Which installed package a package of the transaction stands for,
  and which repository it comes from and so how it is verified, are
  decided from its `pkgver` and from the repository whose index has
  the entry: a `pkgname` or a `repository` that the index gives an
  entry is not used, where the C library uses them
  (`TestRepoGetPkgNameAndOriginAreNotTheIndexs`), and an entry the
  index has under another name than its own is not found
  (`TestRepoGetPkgEntryUnderAnotherName`): the hold, the repository
  lock and the version looked at are those of the package that is
  changed.
- Whether a package is on hold, locked to its repository or
  installed automatically is what the user said and the package
  database has: `hold`, `repolock`, `automatic-install` and
  `alternatives-update` in an entry of the index are dropped, where
  the C library acts on them and stores them, and so are `replaced`,
  `install-date` and `metafile-sha256`, which the library records
  itself (`TestRepoGetPkgMarksAreNotTheIndexs`).
- What a transaction is made of before the packages are read is
  what the packages say: `run_depends`, `provides`, `conflicts`,
  `replaces`, `reverts`, `preserve`, `shlib-provides`,
  `shlib-requires` and `architecture` of the index entry must be
  those of the `props.plist` of the verified package, or the
  transaction stops before anything is removed, unpacked or run,
  where the C library acts on the index alone
  (`TestInternalizeBinpkgIndexMustAgreeWithThePackage`). A package
  with a dependency on itself is compared with the entry as the index
  had it (`TestInternalizeBinpkgDependsOnItself`), and a file in the
  cache of a remote repository that differs is downloaded again
  once before it is refused (`TestInternalizeCachedFetchesAgain`). The other
  properties stored in the package database (description, homepage,
  license, sizes, messages) are still the index's.
- The alternatives registered, linked and stored in the package
  database are those of the verified package too, not the index's,
  which the C library takes
  (`TestInternalizeBinpkgTakesAlternativesOfThePackage`).
- A link of an alternatives group is made, and removed, inside the
  root directory only: an entry that leads out of it by `..` or
  through a symlink is refused, whether it comes from a package or
  from a package database written before
  (`TestAlternativesLinkOutsideRootRefused`). Under the root directory
  `/` there is no outside: what a package signed with an accepted key
  says its alternatives are is made, as its files are.
- A downloaded package is written under the cache directory by the
  last component of its name, whatever the index calls it, and an
  entry whose `pkgver` or `architecture` has a slash is not found: no
  file outside the repository or the cache directory is taken for a
  binary package, verified, unpacked or, when it does not verify,
  removed (`TestRepoGetPkgEntryThatNamesAPath`).

The files lists of installed packages, under the metadata directory,
say what removing or updating a package deletes. They are the system's
own state, writable by root only, and are trusted as such, as by the C
tools, for what is inside the root directory. A path of such a list
that leads out of the root directory given with `-r`, by `..` or
through a directory that has become a symlink to a place outside it,
is not removed, where the C library removes what it finds there
(`TestObsoletesStayInTheRoot`, [doc/divergences.md](doc/divergences.md)).

A local repository (a directory) is trusted as the file system is:
whoever can write the directory can write its index and so the hashes.

### Building and signing

`xbps-rindex` reads the private key given with `--privkey` (by default
`~/.ssh/id_rsa`) and takes its passphrase from `XBPS_PASSPHRASE` or,
without it, from the terminal with echo off. Neither the key, the
passphrase nor anything parsed from the key file is printed or logged:
every failure is the one message "failed to read the RSA privkey".
Signatures are RSASSA-PKCS1-v1_5 over SHA-256, as upstream. Keys of any
size are accepted for signing, as OpenSSL accepts them; the tools that
install verify nothing with a key of less than 1024 bits. Repository data is written to a temporary file (mode
0600) beside the target, set to 0664 and renamed over it, under an
exclusive lock that the C `xbps-rindex` honours too. `xbps-create`
archives symbolic links as links and does not follow them.

The keys under `tests/container/fixtures/keys` are test keys made for
the suite, with the passphrase written next to them. They sign nothing
else.

### The setuid tool

`xbps-uchroot` is meant to run setuid root, as upstream's (the
package sets the mode; `make install` does not). It makes the
mounts as root in namespaces of its own and gives up root (group, then
user, with the `NOROOT` securebit locked) before it runs the command.

Upstream forks; slxbps has to execute itself again to get a child in
the new namespaces, and that child must know it is the child. It is
told by an environment variable and a socket, both of which a caller
could also supply. So the child believes them only if the kernel
agrees: the socket was made by a process with the tool's effective
uid, and the process is PID 1 of its PID namespace, or the socket's
maker is its parent and new namespaces are refused here anyway, which
is when upstream too runs without them. A caller who supplies the
variable and a socket from a parent of root's gets the tool, not its
child; `uchroot.pcases` has that case, and it fails without the last
check.

With `-O` the tool makes a temporary directory beside the one it was
given, in a place that is usually the caller's, and removes it as root
at the end. It holds that directory open from the moment it is made
and never follows a link to it or in it: what the name has become
since is not emptied and not given to the caller, where upstream
removes the files of whatever directory the name points to
([doc/divergences.md](doc/divergences.md),
`TestCleanupOverlayfsNotThroughALink`). The process that makes the
mounts acts only on a complete message from the tool that started it.

What is upstream's and is kept: whoever may run the tool chooses the
directory, the bind mounts and where in the namespace they go, and the
command runs with `no_new_privs` clear, so a set-uid program in the
chroot runs as root without capabilities, which owns root's files in
everything that was bound read-write. Group `xbuilder` is to be given
as root would be. Where new namespaces are refused and mounting is
not, the mounts are made in the caller's namespace and stay, as
upstream's are.

The command gets the caller's environment without the variables glibc
removes from a set-uid program (`LD_PRELOAD`, `LD_LIBRARY_PATH`,
`GLIBC_TUNABLES`, `TMPDIR`, ...: its `UNSECURE_ENVVARS`), as under
upstream, where the dynamic loader has removed them before `main()`.
The Go runtime reads `GODEBUG`, `GOGC`, `GOMEMLIMIT` and `GOMAXPROCS`
from the caller's environment in a set-uid program too; it forces
`GOTRACEBACK=none` for the process, and the tool gives the command
back the caller's value.

`xbps-uunshare` has no privileges to protect: it works with what an
unprivileged user namespace gives.

### What has not been done

`xbps-install` and `xbps-remove` are compared with the C tools on
made-up packages and with upstream's 295 shell tests, in containers.
`xbps-create` packs the files of 135 real packages into the bytes the
C tool writes and `xbps-rindex` indexes them the same (`tests/real`),
but no repository that anybody installs from has been built or signed
with them, and `xbps-uchroot` has run setuid only in containers: in
the cases, and under `xbps-src`, which built 18 packages through it.
In a container they have installed 135 packages from Void's
repository, signatures verified, into a root that is then the same,
file for file, as the one the C tools make (`tests/real`), updated a
Void system of 2024 to the same state as the C tools, and built
packages under `xbps-src` that are the ones the C tools build.
Outside containers they are the package manager of two machines of the
project: a test VM (slxbps installed over xbps on 2026-12-10; the VM was
set up anew on 2026-12-27, with 1.55.0) and a laptop with 2291 packages
(1.56.0 there on 2026-12-28). They
have not yet installed a system that boots, and have not been reviewed
by anybody outside the project. Release 1.57.1 does not say otherwise:
use them on a root directory given with `-r`.
