# slxbps

A Go port of [XBPS](https://github.com/void-linux/xbps), the X Binary
Package System of Void Linux, for Sunlight Linux.

The goal is a drop-in replacement: the same commands under the same
names, the same output, diagnostics and exit status, and the same files
on disk, so that an existing system, its repositories and `xbps-src`
cannot tell the difference. Where slxbps knowingly differs it is listed
in [doc/divergences.md](doc/divergences.md).

**State: early.** The read side works; nothing that changes a system is
ported yet. See [doc/roadmap.md](doc/roadmap.md).

| Tool | State |
|------|-------|
| `xbps-digest` | complete |
| `xbps-uhelper` | complete except `fetch` |
| `xbps-query` | complete |
| everything else | not started |

## Build

```bash
CGO_ENABLED=0 go build -trimpath -o . ./cmd/...    # binaries in the repo root
```

## Layout

```
cmd/<tool>/        one directory per binary
pkg/plist/         proplib object model and XML format
pkg/xbps/          libxbps
internal/          getopt_long, fnmatch, terminal helpers
completions/       bash and zsh completions (upstream's)
data/              xbps.conf, repository configuration and key (upstream's)
doc/               roadmap, divergences; doc/man: manual pages
demo/              the Go tools in a Void container, interactively
lib/               reserved for a C-ABI libxbps
tests/container/   comparison with the C xbps in a Void container
tests/fuzz/        fuzz tests of the parsers
tools/stats/       counts for the documentation
```

## Tests

```bash
go test ./...                    # unit tests, incl. upstream's ported ATF cases
./tests/container/run.sh         # every case against the C xbps
./tests/container/selftest.sh    # prove that suite can fail
```

## License

Apache-2.0 for the new code. slxbps is derived from XBPS (2-clause BSD)
and from code XBPS vendors; see [NOTICE](NOTICE) and `LICENSE.xbps`.
