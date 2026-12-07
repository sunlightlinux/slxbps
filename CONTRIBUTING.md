# Contributing to slxbps

Thank you for your interest in contributing to slxbps!

## How to Contribute

### Reporting Issues

- Use the GitHub issue tracker to report bugs
- The most useful report is a command whose result differs from the C
  xbps: the command, both outputs, both exit statuses
- Include `xbps-uhelper -V` of both, and the Go version

### Submitting Changes

1. Fork the repository
2. Create a feature branch (`git checkout -b feature/my-change`)
3. Make your changes
4. Run tests: `go test ./...`
5. Run the comparison suite: `./tests/container/run.sh`
   and upstream's tests: `./tests/upstream/run.sh`
6. Add a `[Unreleased]` entry to [CHANGELOG.md](CHANGELOG.md) if the
   change is user-visible.
7. Commit with a clear message
8. Push to your fork and open a Pull Request

### Porting a Tool or a Library Function

slxbps is a port, so the question is never "how should this work" but
"what does the C code do". Read the upstream source first
(https://github.com/void-linux/xbps), keep its function boundaries
where that costs nothing, and name the C function a Go one stands for
in its comment.

A ported command is not done until `tests/container/cases` has lines
for each of its modes, its error paths included, and they pass. Where
you decide not to do what upstream does, [STABILITY.md](STABILITY.md)
says when that is allowed; add the entry to
[doc/divergences.md](doc/divergences.md) and mark the case with `! `.

Features XBPS does not have are out of scope for now: a drop-in
replacement cannot have options the original lacks.

### Code Style

- Follow standard Go conventions (`gofmt`, `go vet`)
- Keep changes focused and minimal
- Add tests for new functionality
- No cgo: the tools are built static (`CGO_ENABLED=0`)

### Development Setup

```bash
git clone https://github.com/sunlightlinux/slxbps.git
cd slxbps
make          # or: go build ./...
make check    # go vet, go test -race
```

### Testing

`go run ./tools/stats` prints the current counts.

- **Unit tests**: `go test ./...`. Upstream's ATF cases for libxbps are
  ported in `pkg/xbps/upstream_test.go` with upstream's fixtures.
  `SLXBPS_PLIST_CORPUS=<dir> go test ./pkg/plist` round-trips every
  `*.plist` under a directory, e.g. a copy of `/var/db/xbps`.
- **Container**: `./tests/container/run.sh` runs every case with the C
  tools and with the Go tools in a Void Linux container and compares
  stdout, stderr and exit status. `./tests/container/selftest.sh`
  proves it reports a difference. Requires Docker, or
  `CONTAINER_RUNTIME=podman`.
- **Upstream's tests**: `./tests/upstream/run.sh` runs the shell tests
  of the XBPS source tree in the same container, with the C tools and
  with the Go tools in front of them; each test must end the same way.
- **Real packages**: `./tests/real/run.sh` installs some 135 packages
  of Void Linux with both sets of tools and compares the two roots.
  Needs the network; run it after touching transactions, unpacking,
  scripts or downloads.
- **Fuzz targets**: under `tests/fuzz`
  (`go test ./tests/fuzz -run '^$' -fuzz FuzzPlist -fuzztime 60s`).

### Project Structure

- `cmd/` - one directory per binary, named as upstream names it
- `pkg/plist/` - proplib: object model and XML format
- `pkg/xbps/` - libxbps
- `internal/` - `getopt` (GNU getopt_long, with glibc's diagnostics),
  `fnmatch` (POSIX fnmatch), `term`, `cstdio` (C's buffered stdout),
  `csyslog`, `cproc` (execvp, signals), `cpath`, `ccrash`, `fetchcb`
  (the download progress lines), `txn` (what xbps-install and
  xbps-remove share)
- `completions/`, `data/`, `doc/man/` - what the package installs
  besides binaries; upstream's files, unmodified
- `doc/` - [roadmap](doc/roadmap.md), [divergences](doc/divergences.md)
- `tests/container/` - comparison with the C xbps; `tools/` are the
  helper programs its cases use
- `tests/upstream/` - upstream's shell tests and their runner
- `tests/fuzz/` - fuzz targets
- `demo/` - the Go tools in a Void container, interactively
- `tools/stats/` - counts for the documentation
- `lib/` - reserved for a C-ABI libxbps

## License

By contributing, you agree that your contributions will be licensed under the Apache License 2.0.
