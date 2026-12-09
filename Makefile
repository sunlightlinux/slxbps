# slxbps: build, test, install. The Go toolchain does the work; this
# file is the layout upstream's `make install` gives, for packaging.
#
#   make                 the 16 tools and slxbps, static, in ./_build/bin
#   make check           go vet and the unit tests (with -race)
#   make compare         the comparison with the C xbps (needs docker)
#   make real            real packages with both (docker and the network)
#   make install DESTDIR=...   binaries, manual pages, completions, data
#
# Directories, as upstream's configure names them:

PREFIX       ?= /usr
BINDIR       ?= $(PREFIX)/bin
SHAREDIR     ?= $(PREFIX)/share
MANDIR       ?= $(SHAREDIR)/man
DBDIR        ?= /var/db/xbps

GO           ?= go
BUILD        ?= _build/bin
# What xbps-uhelper -V prints in its GIT: field.
REVISION     ?= $(shell git describe --always --dirty 2>/dev/null || echo slxbps)
LDFLAGS      ?= -s -w -X github.com/sunlightlinux/slxbps/pkg/xbps.Revision=$(REVISION)

TOOLS        := $(notdir $(wildcard cmd/xbps-*))
# Upstream's bash completion is one file under several names.
BASH_NAMES   := xbps-checkvers xbps-create xbps-dgraph xbps-install \
                xbps-pkgdb xbps-query xbps-reconfigure xbps-remove xbps-rindex

.PHONY: all
all:
	CGO_ENABLED=0 $(GO) build -trimpath -ldflags '$(LDFLAGS)' -o $(BUILD)/ ./cmd/...

.PHONY: check
check:
	$(GO) vet ./...
	$(GO) test -race ./...

.PHONY: compare
compare:
	./tests/container/run.sh
	./tests/container/selftest.sh
	./tests/upstream/run.sh
	./tests/frontend/run.sh

# Real packages from a Void mirror, with both sets of tools (network).
.PHONY: real
real:
	./tests/real/run.sh
	./tests/real/src.sh
	./tests/real/builder.sh
	./tests/real/update.sh

# xbps-uchroot is not made setuid here: upstream's install does not
# either. A package that wants xbps-src to use it gives it mode 4755
# and a group, as Void's does.
.PHONY: install
install: all
	install -d $(DESTDIR)$(BINDIR)
	for t in $(TOOLS) slxbps; do install -m 755 $(BUILD)/$$t $(DESTDIR)$(BINDIR)/ || exit 1; done
	install -d $(DESTDIR)$(MANDIR)/man1 $(DESTDIR)$(MANDIR)/man5 $(DESTDIR)$(MANDIR)/man7
	install -m 644 doc/man/*.1 doc/slxbps.1 $(DESTDIR)$(MANDIR)/man1
	install -m 644 doc/man/xbps.d.5 $(DESTDIR)$(MANDIR)/man5
	install -m 644 doc/man/xbps.7 $(DESTDIR)$(MANDIR)/man7
	install -d $(DESTDIR)$(DBDIR)/keys
	install -m 644 data/*.plist $(DESTDIR)$(DBDIR)/keys
	install -d $(DESTDIR)$(SHAREDIR)/xbps.d
	install -m 644 data/repod-main.conf $(DESTDIR)$(SHAREDIR)/xbps.d/00-repository-main.conf
	install -m 644 data/xbps.conf $(DESTDIR)$(SHAREDIR)/xbps.d/xbps.conf
	install -d $(DESTDIR)$(SHAREDIR)/zsh/site-functions
	install -m 644 completions/xbps.zsh $(DESTDIR)$(SHAREDIR)/zsh/site-functions/_xbps
	install -d $(DESTDIR)$(SHAREDIR)/bash-completion/completions
	install -m 644 completions/xbps.bash $(DESTDIR)$(SHAREDIR)/bash-completion/completions/xbps
	install -m 644 completions/slxbps.zsh $(DESTDIR)$(SHAREDIR)/zsh/site-functions/_slxbps
	install -m 644 completions/slxbps.bash $(DESTDIR)$(SHAREDIR)/bash-completion/completions/slxbps
	for f in $(BASH_NAMES); do ln -sf xbps $(DESTDIR)$(SHAREDIR)/bash-completion/completions/$$f || exit 1; done
	install -d $(DESTDIR)$(SHAREDIR)/slxbps
	install -m 644 shell/command-not-found.sh $(DESTDIR)$(SHAREDIR)/slxbps/command-not-found.sh

.PHONY: clean
clean:
	rm -rf _build
