#!/bin/sh
# Print the path of a new root directory for the xbps-dgraph cases. Its
# package database holds made-up packages:
#
#   app       depends on libfoo, on the virtual package virt and on tool;
#             has a property of every type
#   libfoo    depends on base
#   prov      provides virt, depends on base
#   prov2     provides virt as well
#   multi     depends on prov, prov2 and virt: one dependency, two nodes
#   tool, base
#   broken    depends on a package that is not there
#   cyc-a, cyc-b   depend on each other
#
# and its xbps.d names the repository <root>/repo, made with xbps-create:
#
#   rapp      depends on libfoo, virt and base
#   libfoo, prov, base   as above
#   rbroken   depends on a package that is not there
set -e
d=$(mktemp -d)
mkdir -p "$d/var/db/xbps" "$d/etc/xbps.d" "$d/repo" "$d/empty"
echo "repository=$d/repo" > "$d/etc/xbps.d/repo.conf"
pkg() { # name version extra-xml deps...
	name=$1 version=$2 extra=$3; shift 3
	printf '\t<key>%s</key>\n\t<dict>\n' "$name"
	printf '\t\t<key>pkgver</key>\n\t\t<string>%s-%s</string>\n' "$name" "$version"
	if [ $# -gt 0 ]; then
		printf '\t\t<key>run_depends</key>\n\t\t<array>\n'
		for dep; do printf '\t\t\t<string>%s</string>\n' "$dep"; done
		printf '\t\t</array>\n'
	fi
	printf '\t\t<key>state</key>\n\t\t<string>installed</string>\n'
	printf '%s' "$extra"
	printf '\t</dict>\n'
}
{
	printf '<?xml version="1.0" encoding="UTF-8"?>\n<!DOCTYPE plist PUBLIC "-//Apple Computer//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">\n<plist version="1.0">\n<dict>\n'
	pkg app 1.0_1 '		<key>alternatives</key>
		<dict>
			<key>sh</key>
			<array>
				<string>sh:dash</string>
			</array>
		</dict>
		<key>automatic-install</key>
		<true/>
		<key>empty-array</key>
		<array>
		</array>
		<key>hold</key>
		<false/>
		<key>install-script</key>
		<data>ZWNobyBoZWxsbwo=</data>
		<key>installed_size</key>
		<integer>4096</integer>
		<key>mixed-array</key>
		<array>
			<string>first</string>
			<integer>2</integer>
			<true/>
			<string>fourth "quoted" &amp; -dashed-</string>
		</array>
		<key>negative</key>
		<integer>-1</integer>
		<key>short_desc</key>
		<string>An "application" &lt;with&gt; odd-characters</string>
' "libfoo>=1.0" "virt>=1" "tool-1.0_1"
	pkg base 0.1_1 ''
	pkg broken 1.0_1 '' "missing>=1" "base>=0"
	pkg cyc-a 1.0_1 '' "cyc-b>=0"
	pkg cyc-b 1.0_1 '' "cyc-a>=0"
	pkg libfoo 1.2_1 '' "base>=0"
	pkg multi 1.0_1 '' "prov>=0" "prov2>=0" "virt>=1"
	pkg prov 2.0_1 '		<key>provides</key>
		<array>
			<string>virt-1.0_1</string>
		</array>
' "base>=0"
	pkg prov2 1.0_1 '		<key>provides</key>
		<array>
			<string>virt-1.0_1</string>
		</array>
'
	pkg tool 1.0_1 ''
	printf '</dict>\n</plist>\n'
} > "$d/var/db/xbps/pkgdb-0.38.plist"
cd "$d/repo"
xbps-create -q -A noarch -n rapp-1.0_1 -s rapp -D "libfoo>=1.0 virt>=1 base>=0" ../empty
xbps-create -q -A noarch -n libfoo-1.2_1 -s libfoo -D "base>=0" ../empty
xbps-create -q -A noarch -n prov-2.0_1 -s prov -P "virt-1.0_1" -D "base>=0" ../empty
xbps-create -q -A noarch -n base-0.1_1 -s base ../empty
xbps-create -q -A noarch -n newer-3.0_1 -s newer -D "base>=0" ../empty
xbps-create -q -A noarch -n rbroken-1.0_1 -s rbroken -D "missing>=1 base>=0" ../empty
xbps-rindex -a "$d"/repo/*.xbps >/dev/null 2>&1
echo "$d"
