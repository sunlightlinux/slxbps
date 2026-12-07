# Security Policy

## Supported Versions

slxbps has no release yet. Until the first one, fixes go to `main`.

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
- Paths taken from package metadata (file lists, alternatives,
  `noextract`, `preserve`) once the write side exists.
- Repository signatures and package hashes.

### How trust is decided

A repository's index is not signed; its packages are. The index names
the public key they are signed with, so anybody who can serve an index
can propose a key. What makes a key trusted is the user:

- `Repo.KeyImport` stores a key under `<metadir>/keys` only after the
  state callback has been shown its fingerprint and the signer's name
  and has answered yes. No callback, or any other answer, stores
  nothing. A stored key is never replaced.
- `Repo.VerifyFileSignature` checks a package against its `.sig2` with
  the stored key for the fingerprint the index declares, never with the
  key in the index. An unsigned repository, a key that was not
  imported, a missing or malformed key or signature all count as not
  verified.
- A repository that starts serving another key gets a new question with
  the new fingerprint, and verifies nothing until it is answered.

`TestTrustChainOverHTTP` in `pkg/xbps` runs this end to end, including
the change of key.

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

### Known gap

**No tool calls this yet.** The tools ported so far install nothing:
`xbps-query` says what a repository index contains without checking who
signed it, and `xbps-fetch` is a downloader that trusts TLS and prints a
SHA-256 for the caller to compare, as the C one. Nothing that installs
from a repository will be released without going through the checks
above.
