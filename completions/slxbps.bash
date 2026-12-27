# bash completion for slxbps(1).

_slxbps_installed() {
	xbps-query -l 2>/dev/null | sed 's/^.. \([^ ]*\)-.* .*/\1/'
}

# The numbers of the operations "slxbps history" lists.
_slxbps_operations() {
	slxbps history 2>/dev/null | awk 'NR > 1 && $1 ~ /^[0-9]+$/ { print $1 }'
}

# Names of the packages of the repositories that begin with $1, as
# upstream's completion has them; asked only once something is typed,
# the repositories having thousands.
_slxbps_available() {
	[[ -n $1 ]] || return
	xbps-query -Rs "$1*" 2>/dev/null | sed 's/^... \([^ ]*\)-.* .*/\1/' | sort -u
}

# Repository names from "slxbps list-repo": the second column; the
# third is the state, enabled or disabled.
_slxbps_repos() {
	slxbps list-repo 2>/dev/null | awk -v want="$1" \
		'NR > 1 && $2 != "" && (want == "" || $3 == want) { print $2 }'
}

# The configuration files with a new version waiting, from
# "slxbps --json merge-conf": its "file" lines.
_slxbps_pending_conf() {
	slxbps --json merge-conf 2>/dev/null | sed -n 's/^    "file": "\(.*\)",$/\1/p'
}

# Fingerprints of the accepted keys, from "slxbps list-keys".
_slxbps_keys() {
	slxbps list-keys 2>/dev/null | awk 'NR > 1 && $1 ~ /^[0-9a-f][0-9a-f]:/ && NF >= 5 { print $1 }'
}

_slxbps() {
	local cur prev cmd i w
	cur=${COMP_WORDS[COMP_CWORD]}
	prev=${COMP_WORDS[COMP_CWORD-1]}
	COMPREPLY=()

	local global_opts='-r --rootdir -C --config -c --cachedir -R --repository
		--ignore-conf-repos --memory-sync -y --yes -n --dry-run --no-history --retry -L --bandwidth-limit --no-color --json -v --verbose -d --debug
		-h --help -V --version'
	local commands='autoremove rmf fetch fc hold install it remove rm
		remove-orphans rmo unhold upgrade up blame bl info why
		list-available la list-installed li list-pending lp
		list-upgrades lu needs-restart nr provides pv search sr search-file sf add-repo ar
		disable-repo dr enable-repo er list-repo lr remove-repo rr
		list-keys lk remove-key rk list-newest ln index ix
		repo-priority rp update-repo ur history hs check
		configure-pending cp merge-conf mc delete-cache dc depends deps rdepends rdeps graph
		files fl show-file cat mark repolock repounlock alternatives alt
		status st config cfg rebuild-db rdb repack export import versions vs downgrade help ?'

	# The command is the first word that is not an option or the
	# argument of one.
	for ((i = 1; i < COMP_CWORD; i++)); do
		w=${COMP_WORDS[i]}
		case $w in
		-r|--rootdir|-C|--config|-c|--cachedir|-R|--repository|--retry|-L|--bandwidth-limit) ((i++)) ;;
		-*) ;;
		*) cmd=$w; break ;;
		esac
	done

	# Options that take a directory.
	case $prev in
	-r|--rootdir|-C|--config|-c|--cachedir)
		COMPREPLY=($(compgen -d -- "$cur"))
		return ;;
	--exclude-from)
		COMPREPLY=($(compgen -f -- "$cur"))
		return ;;
	-o|--output)
		if [[ $cmd == fetch || $cmd == fc ]]; then
			COMPREPLY=($(compgen -d -- "$cur"))
			return
		elif [[ $cmd == graph ]]; then
			COMPREPLY=($(compgen -f -- "$cur"))
			return
		fi ;;
	-p)
		if [[ $cmd == history || $cmd == hs ]]; then
			COMPREPLY=($(compgen -W '$(_slxbps_installed)' -- "$cur"))
		fi
		return ;;
	-t|--takeback|--since|--revert)
		# -t is --tree of depends and rdepends, which takes nothing.
		if [[ $cmd == history || $cmd == hs ]]; then
			COMPREPLY=($(compgen -W '$(_slxbps_operations)' -- "$cur"))
			return
		fi ;;
	-R|--repository|-L|--bandwidth-limit|--priority|--property|--last|-g|--group|--after|--before)
		return ;;
	-l)
		# --long of the others, a switch.
		case $cmd in history|hs|list-newest|ln) return ;; esac ;;
	--type)
		COMPREPLY=($(compgen -W 'install upgrade remove autoremove remove-orphans downgrade import hold unhold external snapshot takeback revert update-repo' -- "${cur##*,}"))
		return ;;
	--sort-by)
		COMPREPLY=($(compgen -W 'path size type' -- "$cur"))
		return ;;
	-k|--keep)
		# -k of merge-conf takes nothing.
		[[ $cmd == history || $cmd == hs ]] && return ;;
	--from)
		COMPREPLY=($(compgen -W '$(_slxbps_repos)' -- "$cur"))
		return ;;
	--retry)
		COMPREPLY=($(compgen -W '0 1 2 3 4 5 6 7 8 9 10' -- "$cur"))
		return ;;
	--only)
		[[ $cmd == check ]] && COMPREPLY=($(compgen -W 'files dependencies alternatives pkgdb' -- "${cur##*,}"))
		return ;;
	-x|--exclude)
		# -x is a switch of info and others.
		case $cmd in upgrade|up|list-upgrades|lu)
			COMPREPLY=($(compgen -W '$(_slxbps_installed)' -- "$cur"))
			return ;;
		esac ;;
	--package|--ignore)
		COMPREPLY=($(compgen -W '$(_slxbps_installed)' -- "$cur"))
		return ;;
	-i)
		if [[ $cmd == configure-pending || $cmd == cp ]]; then
			COMPREPLY=($(compgen -W '$(_slxbps_installed)' -- "$cur"))
			return
		fi ;;
	-s|--set)
		# -s is a switch of info and others.
		if [[ $cmd == alternatives || $cmd == alt ]]; then
			COMPREPLY=($(compgen -W '$(_slxbps_installed)' -- "$cur"))
			return
		fi ;;
	esac

	if [[ -z $cmd ]]; then
		if [[ $cur == -* ]]; then
			COMPREPLY=($(compgen -W "$global_opts" -- "$cur"))
		else
			COMPREPLY=($(compgen -W "$commands" -- "$cur"))
		fi
		return
	fi

	if [[ $cur == -* ]]; then
		local opts=
		case $cmd in
		autoremove|rmf|remove|rm) opts='-f --force -F --force-revdeps --purge --ignore-safety --repack --no-repack' ;;
		remove-orphans|rmo) opts='--purge --ignore-safety --repack --no-repack' ;;
		fetch|fc) opts='-o --output --no-deps --from' ;;
		import) opts='-S --sync' ;;
		downgrade) opts='--hold --unverified --repack --no-repack --ignore-safety' ;;
		install|it) opts='-S --sync -f --force -A --automatic --download-only --ignore-file-conflicts --unpack-only --staging --reproducible --repack --no-repack --ignore-safety' ;;
		upgrade|up) opts='--no-sync --from -x --exclude --exclude-from --download-only --ignore-file-conflicts --unpack-only --staging --reproducible --repack --no-repack --ignore-safety' ;;
		list-available|la) opts='-U --uninstalled -l --long' ;;
		blame|bl) opts='-a --available' ;;
		info) opts='-a --available -p --property -f --files -x --deps -X --revdeps -s --short --from' ;;
		list-installed|li) opts='-m --manual -a --automatic -H --hold -o --orphans --repolocked --from --unavailable -s --size --date --needed-by -l --long -i --install-info' ;;
		list-upgrades|lu) opts='-S --sync -l --long -i --install-info --from -x --exclude --exclude-from' ;;
		list-newest|ln) opts='-l --last --since --new' ;;
		search|sr) opts='--name --description -i --installed -e --regex -p --property --from' ;;
		provides|pv) opts='-i --installed --hint' ;;
		search-file|sf) opts='-a --available -e --regex -q --quiet' ;;
		add-repo|ar) opts='-p --priority -S --sync' ;;
		history|hs) opts='-l --last --long -s --snapshot -t --takeback -u --undo --revert -k --keep --since -p --package --type --after --before --unverified --repack --no-repack --ignore-safety' ;;
		update-repo|ur) opts='-f --force' ;;
		configure-pending|cp) opts='-f --force -x --deps -i --ignore' ;;
		merge-conf|mc) opts='-k --keep -u --use-new' ;;
		rebuild-db|rdb) opts='-f --force' ;;
		delete-cache|dc) opts='-a --all -U --uninstalled --keep-newest' ;;
		check) opts='--conf-files --reinstall --unverified --cache --only' ;;
		depends|deps) opts='-a --available --full -t --tree --graph' ;;
		rdepends|rdeps) opts='-a --available -t --tree' ;;
		graph) opts='-a --available --reverse -o --output' ;;
		files|fl) opts='-a --available -s --size -l --long --sort-by' ;;
		show-file|cat) opts='-a --available' ;;
		alternatives|alt) opts='-a --available -s --set -g --group --package' ;;
		esac
		COMPREPLY=($(compgen -W "$opts $global_opts" -- "$cur"))
		return
	fi

	# The operands before the word completed. The commands that count
	# them take no option with a value of its own.
	local nargs=0 a
	for a in "${COMP_WORDS[@]:i+1:COMP_CWORD-i-1}"; do
		[[ $a == -* ]] || ((nargs++))
	done

	case $cmd in
	install|it)
		# A package file, when what is typed looks like a path.
		if [[ $cur == */* || $cur == .* ]]; then
			COMPREPLY=($(compgen -f -X '!*.xbps' -- "$cur") $(compgen -d -S / -- "$cur"))
		else
			COMPREPLY=($(compgen -W '$(_slxbps_available "$cur")' -- "$cur"))
		fi ;;
	fetch|fc)
		COMPREPLY=($(compgen -W '$(_slxbps_available "$cur")' -- "$cur")) ;;
	history|hs)
		COMPREPLY=($(compgen -W '$(_slxbps_operations)' -- "$cur")) ;;
	versions|vs)
		(( nargs == 0 )) &&
			COMPREPLY=($(compgen -W '$(_slxbps_installed)' -- "$cur")) ;;
	downgrade)
		# The package, then one of its versions.
		local w pkg=
		for w in "${COMP_WORDS[@]:i+1:COMP_CWORD-i-1}"; do
			[[ $w == -* ]] || { pkg=$w; break; }
		done
		if [[ -z $pkg ]]; then
			COMPREPLY=($(compgen -W '$(_slxbps_installed)' -- "$cur"))
		else
			# Older than the one installed: the newer ones are refused.
			COMPREPLY=($(compgen -W '$(slxbps versions -- "$pkg" 2>/dev/null | awk "NR > 1 && older { print \$1 } \$2 ~ /^installed,?\$/ { older = 1 }")' -- "$cur"))
		fi ;;
	remove|rm|autoremove|rmf|hold|unhold|check|info|blame|bl|why|repack|graph)
		COMPREPLY=($(compgen -W '$(_slxbps_installed)' -- "$cur")) ;;
	depends|deps|rdepends|rdeps|files|fl|repolock|repounlock)
		(( nargs == 0 )) &&
			COMPREPLY=($(compgen -W '$(_slxbps_installed)' -- "$cur")) ;;
	show-file|cat)
		(( nargs == 0 )) &&
			COMPREPLY=($(compgen -W '$(_slxbps_installed)' -- "$cur")) ;;
	mark)
		if (( nargs == 0 )); then
			COMPREPLY=($(compgen -W 'auto manual' -- "$cur"))
		else
			COMPREPLY=($(compgen -W '$(_slxbps_installed)' -- "$cur"))
		fi ;;
	index|ix)
		case $prev in
		--sign-key) _filedir; return ;;
		--signed-by) return ;;
		--compression) COMPREPLY=($(compgen -W 'none gzip bzip2 lz4 xz zstd' -- "$cur")); return ;;
		esac
		if [[ $cur == -* ]]; then
			COMPREPLY=($(compgen -W '--remove-obsolete --sign-key --signed-by --compression' -- "$cur"))
		else
			_filedir -d
		fi ;;
	import)
		[[ $cur == -* ]] || _filedir ;;
	merge-conf|mc)
		COMPREPLY=($(compgen -W '$(_slxbps_pending_conf)' -- "$cur")) ;;
	remove-key|rk)
		COMPREPLY=($(compgen -W '$(_slxbps_keys)' -- "$cur")) ;;
	remove-repo|rr|repo-priority|rp)
		COMPREPLY=($(compgen -W '$(_slxbps_repos)' -- "$cur")) ;;
	update-repo|ur|list-newest|ln|list-available|la)
		COMPREPLY=($(compgen -W '$(_slxbps_repos)' -- "$cur")) ;;
	enable-repo|er)
		COMPREPLY=($(compgen -W '$(_slxbps_repos disabled)' -- "$cur")) ;;
	disable-repo|dr)
		COMPREPLY=($(compgen -W '$(_slxbps_repos enabled)' -- "$cur")) ;;
	help|\?)
		COMPREPLY=($(compgen -W "$commands" -- "$cur")) ;;
	esac
}

complete -F _slxbps slxbps
