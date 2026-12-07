# Roadmap

Reference: xbps master (0.60.7 line). The order follows what each step
needs from the ones before it.

| Phase | Content | State |
|------:|---------|-------|
| 1 | proplib, read side of libxbps, `xbps-digest`, `xbps-uhelper`, `xbps-query` | done |
| 2 | fetch (HTTP/HTTPS with resume, mtime), RSA signature verification, repository sync and key import; `xbps-fetch`, `xbps-uhelper fetch` | done; sync, key import and verification are library functions until `xbps-install` (phase 4) calls them |
| 3 | pkgdb write side: `xbps-pkgdb`, `xbps-alternatives`, `xbps-reconfigure` | under way: `xbps-pkgdb` and `xbps-alternatives` done |
| 4 | transactions: dependency resolution, unpack, configure, remove, obsoletes; `xbps-install`, `xbps-remove` | |
| 5 | builder side: `xbps-create`, `xbps-rindex`, `xbps-checkvers`, `xbps-dgraph`, `xbps-fbulk` | |
| 6 | `xbps-uchroot`, `xbps-uunshare` | |
| 7 | upstream's ATF/kyua suite run against the Go binaries; xbps-src building packages with them | |
