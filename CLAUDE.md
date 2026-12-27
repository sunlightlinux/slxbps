# CLAUDE.md

Behavioral guidelines for LLM-assisted work on **slxbps** — a Go port of
XBPS, the package manager of Void Linux, meant as a drop-in replacement
for the C tools on Sunlight Linux.

> Derived from [forrestchang/andrej-karpathy-skills](https://github.com/forrestchang/andrej-karpathy-skills)
> (MIT), based on [Andrej Karpathy's observations](https://x.com/karpathy/status/2015883857489522876)
> on LLM coding pitfalls. Adapted for slxbps: Go idioms and fidelity to
> the C implementation.

**Tradeoff:** These guidelines bias toward caution over speed. For trivial
tasks (typo fixes, obvious one-liners) use judgment — not every change needs
the full rigor.

See [EXAMPLES.md](EXAMPLES.md) for concrete Go examples grounded in slxbps
scenarios.

---

## 1. Think Before Coding

**Don't assume. Don't hide confusion. Surface tradeoffs.**

Before implementing:
- State assumptions explicitly. If uncertain, ask.
- If multiple interpretations exist, present them — don't pick silently.
- If something is unclear, stop. Name what's confusing. Ask.
- **Read the C source first.** The upstream tree
  (https://github.com/void-linux/xbps; `lib/` is libxbps, `bin/` the
  tools, `lib/portableproplib` the property lists) is the specification.
  The manual pages are not: they describe intent, and scripts depend on
  what the code does.
- **Then run the C binary.** Reading tells you what the code says;
  only the binary tells you what it prints. Several behaviours that
  slxbps reproduces (see EXAMPLES.md) could not be predicted from the
  source without knowing glibc.

## 2. Simplicity First

**Minimum code that solves the problem. Nothing speculative.**

- No features beyond what XBPS has in the `xbps-*` tools and in
  `pkg/xbps`' behaviour. A drop-in replacement cannot have options the
  original lacks. What XBPS lacks goes into the `slxbps` command
  (`cmd/slxbps`, [doc/slxbps.md](doc/slxbps.md)), which runs the tools
  and must work over the C ones too.
- No abstractions for single-use code.
- No error handling for impossible scenarios; validate at boundaries
  (files on disk, repository data, the command line).
- Three similar lines beat a premature generic helper.

**Go-specific:**
- Prefer `switch` over strategy-pattern struct hierarchies.
- Don't add interfaces for a single implementer.
- Keep upstream's function boundaries where it costs nothing, and name
  the C function in the Go one's comment (`// PkgdbGetPkg is
  xbps_pkgdb_get_pkg()`): the next reader will be diffing the two.
- No cgo. The tools are built with `CGO_ENABLED=0` and must stay static.

Ask yourself: "Would a senior Go engineer say this is overcomplicated?"
If yes, simplify.

## 3. Surgical Changes

**Touch only what you must. Clean up only your own mess.**

When editing existing code:
- Don't "improve" adjacent code, comments, or formatting.
- Don't refactor things that aren't broken.
- If you notice unrelated dead code, mention it — don't delete it.

**slxbps-specific:**
- **Don't "fix" upstream behaviour in passing.** Output, diagnostics,
  exit status and files written are the contract
  ([STABILITY.md](STABILITY.md)). Odd but deterministic behaviour is
  reproduced and pinned by a case. A deliberate difference needs an
  entry in [doc/divergences.md](doc/divergences.md) and a `! ` case.
- **Property lists are byte-exact.** `pkg/plist` writes what proplib
  writes and iterates dictionaries in strcmp order. Never range over a
  Go map where output or a written file depends on the order.
- **Exit statuses are errno values.** Many paths return `errno`
  straight to the shell; keep the number, not just "non-zero".
- **Upstream's files stay unmodified.** `completions/`, `data/`,
  `doc/man/`, `tests/upstream/xbps/`, the `testdata` fixtures and the texts in `LICENSE.xbps` are copies. Change them by copying a newer
  upstream, not by editing.

The test: every changed line should trace directly to the user's request.

## 4. Goal-Driven Execution

**Define success criteria. Loop until verified.**

- "Port mode X of tool Y" → "Write the cases for X, error paths
  included, in `tests/container/cases`; make them pass."
- "Fix the bug" → "Add the case or test that shows it, then make it
  pass."

**Verification commands in slxbps:**
- `go build ./...`, `go vet ./...`
- `go test ./...` — unit tests, including upstream's ported ATF cases.
- `./tests/container/run.sh` — every case with the C tools and with the
  Go tools in a Void Linux container; stdout, stderr and exit status
  must match. `VERBOSE=20` shows the diffs.
- `./tests/container/selftest.sh` — proves that suite can still fail.
  Run it after touching `compare.sh`, `lib.sh` or `run.sh`.
- `./tests/upstream/run.sh` — upstream's own shell tests, with the C
  tools and with the Go tools in front of them; each test must end the
  same way. This is the oracle for anything that installs, updates or
  removes.
- `./tests/real/run.sh` — real packages of Void Linux installed with
  both sets of tools; the two roots must be the same. Needs the
  network. Run it after touching transactions, unpacking, scripts or
  downloads.
- `./tests/perf/run.sh` — processor time and memory of the Go tools as
  multiples of the C tools'. Run it after touching what every package,
  file or index entry goes through.
- `go test ./tests/fuzz -run '^$' -fuzz FuzzPlist -fuzztime 30s` — one
  fuzz target. A finding is first checked against the C binary: it may
  be upstream's behaviour, to pin rather than fix.
- `./tests/frontend/run.sh` — the `slxbps` command in the container,
  over the Go tools and over the C tools. There is no C original to
  compare with: `inside.sh` says what each step prints and leaves.
- `go run ./tools/stats` — the counts, before writing one into a
  document.

**Keep the progress current.** A change that ports a tool or finishes a
piece of a phase updates, in the same commit: the **Progress** row and
the table of binaries in README.md, the State column of
[doc/roadmap.md](doc/roadmap.md), and CHANGELOG.md.

Strong success criteria let you loop independently. Weak criteria
("make it work") require constant clarification.
