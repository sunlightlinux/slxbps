# Divergences from the C xbps

slxbps aims to be indistinguishable from the C implementation: same
output, same diagnostics, same exit status. This file lists every place
where it knowingly is not. Each entry has a case in `tests/container`
marked with a leading `! `, so the suite fails if the divergence
disappears as well as if a new one appears.

## A corrupt package database is an error

`pkgdb-0.38.plist` exists but does not parse.

- C xbps 0.60.7: treated as if no database existed. `xbps-query -l`
  prints nothing and exits 0. This is not a decision upstream made: the
  parse failure leaves a stale `errno` behind and the caller reads it as
  ENOENT.
- slxbps: reports that the database cannot be read and fails.

Reason: on the write side, "no database" means "start a new one", which
would replace a damaged database with an empty one.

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

## Not implemented yet

Not divergences in behaviour, but the tool says so instead of doing the
work:

- `ftp://` repositories
- importing a repository's key and verifying a downloaded index (the
  verification itself is in `pkg/xbps`)
