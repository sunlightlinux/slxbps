# Reference environment for the compatibility suite: stock Void Linux
# with the C xbps it ships, a synced repository index, a few cached
# binary packages, a small local repository,
# the tools upstream's own test suite needs, and python3 for
# fixtures/dep-random.py.
FROM ghcr.io/void-linux/void-glibc-full:latest
RUN xbps-install -Syu xbps && xbps-install -Sy atf kyua util-linux bash python3 \
 && xbps-install -y --download-only zlib tzdata which \
 && xbps-pkgdb -m hold zlib && xbps-pkgdb -m repolock tzdata \
 && mkdir -p /ref /repo && cp -a /usr/bin/xbps-* /ref/ \
 && cp /var/cache/xbps/zlib-*.xbps /var/cache/xbps/tzdata-*.xbps /var/cache/xbps/which-*.xbps /repo/ \
 && xbps-rindex -a /repo/*.xbps \
 && rm -f /var/cache/xbps/which-*
