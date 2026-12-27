# Fuzz tests

Parsers that read files slxbps did not write: a package database or a
repository index may be damaged, and repository data comes from the
network. None of them may panic or hang, whatever the input.

```bash
go test ./tests/fuzz/                                   # seed corpus only
go test ./tests/fuzz/ -run '^$' -fuzz FuzzPlist -fuzztime 60s
```

`./tests/fuzz/run.sh` runs every target for 20 s (`FUZZTIME=60s` for
longer), as the GitHub workflow does. A run that Go's engine ends with
"context deadline exceeded", with no failing input and nothing else
said, is made again, twice at most, and then warned about; any other
failure is one. `./tests/fuzz/selftest.sh` proves the script tells them
apart.

`FuzzArchive` gives arbitrary bytes to the archive reader, as a package
or an index would arrive. `FuzzExtractEntry` is beside the code it
tests, in `pkg/xbps`, because it calls the unexported extractor: for
any member name, link target and type, nothing beside the root
directory may change.

```bash
go test ./tests/fuzz/ -run '^$' -fuzz FuzzArchive -fuzztime 60s
go test ./pkg/xbps -run '^$' -fuzz FuzzExtractEntry -fuzztime 60s
```

`FuzzRepoConf`, `FuzzHistoryEntry` and `FuzzSettings` are for what the
`slxbps` command reads of its own: the repository lines of
configuration files, which an administrator or a package wrote, the
entries of the record of operations, and its settings file (an error
hands out no settings; what was read, written out, reads the same). Whatever the files hold, nothing panics; a file of the
system directory is never written; a repository disabled and enabled
again leaves the repositories as they were; an entry that can be read
can be written and read back the same.

`FuzzRepoNews` is for the two files `list-newest` keeps: whatever they
hold, a look ends without a panic, and damaged news are said and not
written over. `FuzzPkgStrings` gives the functions for package names,
versions and patterns any pair of strings.

```bash
go test ./tests/fuzz/ -run '^$' -fuzz FuzzRepoConf -fuzztime 60s
go test ./tests/fuzz/ -run '^$' -fuzz FuzzHistoryEntry -fuzztime 60s
go test ./tests/fuzz/ -run '^$' -fuzz FuzzSettings -fuzztime 60s
go test ./tests/fuzz/ -run '^$' -fuzz FuzzRepoNews -fuzztime 60s
go test ./tests/fuzz/ -run '^$' -fuzz FuzzPkgStrings -fuzztime 60s
```

The rest, what each claims:

| Target | Package | Claim |
| --- | --- | --- |
| `FuzzRepodata` | `tests/fuzz` | any index, stage and package database: every question and transaction ends |
| `FuzzResolve` | `tests/fuzz` | the same for generated dependencies, virtual packages and cycles |
| `FuzzRemoveInstalled` | `tests/fuzz` | a files list and alternatives change nothing outside the root on removal |
| `FuzzInstall` | `tests/fuzz` | a committed transaction with a package of any members and files list changes nothing outside the root |
| `FuzzUnpackMembers` | `pkg/xbps` | the members of a package, in any order, change nothing outside the root |
| `FuzzConfRepositories` | `tests/fuzz` | the library and the `slxbps` command see the same repositories |
| `FuzzCmpverOrder` | `tests/fuzz` | `cmpver` is an order, and dependency patterns agree with it |
| `FuzzURLs` | `pkg/xbps` | repository URLs and `Content-Range` |
| `FuzzPubkey` | `pkg/xbps` | public keys and signatures |
| `FuzzTemplate` | `cmd/xbps-checkvers` | a template is read or refused, never a panic |
| `FuzzSelection` | `cmd/slxbps` | what `import` reads is what `export` writes |
