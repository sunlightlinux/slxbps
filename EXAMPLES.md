# EXAMPLES.md

Concrete examples for the principles in [CLAUDE.md](CLAUDE.md). Each is
something that happened while porting, not a hypothetical.

> Derived from [forrestchang/andrej-karpathy-skills](https://github.com/forrestchang/andrej-karpathy-skills)
> (MIT). Examples rewritten for Go + slxbps.

---

## 1. Think Before Coding

### Example 1 — The natural Go type changes the output

**Task:** port proplib's dictionary.

**What comes naturally:**

```go
type Dict map[string]Object
```

**Problem:** proplib keeps a dictionary sorted by `strcmp` of its keys
and every listing in xbps walks it in that order. `xbps-query -l`
through a Go map prints the packages in a different order on every run;
a written `pkgdb` would differ from the C one byte for byte.

**What was done:** a sorted key slice beside the map, and a test that
sets keys out of order and checks the iteration
(`TestDictOrder`), plus a round trip of real proplib files that must
come back identical.

### Example 2 — The manual says less than the code

**Task:** port the `xbps.d` parser.

Reading `xbps.d(5)` gives a list of keywords. Reading `lib/conf.c` shows
they are looked up with `bsearch` and a `strncmp` over the length of
what the file wrote, so `repo=...` works as `repository=...`. A parser
written from the manual would reject configuration the C tools accept.
The port keeps the prefix match; `TestConfKeyPrefix` pins it.

---

## 2. Simplicity First

### Example — Use the standard library, until the output says otherwise

**Task:** `xbps-query --regex`.

Go's `regexp` is the right tool and a POSIX ERE engine of our own would
be weeks of work. But two things showed up only when the C binary was
run next to it:

- error messages are `regerror`'s, so the port maps Go's syntax errors
  to those texts;
- glibc accepts a `)` with no `(` open as a literal, RE2 refuses it, so
  the pattern is rewritten before compiling (`ereToRE2`).

That is the whole adaptation: two small functions, each for a case in
`tests/container/cases/query.cases`. Not a regex engine.

---

## 3. Surgical Changes

### Example 1 — A fuzz finding that was not a bug

The fuzzer reported that version comparison is not antisymmetric:

```
Cmpver("0", "80000000000000000000000000000") = -1
Cmpver("80000000000000000000000000000", "0") = -1
```

**The tempting fix:** parse components as `uint64` or `big.Int`.

**What the C binary does:** exactly the same. Components are `int` in
`dewey.c` and wrap. A repository index is ordered by this function;
changing it makes the two implementations disagree on which package is
newer.

**What was done:** nothing in the code. The check was removed from the
fuzz target with a comment, and six `cmpver` cases with huge numbers
were added to the container suite so the wrap is now tested.

### Example 2 — A difference that was kept, and recorded

A `pkgdb` that exists but does not parse: the C tools treat it as
absent, because the failed parse leaves a stale `errno` that reads as
`ENOENT`. Here matching upstream would mean that the write side starts
a fresh database over a damaged one.

slxbps reports the error instead. This is the only kind of difference
allowed (STABILITY.md), and it has two parts besides the code: an entry
in `doc/divergences.md`, and its cases marked `! ` so the suite fails if
the difference goes away unnoticed.

---

## 4. Goal-Driven Execution

### Example — "Port xbps-uhelper"

```
1. Read bin/xbps-uhelper/main.c; list the modes.
   → verify: every mode has lines in cases/uhelper.cases,
     including wrong argument counts and bad input.
2. Run the cases against the C binary alone, look at the results.
   → verify: they exercise what was meant (an error path that prints
     the usage for every case tests the usage, nothing else).
3. Port; ./tests/container/run.sh cases/uhelper.cases
   → verify: 0 unexpected.
4. ./tests/container/selftest.sh
   → verify: the harness still reports a difference.
```

Step 4 is not ceremony. A comparison that cannot fail passes every run,
and `0 unexpected` from it means nothing.
