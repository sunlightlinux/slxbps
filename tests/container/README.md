# Container tests

The Go tools against the C xbps, in the environment the C xbps lives
in: a stock Void Linux container with an installed system, a synced
repository index, cached binary packages and a small local repository.

```bash
./tests/container/run.sh                     # all case files
./tests/container/run.sh cases/query.cases   # one of them
VERBOSE=20 ./tests/container/run.sh          # show up to 20 diff lines per failure
KEEP_IMAGE=1 ./tests/container/run.sh        # reuse the image from the last run
./tests/container/selftest.sh                # prove the suite can fail
```

Requirements: Go, and a `docker` (or `CONTAINER_RUNTIME=podman`) the
user may talk to.

## How it works

Every line of `cases/*.cases` is a shell command. `compare.sh` runs it
twice in fresh scratch directories, once with the C tools first in
`PATH` and once with the Go tools, and requires stdout, stderr and the
exit status to be identical.

A line starting with `! ` is a documented divergence (see
`doc/divergences.md`): it must differ, and is reported if it stops
differing.

`cases/*.pcases` are cases that need a privileged container: real runs
of `xbps-uchroot` and `xbps-uunshare`, which the default seccomp filter
and capability set refuse (the `.cases` files of those tools pin the
errors that leaves), and in `install.pcases` a root directory on a
small tmpfs, where unpacking runs out of inodes and of room. They are
not part of a plain run:

```bash
PRIVILEGED=1 KEEP_IMAGE=1 ./tests/container/run.sh cases/uchroot.pcases cases/uunshare.pcases
```

The reference is whatever xbps the Void image ships at build time, so
`KEEP_IMAGE=1` is what makes two runs comparable. Cases that print
package versions compare the two tools on the same data and do not
depend on what those versions are.

## Random packages

`cases/deps.cases` ends with lines that each run twenty scripts of
`fixtures/dep-random.py`: a seed gives a set of made-up packages that
depend on, provide, replace, conflict with and revert each other, in
two repositories, and a few commands that install, update, remove,
hold and lock them. A difference names the line; `VERBOSE=200` shows
under which `== seed N` it is, and

```bash
python3 tests/container/fixtures/dep-random.py N
```

prints that script, to read or to cut down to a case of its own. More
seeds are more cases: the script leaves out what the C tools have no
behaviour to compare with (see its head and `doc/divergences.md`).
Seeds 1 to 2000 gave no difference when it was written; one that does
is either a defect or one more thing for the script to leave out.
