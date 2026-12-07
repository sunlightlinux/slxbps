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

## Not implemented yet

Not divergences in behaviour, but the tool says so instead of doing the
work:

- `xbps-uhelper fetch`
- `ftp://` repositories
- importing a repository's key and verifying a downloaded index (the
  verification itself is in `pkg/xbps`)
