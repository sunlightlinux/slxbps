package main

// example is a command line of the help and what it does.
type example struct {
	line, does string
}

// examples are shown by "slxbps help COMMAND" and in the manual page,
// by command name. TestExamples parses each line with the options of
// its command, so that none of them stops working unseen.
var examples = map[string][]example{
	"install": {
		{"slxbps install -S vim", "fetch the indexes first, then install vim and what it needs"},
		{"slxbps -n install mpv", "show what installing mpv would do, and do nothing"},
		{"slxbps install ./foo-1.0_1.x86_64.xbps", "install a package file"},
	},
	"upgrade": {
		{"slxbps upgrade", "fetch the indexes and update every package"},
		{"slxbps upgrade -x linux --repack", "update all but the kernel, keeping a package of each version replaced"},
		{"slxbps upgrade -L 500", "download at no more than 500 KB a second"},
		{"slxbps upgrade firefox", "update firefox alone, with what it needs"},
		{"slxbps upgrade --from sunlight", "update what one repository has a newer version of, and nothing else"},
	},
	"remove": {
		{"slxbps remove vim", "remove vim"},
		{"slxbps remove --purge nginx", "remove nginx and the configuration files it leaves"},
	},
	"autoremove": {
		{"slxbps autoremove mpv", "remove mpv and the dependencies nothing else needs"},
	},
	"remove-orphans": {
		{"slxbps -n remove-orphans", "show the dependencies nothing needs any more"},
	},
	"fetch": {
		{"slxbps fetch -o /tmp/pkgs vim", "download vim and what it needs into /tmp/pkgs"},
		{"slxbps fetch --no-deps vim", "download vim alone, into the current directory"},
	},
	"hold": {
		{"slxbps hold linux", "keep the kernel at its version; \"list-installed --hold\" lists what is held"},
	},
	"unhold": {
		{"slxbps unhold linux", "let the kernel be upgraded again"},
	},
	"mark": {
		{"slxbps mark auto libfoo", "say libfoo came as a dependency, so remove-orphans may take it"},
		{"slxbps mark manual mpv", "say mpv was asked for"},
	},
	"repolock": {
		{"slxbps repolock slinit", "upgrade slinit only from the repository it came from"},
	},
	"repounlock": {
		{"slxbps repounlock slinit", "let slinit come from any repository again"},
	},
	"search": {
		{"slxbps search editor", "the packages with \"editor\" in their name or description"},
		{"slxbps search font mono", "the packages that both words find"},
		{"slxbps search --name -i lib", "the installed packages with \"lib\" in their name"},
		{"slxbps search -p maintainer @example.org", "the packages whose maintainer has that text"},
		{"slxbps search --from sunlight slinit", "search one repository, by its name in list-repo"},
	},
	"needs-restart": {
		{"slxbps needs-restart", "the programs to restart after an upgrade"},
	},
	"provides": {
		{"slxbps provides htop", "the packages that have the command htop"},
		{"slxbps provides libssl.so.3", "the packages that have that library"},
		{"slxbps provides -i awk", "the installed packages that are an awk"},
	},
	"search-file": {
		{"slxbps search-file /usr/bin/vi", "the installed package that has /usr/bin/vi"},
		{"slxbps search-file -a /usr/bin/htop", "the packages of the repositories that have it"},
		{"slxbps search-file -q '/usr/lib/libssl*'", "only the names of the packages that have a file of libssl"},
	},
	"info": {
		{"slxbps info vim", "what is known of vim, installed or in the repositories"},
		{"slxbps info -s vim mpv", "one line a package: version and description"},
		{"slxbps info -p maintainer,homepage vim", "those properties only"},
		{"slxbps info --from sunlight slinit", "slinit as one repository has it"},
	},
	"files": {
		{"slxbps files vim", "the files of the installed vim"},
		{"slxbps files -a htop", "the files of htop in the repositories"},
		{"slxbps files --size linux-firmware", "its files with their sizes, the largest first, and the sum"},
		{"slxbps files --long --sort-by type bash", "its files and links with type, size and SHA256"},
	},
	"show-file": {
		{"slxbps show-file sudo /etc/sudoers", "the sudoers file as the package brought it"},
	},
	"depends": {
		{"slxbps depends --full mpv", "everything mpv needs, the dependencies of its dependencies too"},
		{"slxbps depends --tree mpv", "the same, as a tree, each package under what needs it"},
		{"slxbps depends --graph mpv | dot -Tsvg -o mpv.svg", "draw that tree, with Graphviz"},
	},
	"rdepends": {
		{"slxbps rdepends glibc", "the installed packages that need glibc"},
		{"slxbps rdepends --tree libass", "all that needs libass, and through what"},
	},
	"graph": {
		{"slxbps graph | sfdp -Goverlap=prism -Tsvg -o system.svg", "draw every installed package and what it needs"},
		{"slxbps graph mpv vlc | dot -Tsvg -o players.svg", "draw what two packages need, and what they share"},
		{"slxbps graph --reverse ffmpeg | dot -Tsvg -o ffmpeg.svg", "draw all that goes with ffmpeg"},
	},
	"blame": {
		{"slxbps blame vim", "who maintains vim, when it was built and where it comes from"},
	},
	"versions": {
		{"slxbps versions firefox", "the versions of firefox there are, and where"},
	},
	"downgrade": {
		{"slxbps downgrade --hold mesa", "go back to the version of mesa before the one installed, and keep it there"},
	},
	"why": {
		{"slxbps why libdrm", "what libdrm is there for: a package asked for, through which ones"},
	},
	"list-installed": {
		{"slxbps list-installed -m", "the packages asked for, not the dependencies"},
		{"slxbps list-installed -i", "with why each is there, hold and lock, date and repository"},
		{"slxbps list-installed --unavailable", "what no repository has any more, which no upgrade will renew"},
		{"slxbps list-installed -a --needed-by", "the dependencies, each with a package asked for that needs it"},
		{"slxbps list-installed --size", "with the room each takes, the largest first, and the sum"},
		{"slxbps list-installed -m --long", "describe the packages asked for: what each is, its homepage, its changes"},
	},
	"list-available": {
		{"slxbps list-available -U", "the packages of the repositories that are not installed"},
		{"slxbps list-available sunlight", "the packages of one repository"},
		{"slxbps list-available sunlight extra", "the packages of two repositories"},
		{"slxbps list-available --long sunlight", "describe the packages of one repository"},
	},
	"list-upgrades": {
		{"slxbps list-upgrades -S", "fetch the indexes, then list what an upgrade would change"},
		{"slxbps list-upgrades -x linux", "what an upgrade that leaves the kernel out would do"},
		{"slxbps list-upgrades -i", "with why each package installed is there, when it came and from where"},
	},
	"list-newest": {
		{"slxbps list-newest", "what the indexes had new or at a new version, when they were last found changed"},
		{"slxbps list-newest -l 5 sunlight", "what one repository had new, the last five times"},
	},
	"list-pending": {
		{"slxbps list-pending", "the packages a run left half done; \"configure-pending\" ends them"},
	},
	"add-repo": {
		{"slxbps add-repo local /srv/xbps", "use the packages of a directory"},
		{"slxbps add-repo -p 10 mirror https://example.org/current", "add a mirror, asked before the others"},
		{"slxbps add-repo -S extra https://example.org/extra", "add a repository and fetch its index at once"},
	},
	"remove-repo": {
		{"slxbps remove-repo local", "stop using it and forget it"},
	},
	"enable-repo": {
		{"slxbps enable-repo local", "use it again"},
	},
	"disable-repo": {
		{"slxbps disable-repo local", "stop using it and keep it configured"},
	},
	"repo-priority": {
		{"slxbps repo-priority local 5", "give it priority 5: a lower number is asked first"},
	},
	"list-repo": {
		{"slxbps list-repo -v", "the repositories in the order they are asked, with the file of each"},
	},
	"update-repo": {
		{"slxbps update-repo", "fetch the indexes of the repositories"},
		{"slxbps update-repo sunlight", "fetch the index of one repository"},
		{"slxbps update-repo -f", "fetch them all whole again, to mend a damaged copy"},
	},
	"index": {
		{"slxbps index /srv/xbps", "make the index of a directory of packages, for add-repo"},
		{"slxbps index --compression gzip /srv/xbps", "write that index in gzip, for a reader that has no zstd"},
	},
	"list-keys": {
		{"slxbps list-keys", "the keys accepted, and the repositories that use them"},
	},
	"remove-key": {
		{"slxbps remove-key 60:ae:0c:d6:f0:95:17:80:bc:93:46:7a:89:af:a3:2d", "stop trusting a key, by its fingerprint"},
	},
	"export": {
		{"slxbps export", "the packages asked for, with their marks, as import reads them"},
	},
	"import": {
		{"slxbps -n import packages.txt", "what importing that file on another system would do"},
	},
	"history": {
		{"slxbps history", "the operations done"},
		{"slxbps history 12", "what operation 12 changed"},
		{"slxbps history --package firefox", "when firefox came, each version it went to, and its marks"},
		{"slxbps history --type upgrade --after 2026-12-01", "the upgrades from that day on"},
		{"slxbps history --undo", "go back to the state before the last operation"},
		{"slxbps -n history --takeback 12", "show how going back to after operation 12 would be done"},
		{"slxbps history --revert 12", "take back what operation 12 did, and keep what was done since"},
	},
	"alternatives": {
		{"slxbps alternatives", "the groups, with their packages and the current one"},
		{"slxbps alternatives --set nvi", "make nvi the vi of the system"},
		{"slxbps alternatives --package vim", "the groups of vim"},
		{"slxbps alternatives --available vi", "every package of the repositories that can be the vi"},
	},
	"check": {
		{"slxbps check", "verify every installed package"},
		{"slxbps check --only deps", "only that the dependencies are installed, which is quick"},
		{"slxbps --json check | jq -r '.[].file // empty'", "the files that are missing or changed"},
		{"slxbps check --conf-files", "the configuration files changed since installation"},
		{"slxbps check --reinstall", "install again the packages whose files fail"},
	},
	"merge-conf": {
		{"slxbps merge-conf", "what the new versions of the configuration files change, each asked about"},
		{"slxbps merge-conf --use-new /etc/ssh/sshd_config", "take the new version of one, keeping yours as .old"},
	},
	"configure-pending": {
		{"slxbps configure-pending", "configure what a run left unconfigured"},
		{"slxbps configure-pending -f dbus", "run the configuration of dbus again"},
	},
	"delete-cache": {
		{"slxbps delete-cache", "remove downloaded packages no repository has, but those the history needs"},
		{"slxbps delete-cache --keep-newest 2", "the same, but the newest two versions of each package stay"},
	},
	"rebuild-db": {
		{"slxbps rebuild-db", "put back a package database that is lost, from the copy slxbps has"},
	},
	"repack": {
		{"slxbps repack firefox", "keep a package file of the installed firefox, to go back to"},
	},
	"config": {
		{"slxbps config", "the directories, repositories and settings XBPS works with"},
	},
	"status": {
		{"slxbps status", "the packages, repositories, upgrades, cache and history, at a glance"},
	},
	"help": {
		{"slxbps help install", "the options of install, and the xbps tool behind it"},
	},
}
