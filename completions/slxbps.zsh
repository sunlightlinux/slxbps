#compdef slxbps
# zsh completion for slxbps(1).

_slxbps_installed() {
	local -a pkgs
	pkgs=(${(f)"$(xbps-query -l 2>/dev/null | sed 's/^.. \([^ ]*\)-.* .*/\1/')"})
	_wanted packages expl 'installed package' compadd -a pkgs
}

# The operations "slxbps history" lists, each with its kind and date.
_slxbps_operations() {
	local -a ops
	ops=(${(f)"$(slxbps history 2>/dev/null | awk 'NR > 1 && $1 ~ /^[0-9]+$/ { print $1 ":" $4 ", " $2 " " $3 }')"})
	_describe -V operation ops
}

# The versions "slxbps versions" lists of the package on the line, the
# first word after the command that is not an option, older than the
# one installed: "downgrade" refuses the others.
_slxbps_versions() {
	local -a vs
	local i pkg= seen=
	for ((i = 2; i < CURRENT; i++)); do
		if [[ -z $seen ]]; then
			[[ $words[i] == downgrade ]] && seen=1
		elif [[ $words[i] != -* ]]; then
			pkg=$words[i]; break
		fi
	done
	[[ -n $pkg ]] || return 1
	vs=(${(f)"$(slxbps versions -- $pkg 2>/dev/null | awk 'NR > 1 && older { print $1 } $2 ~ /^installed,?$/ { older = 1 }')"})
	compadd -a vs
}

# The packages of the repositories that begin with what is typed, once
# something is: the repositories have thousands.
_slxbps_available() {
	local -a pkgs
	[[ -n $PREFIX ]] || return 1
	pkgs=(${(uf)"$(xbps-query -Rs "$PREFIX*" 2>/dev/null | sed 's/^... \([^ ]*\)-.* .*/\1/')"})
	_wanted packages expl 'package' compadd -a pkgs
}

# The configuration files with a new version waiting, from
# "slxbps --json merge-conf": its "file" lines.
_slxbps_pending_conf() {
	local -a files
	files=(${(f)"$(slxbps --json merge-conf 2>/dev/null | sed -n 's/^    "file": "\(.*\)",$/\1/p')"})
	_wanted files expl 'configuration file with a new version' compadd -a files
}

# Repository names from "slxbps list-repo": the second column; the
# third is the state, enabled or disabled. $1 picks one state.
_slxbps_repos() {
	local -a names
	names=(${(f)"$(slxbps list-repo 2>/dev/null | awk -v want="$1" \
		'NR > 1 && $2 != "" && (want == "" || $3 == want) { print $2 }')"})
	_wanted repositories expl 'repository' compadd -a names
}
_slxbps_repos_enabled() { _slxbps_repos enabled }
# Fingerprints of the accepted keys, from "slxbps list-keys".
_slxbps_keys() {
	local -a keys
	keys=(${(f)"$(slxbps list-keys 2>/dev/null | awk 'NR > 1 && $1 ~ /^[0-9a-f][0-9a-f]:/ && NF >= 5 { print $1 }')"})
	_wanted keys expl 'fingerprint' compadd -a keys
}
_slxbps_repos_disabled() { _slxbps_repos disabled }

_slxbps() {
	local context state state_descr line
	typeset -A opt_args

	local -a global commands
	global=(
		'(-r --rootdir)'{-r,--rootdir}'[work on the system under DIR]:directory:_files -/'
		'(-C --config)'{-C,--config}'[configuration directory instead of <rootdir>/etc/xbps.d]:directory:_files -/'
		'(-c --cachedir)'{-c,--cachedir}'[package cache instead of <rootdir>/var/cache/xbps]:directory:_files -/'
		'*'{-R,--repository}'[use this repository before the configured ones]:repository URL:'
		'--ignore-conf-repos[use the repositories given with --repository only]'
		'--memory-sync[fetch the indexes of remote repositories into memory, and write none]'
		'(-y --yes)'{-y,--yes}'[assume yes, but not to the import of a repository key]'
		'(-n --dry-run)'{-n,--dry-run}'[show what would be done and do nothing]'
		'--no-history[do not record this operation in the history]'
		'--retry[when a download fails, try the run again up to N times]:times (0 to 10):'
		'(-L --bandwidth-limit)'{-L,--bandwidth-limit}'[download no faster than KB a second]:KB a second (0\: no limit):'
		'--no-color[no colours on the terminal]'
		'--json[give the result as JSON]'
		'(-v --verbose)'{-v,--verbose}'[verbose messages]'
		'(-d --debug)'{-d,--debug}'[debug messages on standard error]'
		'(- *)'{-h,--help}'[show help]'
		'(- *)'{-V,--version}'[show the version]'
	)

	commands=(
		'autoremove:remove packages and the dependencies only they needed'
		'rmf:remove packages and the dependencies only they needed'
		'fetch:download packages without installing them'
		'export:write the packages asked for, their marks and repositories, for import'
		'import:install the packages of a file export wrote, with their marks'
		'fc:download packages without installing them'
		'hold:keep packages at their version when upgrading'
		'install:install packages, with what they depend on'
		'it:install packages, with what they depend on'
		'remove:remove packages'
		'rm:remove packages'
		'remove-orphans:remove dependencies that nothing needs any more'
		'rmo:remove dependencies that nothing needs any more'
		'unhold:let packages on hold be upgraded again'
		'upgrade:update every package, or the ones named'
		'up:update every package, or the ones named'
		'blame:show who maintains a package and where it comes from'
		'bl:show who maintains a package and where it comes from'
		'info:show what is known about packages'
		'why:show what an installed package is there for'
		'versions:list the versions of a package there are to install, and where'
		'vs:list the versions of a package there are to install, and where'
		'downgrade:install an older version of a package'
		'list-available:list the packages of the repositories'
		'la:list the packages of the repositories'
		'list-installed:list the installed packages'
		'li:list the installed packages'
		'list-newest:list the packages that came new to the repositories'
		'ln:list the packages that came new to the repositories'
		'list-pending:list packages whose installation or removal did not finish'
		'lp:list packages whose installation or removal did not finish'
		'list-upgrades:list the packages an upgrade would change'
		'lu:list the packages an upgrade would change'
		'search:search packages by name and description'
		'sr:search packages by name and description'
		'needs-restart:list the running programs that still use files an update replaced'
		'nr:list the running programs that still use files an update replaced'
		'provides:find the packages that have a command, a library or a virtual package'
		'pv:find the packages that have a command, a library or a virtual package'
		'search-file:find the package a file belongs to'
		'sf:find the package a file belongs to'
		'add-repo:add a repository'
		'ar:add a repository'
		'disable-repo:stop using repositories, and keep them configured'
		'dr:stop using a repository, and keep it configured'
		'enable-repo:use disabled repositories again'
		'er:use a disabled repository again'
		'list-repo:list the repositories, in the order they are used'
		'lr:list the repositories, in the order they are used'
		'list-keys:list the repository keys that were accepted'
		'lk:list the repository keys that were accepted'
		'index:make or bring up to date the index of a directory of packages'
		'ix:make or bring up to date the index of a directory of packages'
		'remove-key:stop trusting a repository key'
		'rk:stop trusting a repository key'
		'remove-repo:remove repositories'
		'rr:remove a repository'
		'repo-priority:change the place of a repository in the order'
		'rp:change the place of a repository in the order'
		'update-repo:fetch the indexes of the repositories'
		'ur:fetch the indexes of the repositories'
		'history:show the operations done, or go back to the state after one'
		'hs:show the operations done, or go back to the state after one'
		'check:verify the files of installed packages'
		'configure-pending:configure packages that were unpacked and not configured'
		'merge-conf:merge the new versions of configuration files'
		'mc:merge the new versions of configuration files'
		'cp:configure packages that were unpacked and not configured'
		'delete-cache:remove downloaded packages that are no longer of use'
		'rebuild-db:put back a package database that is lost or damaged'
		'repack:make package files of installed packages, to go back to them later'
		'dc:remove downloaded packages that are no longer of use'
		'depends:list what a package depends on'
		'deps:list what a package depends on'
		'rdepends:list what depends on a package'
		'rdeps:list what depends on a package'
		'graph:write the dependencies of packages as a graph for Graphviz'
		'files:list the files of a package'
		'fl:list the files of a package'
		'show-file:print a file of a package'
		'cat:print a file of a package'
		'mark:say whether packages were asked for or came as dependencies'
		'repolock:keep packages to the repository they were installed from'
		'repounlock:let packages be upgraded from any repository again'
		'alternatives:list the alternatives, or choose a package for them'
		'alt:list the alternatives, or choose a package for them'
		'config:show the configuration XBPS works with'
		'cfg:show the configuration XBPS works with'
		'status:show the state of the system'"'"'s packages at a glance'
		'st:show the state of the system'"'"'s packages at a glance'
		'help:describe the commands, or one of them'
		'?:describe the commands, or one of them'
	)

	_arguments -C $global \
		'1: :->command' \
		'*:: :->args' && return

	case $state in
	command)
		_describe -t commands 'slxbps command' commands ;;
	args)
		case $words[1] in
		autoremove|rmf|remove|rm)
			_arguments $global \
				'(-f --force)'{-f,--force}'[remove files even when they were changed]' \
				'(-F --force-revdeps)'{-F,--force-revdeps}'[remove even when installed packages depend on these]' \
				'--purge[remove changed files and the new configuration files XBPS left too]' \
				'--ignore-safety[remove even what the system needs to work]' \
				'--repack[keep a package file of each version that is removed]' \
				'--no-repack[do not repack, though the settings say to]' \
				'*:package:_slxbps_installed' ;;
		remove-orphans|rmo)
			_arguments $global \
				'--purge[remove changed files and the new configuration files XBPS left too]' \
				'--ignore-safety[remove even what the system needs to work]' \
				'--repack[keep a package file of each version that is removed]' \
				'--no-repack[do not repack, though the settings say to]' ;;
		fetch|fc)
			_arguments $global \
				'(-o --output)'{-o,--output}'[directory for the packages]:directory:_files -/' \
				'--no-deps[only the packages named, without what they depend on]' \
				'*--from[download from this repository only]:repository:_slxbps_repos' \
				'*:package:_slxbps_available' ;;
		export)
			_arguments $global ;;
		import)
			_arguments $global \
				'(-S --sync)'{-S,--sync}'[fetch the repository indexes first]' \
				':file:_files' ;;
		check)
			_arguments $global \
				'--conf-files[list the configuration files changed since they were installed]' \
				'--reinstall[install again the packages whose files fail the check]' \
				'--unverified[with --reinstall, accept cached packages that have no valid signature]' \
				'--cache[check the downloaded packages against their signatures and the indexes]' \
				'--only[run only these checks]:checks:_sequence compadd - files dependencies alternatives pkgdb' \
				'*:package:_slxbps_installed' ;;
		hold|unhold|repolock|repounlock)
			_arguments $global '*:package:_slxbps_installed' ;;
		install|it)
			_arguments $global \
				'--ignore-safety[go on even when a new package replaces one the system needs]' \
				'(-S --sync)'{-S,--sync}'[fetch the repository indexes first]' \
				'(-f --force)'{-f,--force}'[install again what is installed]' \
				'(-A --automatic)'{-A,--automatic}'[mark the packages as installed automatically]' \
				'--download-only[download the packages to the cache and install nothing]' \
				'--ignore-file-conflicts[go on when two packages bring the same file]' \
				'--unpack-only[unpack the packages and do not configure them]' \
				'--staging[use the staged packages of the repositories too]' \
				'--reproducible[leave out of the package database what differs from run to run]' \
				'--repack[keep a package file of each version that is replaced]' \
				'--no-repack[do not repack, though the settings say to]' \
				'*:package or package file:_alternative "packages:package:_slxbps_available" "files:package file:_files -g \"*.xbps\""' ;;
		upgrade|up)
			_arguments $global \
				'--ignore-safety[go on even when a new package replaces one the system needs]' \
				'--no-sync[use the repository indexes as they were last fetched]' \
				'*--from[upgrade from this repository only]:repository:_slxbps_repos' \
				'*'{-x,--exclude}'[leave this installed package at its version]:package:_slxbps_installed' \
				'*--exclude-from[leave the installed packages that match a line of this file at their version]:file:_files' \
				'--download-only[download the packages to the cache and install nothing]' \
				'--ignore-file-conflicts[go on when two packages bring the same file]' \
				'--unpack-only[unpack the packages and do not configure them]' \
				'--staging[use the staged packages of the repositories too]' \
				'--reproducible[leave out of the package database what differs from run to run]' \
				'--repack[keep a package file of each version that is replaced]' \
				'--no-repack[do not repack, though the settings say to]' \
				'*:package:' ;;
		repack)
			_arguments $global '*:package:_slxbps_installed' ;;
		list-available|la)
			_arguments $global \
				'(-U --uninstalled)'{-U,--uninstalled}'[only the packages that are not installed at that version]' \
				'(-l --long)'{-l,--long}'[describe each package: what it is, its homepage, its changes]' \
				'*:repository:_slxbps_repos' ;;
		blame|bl)
			_arguments $global \
				'(-a --available)'{-a,--available}'[show the package of the repositories]' \
				'*:package:_slxbps_installed' ;;
		why)
			_arguments $global \
				'*:package:_slxbps_installed' ;;
		versions|vs)
			_arguments $global ':package:_slxbps_installed' ;;
		downgrade)
			_arguments $global \
				'--hold[put the package on hold at that version]' \
				'--unverified[accept cached packages that have no valid signature]' \
				'--repack[keep a package file of the version that goes]' \
				'--no-repack[do not repack, though the settings say to]' \
				'--ignore-safety[go on even when the system needs what would change]' \
				':package:_slxbps_installed' \
				':version:_slxbps_versions' ;;
		info)
			_arguments $global \
				'(-a --available)'{-a,--available}'[show the package of the repositories]' \
				'*'{-p,--property}'[show these properties only]:properties:' \
				'(-f --files)'{-f,--files}'[list its files instead]' \
				'(-x --deps)'{-x,--deps}'[list what it depends on instead]' \
				'(-X --revdeps)'{-X,--revdeps}'[list what depends on it instead]' \
				'(-s --short)'{-s,--short}'[one line a package: version and description]' \
				'*--from[show the package of this repository]:repository:_slxbps_repos' \
				'*:package:_slxbps_installed' ;;
		list-installed|li)
			_arguments $global \
				'(-m --manual)'{-m,--manual}'[packages installed on request]' \
				'(-a --automatic)'{-a,--automatic}'[packages installed as dependencies]' \
				'(-H --hold)'{-H,--hold}'[packages on hold]' \
				'(-o --orphans)'{-o,--orphans}'[dependencies that nothing needs any more]' \
				'--repolocked[packages locked to the repository they came from]' \
				'*--from[packages that came from this repository]:repository:_slxbps_repos' \
				'--unavailable[packages that no repository has]' \
				'(-s --size)'{-s,--size}'[with the space each takes, the largest first]' \
				'--date[with when each was installed or last updated, the latest first]' \
				'--needed-by[with a package installed on request that needs each]' \
				'(-l --long)'{-l,--long}'[describe each package: what it is, its homepage, its changes]' \
				'(-i --install-info)'{-i,--install-info}'[version, why installed, hold and lock, date, repository]' ;;
		list-newest|ln)
			_arguments $global \
				'(-l --last --since)'{-l,--last}'[what was noticed the last N times]:count:' \
				'(-l --last)--since[what was noticed from this day on]:date (YYYY-MM-DD):' \
				'--new[only the packages that were not there]' \
				'*:repository:_slxbps_repos' ;;
		list-upgrades|lu)
			_arguments $global \
				'(-S --sync)'{-S,--sync}'[fetch the repository indexes first]' \
				'(-l --long -i --install-info)'{-l,--long}'[describe each package: what it is, its homepage, its changes]' \
				'(-i --install-info -l --long)'{-i,--install-info}'[with why, when and from where the version installed came]' \
				'*--from[what this repository alone has]:repository:_slxbps_repos' \
				'*'{-x,--exclude}'[as if this installed package stayed at its version]:package:_slxbps_installed' \
				'*--exclude-from[as if the installed packages that match a line of this file stayed]:file:_files' ;;
		search|sr)
			_arguments $global \
				'(-i --installed)'{-i,--installed}'[search the installed packages]' \
				'(-e --regex)'{-e,--regex}'[the pattern is an extended regular expression]' \
				'(-p --property)'{-p,--property}'[search this property instead]:property:' \
				'--name[only the packages that have the text in their name or version]' \
				'--description[only the packages that have it in their description]' \
				'*--from[search only this repository]:repository:_slxbps_repos' \
				'*:pattern:' ;;
		provides|pv)
			_arguments $global \
				'(-i --installed)'{-i,--installed}'[ask the installed packages]' \
				'--hint[one line for a command the shell did not find]' \
				'*:command, library or virtual package:' ;;
		search-file|sf)
			_arguments $global \
				'(-a --available)'{-a,--available}'[search the packages of the repositories]' \
				'(-e --regex)'{-e,--regex}'[the pattern is an extended regular expression]' \
				'(-q --quiet)'{-q,--quiet}'[only the names of the packages, once each]' \
				'*:path or pattern:_files' ;;
		add-repo|ar)
			_arguments $global \
				'(-p --priority)'{-p,--priority}'[priority, 0 to 99, lower comes first]:priority:' \
				'(-S --sync)'{-S,--sync}'[fetch the index of this repository at once]' \
				'1:name:' '2:URL or directory:_files -/' ;;
		disable-repo|dr)
			_arguments $global '*:repository:_slxbps_repos_enabled' ;;
		enable-repo|er)
			_arguments $global '*:repository:_slxbps_repos_disabled' ;;
		remove-repo|rr)
			_arguments $global '*:repository:_slxbps_repos' ;;
		remove-key|rk)
			_arguments $global '1:fingerprint:_slxbps_keys' ;;
		index|ix)
			_arguments $global \
				'--remove-obsolete[remove the files of versions the index does not name]' \
				'--sign-key[sign with this private RSA key]:key:_files' \
				'--signed-by[who signs, as the repository is to say]:name:' \
				'--compression[compress the index with this format]:format:(none gzip bzip2 lz4 xz zstd)' \
				'1:directory:_files -/' ;;
		repo-priority|rp)
			_arguments $global '1:repository:_slxbps_repos' '2:priority:' ;;
		history|hs)
			_arguments $global \
				'(-l --last)'{-l,--last}'[list only the last N operations, or changes with --package]:count:' \
				'*'{-p,--package}'[list the operations that changed this package]:package:_slxbps_installed' \
				'--long[show each operation with the packages it changed]' \
				'*--type[list only these operations]:operation:(install upgrade remove autoremove remove-orphans downgrade import hold unhold external snapshot takeback revert update-repo)' \
				'--after[list only those from this day on]:date (YYYY-MM-DD):' \
				'--before[list only those before this day]:date (YYYY-MM-DD):' \
				'(-s --snapshot)'{-s,--snapshot}'[record the present state as an operation]' \
				'(-t --takeback)'{-t,--takeback}'[go back to the state after an operation]:operation:_slxbps_operations' \
				'(-u --undo)'{-u,--undo}'[go back to the state before the last change]' \
				'--revert[take back what an operation did, and keep what was done since]:operation:_slxbps_operations' \
				'(-k --keep)'{-k,--keep}'[remove all but the newest operations from the record]:number:' \
				'--since[show what changed between the state after an operation and now]:operation:_slxbps_operations' \
				'--unverified[with --takeback, --undo or --revert, accept cached packages that have no valid signature]' \
				'--repack[with --takeback, --undo or --revert, keep a package file of each version that goes]' \
				'--no-repack[do not repack, though the settings say to]' \
				'--ignore-safety[with --takeback, --undo or --revert, remove even what the system needs to work]' \
				'1:operation:_slxbps_operations' ;;
		update-repo|ur)
			_arguments $global \
				'(-f --force)'{-f,--force}'[fetch every index again, changed or not]' \
				'*:repository:_slxbps_repos' ;;
		merge-conf|mc)
			_arguments $global \
				'(-k --keep -u --use-new)'{-k,--keep}'[keep your files, remove their new versions]' \
				'(-k --keep -u --use-new)'{-u,--use-new}'[use the new versions, keeping yours as .old]' \
				'*:configuration file:_slxbps_pending_conf' ;;
		configure-pending|cp)
			_arguments $global \
				'(-f --force)'{-f,--force}'[configure every package again]' \
				'(-x --deps)'{-x,--deps}'[with packages named, their dependencies too]' \
				'*'{-i,--ignore}'[with none named, leave this package out]:package:_slxbps_installed' \
				'*:package:_slxbps_installed' ;;
		rebuild-db|rdb)
			_arguments $global \
				'(-f --force)'{-f,--force}'[put the copy back though the files of some packages disagree with it]' ;;
		delete-cache|dc)
			_arguments $global \
				'(-a --all)'{-a,--all}'[also remove the packages the history could go back with]' \
				'(-U --uninstalled)'{-U,--uninstalled}'[also remove what a repository has and is not installed]' \
				'--keep-newest=[spare the newest versions of each package]:number of versions:' ;;
		depends|deps)
			_arguments $global \
				'--graph[write the whole tree as a Graphviz graph]' \
				'(-a --available)'{-a,--available}'[ask the repositories, installed or not]' \
				'--full[follow the dependencies all the way down]' \
				'(-t --tree)'{-t,--tree}'[draw the whole tree, each package under what needs it]' \
				'1:package:_slxbps_installed' ;;
		rdepends|rdeps)
			_arguments $global \
				'(-a --available)'{-a,--available}'[ask the repositories, installed or not]' \
				'(-t --tree)'{-t,--tree}'[draw the whole tree of what depends on it]' \
				'1:package:_slxbps_installed' ;;
		graph)
			_arguments $global \
				'(-a --available)'{-a,--available}'[ask the repositories, installed or not]' \
				'--reverse[what depends on the packages]' \
				'(-o --output)'{-o,--output}'[write the graph to this file]:file:_files' \
				'*:package:_slxbps_installed' ;;
		files|fl)
			_arguments $global \
				'(-a --available)'{-a,--available}'[ask the repositories, installed or not]' \
				'(-s --size -l --long)'{-s,--size}'[the files with their sizes, the largest first]' \
				'(-l --long -s --size)'{-l,--long}'[the files and links with type, size, SHA256 and target]' \
				'--sort-by[the order of --long]:order:(path size type)' \
				'1:package:_slxbps_installed' ;;
		show-file|cat)
			_arguments $global \
				'(-a --available)'{-a,--available}'[ask the repositories, installed or not]' \
				'1:package:_slxbps_installed' '2:file in the package:' ;;
		mark)
			_arguments $global \
				'1:kind:(auto manual)' '*:package:_slxbps_installed' ;;
		alternatives|alt)
			_arguments $global \
				'(-s --set)'{-s,--set}'[make this package the current alternative]:package:_slxbps_installed' \
				'(-g --group)'{-g,--group}'[with --set: only in this group]:group:' \
				'--package[list the alternatives of this installed package]:package:_slxbps_installed' \
				'(-a --available)'{-a,--available}'[list the packages of the repositories that have alternatives]' \
				'1:group:' ;;
		help|\?)
			_describe -t commands 'slxbps command' commands ;;
		*)
			_arguments $global ;;
		esac ;;
	esac
}

_slxbps "$@"
