# command-not-found.sh: when bash or zsh does not find a command, say
# which package has it, from the commands the repository indexes of
# XBPS list ("slxbps provides --hint"). Source it in ~/.bashrc or
# ~/.zshrc:
#
#	. /usr/share/slxbps/command-not-found.sh
#
# It asks the indexes as they were last fetched, and nothing else: no
# network, no root. When slxbps has nothing to say, the shell's own
# message is printed, and the status is 127 as without it.

command_not_found_handle() {
	# Not a path, and slxbps itself found: a missing slxbps would
	# come back here.
	case $1 in
	*/*) ;;
	*)
		if command -v slxbps >/dev/null 2>&1 &&
			slxbps --no-color provides --hint -- "$1" >&2 2>/dev/null; then
			return 127
		fi
		;;
	esac
	printf '%s: command not found\n' "$1" >&2
	return 127
}

# zsh calls it by another name, and says it its own way.
command_not_found_handler() {
	if command -v slxbps >/dev/null 2>&1 &&
		slxbps --no-color provides --hint -- "$1" >&2 2>/dev/null; then
		return 127
	fi
	printf 'zsh: command not found: %s\n' "$1" >&2
	return 127
}
