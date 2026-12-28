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
   and upstream's tests: `./tests/upstream/run.sh`;
   for a change to the `slxbps` command, `./tests/frontend/run.sh`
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

Features XBPS does not have are out of scope for the `xbps-*` tools: a
drop-in replacement cannot have options the original lacks. They go
into the `slxbps` command (`cmd/slxbps`,
[doc/slxbps.md](doc/slxbps.md)), which runs the tools and must work
over the C ones too. A command or option added there also goes into
[doc/slxbps.1](doc/slxbps.1) and the completions, and a command into
the table of doc/slxbps.md: `go test ./cmd/slxbps` fails when one of
them lacks it.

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
make compare  # the container, upstream and front-end suites (needs docker)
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
- **Front end**: `./tests/frontend/run.sh` runs the `slxbps` command
  step by step in the same container, over the Go tools and over the C
  tools. There is no C original to compare with: `inside.sh` says what
  each step prints and leaves.
- **Real packages**: `./tests/real/run.sh` installs some 135 packages
  of Void Linux with both sets of tools and compares the two roots.
  Needs the network; run it after touching transactions, unpacking,
  scripts or downloads. `src.sh`, `builder.sh`, `update.sh` and
  `frontend.sh` beside it are described in
  [tests/real/README.md](tests/real/README.md).
- **What the tools take**: `./tests/perf/run.sh` measures processor time
  and memory of both sets of tools in the same container; a row fails for
  a ratio, never for a time. Run it after touching what every package or
  file goes through. See [tests/perf/README.md](tests/perf/README.md).
- **Fuzz targets**: under `tests/fuzz`
  (`go test ./tests/fuzz -run '^$' -fuzz FuzzPlist -fuzztime 60s`).

### Continuous Integration

- **GitHub Actions**, `.github/workflows/tests.yml` ("slxbps tests"), on
  every pull request and every push to `main` or to a branch under
  `dev/`: gofmt, `go vet`, the static build, also for five other
  architectures, `go test -race`, every fuzz target for 20 seconds,
  govulncheck, and the container (with its selftest), upstream and
  front-end suites. `tests/real` is not run there: it depends on what
  Void's mirror holds that day.
- **Tarball verification**, `tarball-verify.yml`, on a pushed tag: the
  archive GitHub makes of the tag is built and its unit tests run, and
  its sha256 is printed for the package template.
- **Jenkins**, the `Jenkinsfile`, on a Sunlight build machine for every
  branch and pull request: `go vet`, the build (also for the other
  architectures) and the unit tests with the race detector. The
  container suites are not run there.

`release-notes.yml` (a release's CHANGELOG section compared with its
commits) and `ci-triage.yml` (a summary of a failed run) are advice, not
gates.

### Project Structure

- `cmd/` - one directory per binary, named as upstream names it;
  `cmd/slxbps` is the front end, which upstream does not have
- `pkg/plist/` - proplib: object model and XML format
- `pkg/xbps/` - libxbps
- `internal/` - `getopt` (GNU getopt_long, with glibc's diagnostics),
  `fnmatch` (POSIX fnmatch), `term`, `cstdio` (C's buffered stdout),
  `csyslog`, `cproc` (execvp, signals), `cpath`, `ccrash`, `fetchcb`
  (the download progress lines), `txn` (what xbps-install and
  xbps-remove share); for the `slxbps` command, `history`, `repoconf`,
  `reponews`, `settings` and `statefile`
- `completions/`, `data/`, `doc/man/` - what the package installs
  besides binaries; upstream's files, unmodified, but for
  `completions/slxbps.*`, which are slxbps's own
- `doc/` - [roadmap](doc/roadmap.md), [divergences](doc/divergences.md),
  the `slxbps` command's [guide](doc/slxbps.md) and
  [manual page](doc/slxbps.1)
- `shell/` - the command-not-found hook of bash and zsh, for `slxbps`
- `tests/container/` - comparison with the C xbps; `tools/` are the
  helper programs its cases use
- `tests/upstream/` - upstream's shell tests and their runner
- `tests/frontend/` - the steps of the `slxbps` command
- `tests/real/` - real packages of Void Linux, with both sets of tools
- `tests/perf/` - processor time and memory, beside the C tools
- `tests/fuzz/` - fuzz targets
- `demo/` - the Go tools in a Void container, interactively
- `tools/stats/` - counts for the documentation
- `lib/` - reserved for a C-ABI libxbps

## License

By contributing, you agree that your contributions will be licensed under the Apache License 2.0.
