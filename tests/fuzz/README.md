# Fuzz tests

Parsers that read files slxbps did not write: a package database or a
repository index may be damaged, and repository data comes from the
network. None of them may panic or hang, whatever the input.

```bash
go test ./tests/fuzz/                                   # seed corpus only
go test ./tests/fuzz/ -run '^$' -fuzz FuzzPlist -fuzztime 60s
```
