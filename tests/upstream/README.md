# Upstream's shell tests

`xbps/` is a copy of the shell tests (ATF, run by Kyua) of the XBPS
source tree, `tests/xbps/` at commit `b8345365` (2026-11-03), with
their Kyuafiles. The files are upstream's, unmodified; change them by
copying a newer upstream. The C test programs of that tree are not
here: they are ported to Go under `pkg/xbps`.

```sh
./tests/upstream/run.sh                    # all of them
./tests/upstream/run.sh xbps-alternatives  # one directory
VERBOSE=200 ./tests/upstream/run.sh        # show that much of the failures
```

`run.sh` runs them in the reference container of `tests/container`,
twice: with the C tools, and with the Go tools in front of the C tools
in `PATH`. In the second run every tool that is ported is the Go one,
`xbps-create` and `xbps-rindex` among them, which build the packages
and repositories most tests install from; a tool that is not ported yet
is still the C one. A test has to end the same way in both runs: one that fails with
the C tools in this container is not held against the port, and one
that passes with them has to pass.

This suite and the container cases look at different things. A case
compares one command's output, byte for byte, with the C tool's; a test
here checks what a sequence of commands did to a root directory, and
most of what upstream knows about installing, updating and removing
packages is written down in these tests.
