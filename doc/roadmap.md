# Roadmap

Reference: xbps master (0.60.7 line). The order follows what each step
needs from the ones before it.

| Phase | Content | State |
|------:|---------|-------|
| 1 | proplib, read side of libxbps, `xbps-digest`, `xbps-uhelper`, `xbps-query` | done |
| 2 | fetch (HTTP/HTTPS with resume, mtime), RSA signature verification, repository sync and key import; `xbps-fetch`, `xbps-uhelper fetch` | done |
| 3 | pkgdb write side: `xbps-pkgdb`, `xbps-alternatives`, `xbps-reconfigure` | done |
| 4 | transactions: dependency resolution, unpack, configure, remove, obsoletes; `xbps-install`, `xbps-remove` | done |
| 5 | builder side: `xbps-create`, `xbps-rindex`, `xbps-checkvers`, `xbps-dgraph`, `xbps-fbulk` | done |
| 6 | `xbps-uchroot`, `xbps-uunshare` | done |
| 7 | upstream's ATF/kyua suite run against the Go binaries; xbps-src building packages with them | done: the 295 tests end the same way with all 16 tools the Go ones; `xbps-src` builds `zlib`, `which` and `ncurses` (10 packages) with the Go tools in place of the C ones on the host and inside the masterdir, through `xbps-uunshare` and through the setuid `xbps-uchroot`, natively and cross for aarch64, and the packages are the ones the C tools give, member for member (`tests/real/src.sh`) |
