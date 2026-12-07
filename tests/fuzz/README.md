# Fuzz tests

Parsers that read files slxbps did not write: a package database or a
repository index may be damaged, and repository data comes from the
network. None of them may panic or hang, whatever the input.

```bash
go test ./tests/fuzz/                                   # seed corpus only
go test ./tests/fuzz/ -run '^$' -fuzz FuzzPlist -fuzztime 60s
```

`FuzzArchive` gives arbitrary bytes to the archive reader, as a package
or an index would arrive. `FuzzExtractEntry` is beside the code it
tests, in `pkg/xbps`, because it calls the unexported extractor: for
any member name, link target and type, nothing beside the root
directory may change.

```bash
go test ./tests/fuzz/ -run '^$' -fuzz FuzzArchive -fuzztime 60s
go test ./pkg/xbps -run '^$' -fuzz FuzzExtractEntry -fuzztime 60s
```
