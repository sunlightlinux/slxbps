# Demo

A shell in a stock Void Linux container with the Go tools first in
`PATH`, so that `xbps-query` and friends are slxbps and everything not
ported yet is still the C xbps. The C versions of the ported tools stay
reachable under `/ref` for side-by-side runs.

```bash
./demo/run.sh                          # interactive shell
./demo/run.sh xbps-query -Rs zlib      # one command
```

It uses the image of `tests/container` and builds it if missing.
