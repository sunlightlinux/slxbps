# Stability commitments

slxbps does not define its own interfaces. It implements those of the C
XBPS, and what it promises is that they stay the ones XBPS has.

## The short version

- **The reference is upstream.** For every tool slxbps ships, options,
  output, diagnostics, exit status and files written are those of the
  XBPS version named in `xbps-uhelper -V` (currently 0.60.7, API
  20250629). A difference is a bug, unless it is listed in
  [doc/divergences.md](doc/divergences.md).
- **Compared on x86_64 with glibc.** That is the build of XBPS the
  suites run beside. What the C tools get from the C library there
  (the text of an error number, getopt's messages, how much output is
  held back when it does not go to a terminal) slxbps does the same on
  every system, a musl one included, where the C tools have musl's.
  On Void's musl image the real packages of `tests/real` leave the
  same root with both; the logs differ in where a script's output
  falls among the tool's. The tools build for i686,
  armv7, aarch64, riscv64 and ppc64le and their unit tests pass as a
  32-bit build, but no suite has compared them there with a C build.
- **Files on disk are shared with the C tools.** A package database,
  repository index or binary package written by one implementation is
  read by the other. slxbps writes property lists byte for byte as
  proplib does.
- **"A setup could rely on it" beats "it looks wrong".** Abbreviated
  configuration keys, integer wrap-around in version comparison, an
  inverted environment variable: where the C tools do something odd and
  deterministic, slxbps does the same, and a test pins it. Scripts and
  `xbps-src` were written against what the tools do, not against what
  the manual says.
- **A divergence needs a reason and a record.** It is allowed where the
  upstream behaviour is an accident that loses data or hides an error,
  never for taste. Each has an entry in doc/divergences.md and, where a
  command line can show it, a case in `tests/container` marked `! `.
- **The version follows upstream's.** `xbps-uhelper -V` reports the
  XBPS version being implemented, because `xbps-src` and scripts parse
  it; the slxbps revision is in the `GIT:` field.
- **The `slxbps` command is the exception, and is slxbps's own.** It is
  not part of XBPS and is compared with nothing. Its commands, options
  and exit statuses ([doc/slxbps.md](doc/slxbps.md)) are new and may
  still change between releases, each change in the CHANGELOG; what it
  prints for people (tables, messages) is not an interface; the JSON
  it prints with `--json` is, and from the release that first has it
  its fields are not renamed or removed. Two things
  about it are commitments: it installs, removes and configures
  packages only through the `xbps-*` tools, and writes the
  configuration of XBPS only as files of `xbps.d` that XBPS reads, so
  the C tools go on working beside it (what else it changes it says:
  `merge-conf` merges configuration files, `remove --purge` removes
  those a removal leaves, `remove-key` takes a key away, and
  `rebuild-db`, where no package database can be read, puts back a
  copy of what a tool had written, under the lock the tools take); and
  the history under `var/db/slxbps` is read by every later release.
- **The Go packages under `pkg/` are not a public API.** Import them at
  your own risk; they change with the port.

## Releases

The first release, 1.49.0, covers all 16 tools. From it on what is
above holds for every release; `main` between two releases is work in
progress. A release number says nothing about where the tools have been
used: [SECURITY.md](SECURITY.md#what-has-not-been-done) says that, and
it still asks for a root directory given with `-r`.

## Following upstream

When upstream changes behaviour, slxbps follows in the release that
moves its reference version, and the CHANGELOG names the upstream commit.
Behaviour upstream has only on `master` is not adopted before the Void
package has it, because the comparison suite runs against the packaged
binaries. (`xbps-remove -O` keeping the cached packages of installed
versions is one such change, after 0.60.7: slxbps does what 0.60.7
does, and upstream's test for the new behaviour fails with both.)
