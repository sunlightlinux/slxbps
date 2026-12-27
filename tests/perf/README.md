# What the tools take

Processor time and memory of the Go tools beside the C tools: the same
command with both, in the reference container of `tests/container`.

```sh
./tests/perf/run.sh                 # every row
./tests/perf/run.sh index           # the rows with "index" in their name
ROUNDS=15 ./tests/perf/run.sh       # on a machine that does other work
KEEP_IMAGE=1 ./tests/perf/run.sh    # the image as it is
```

It is run by hand, like `tests/real`: no workflow runs it, and
`go test ./...` does not.

**A ratio, never a time.** What a row asserts is how many times the C
tool's processor time and peak of memory the Go tool takes. A slow or a
busy machine slows both. The two take turns, and the least of seven
rounds counts. A difference of less than 5 ms or 8 MiB is never a
failure: a ratio of two small numbers says nothing. The time on the
clock is not looked at; it depends on the disk and on what else runs.

**The limits** are in `inside.sh`, with some room above what was
measured, so that a row fails for a change of the code and not for the
day. One that is far above 1 says where the Go tool is behind:

- `index-add` and `index-add-same` open hundreds of packages for a few
  kilobytes of each, and every one gets read buffers of its own;
- `install`, `check-all` and what reads packages keep more in memory,
  because the garbage collector lets the heap grow to twice what is in
  use.

When a change makes a row better, lower its limit in the same commit.

`fixture.py` makes up what is measured on: an index of 8000 packages and
300 packages with 8500 files. `tools/ratio` runs and measures. The memory
of a process counts from that of the program that starts it, some 5 MiB,
so for the smallest tools the ratio of the memory says less than it
seems to.

That a command prints the same with both is the business of
`tests/container`; here both only have to end with the same status.
Benchmarks of single functions are beside the code:
`go test ./pkg/... ./cmd/... -run '^$' -bench . -benchmem`.
