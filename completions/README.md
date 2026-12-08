# Shell completions

`xbps.bash` and `xbps.zsh` are upstream's (`data/xbps.bash`, `data/_xbps`),
unmodified: the tools take the same options, so the same completions
apply. They cover every xbps tool, including the ones slxbps has not
ported yet. Upstream ships no fish completion, and neither does slxbps
so far.

`slxbps.bash` and `slxbps.zsh` are slxbps's own: they complete the
`slxbps` command, its options, and the package and repository names it
takes. A test in `cmd/slxbps` keeps them in step with the command.

Install as `/usr/share/bash-completion/completions/xbps` and
`/usr/share/zsh/site-functions/_xbps`.

The `slxbps` completions go to `/usr/share/bash-completion/completions/slxbps`
and `/usr/share/zsh/site-functions/_slxbps`.
