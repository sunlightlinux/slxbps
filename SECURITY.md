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

### Known gap

**Signatures are verified by the library, and no tool uses it yet.**
`pkg/xbps` checks a package against its `.sig2` with the key the user
imported for the repository (`Repo.VerifyFileSignature`), and fails
closed: an unsigned repository, a key that was never imported, a
missing or malformed key or signature all count as not verified. The
tools ported so far install nothing: `xbps-query` says what a repository
index contains without checking who signed it, and `xbps-fetch` is a
downloader that trusts TLS and prints a SHA-256 for the caller to
compare, as the C one. Nothing that installs from a repository
will be released without going through this check.
