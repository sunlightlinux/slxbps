package main

import (
	"strings"

	"github.com/sunlightlinux/slxbps/pkg/plist"
	"github.com/sunlightlinux/slxbps/pkg/xbps"
)

// jsonConfig is the configuration as XBPS ends up with it: the files
// of the two xbps.d directories and what they include, the later
// over the earlier, and the command line over both.
type jsonConfig struct {
	Rootdir            string   `json:"rootdir"`
	Confdir            string   `json:"confdir"`
	Sysconfdir         string   `json:"sysconfdir"`
	Cachedir           string   `json:"cachedir"`
	Metadir            string   `json:"metadir"`
	Architecture       string   `json:"architecture"`
	NativeArchitecture string   `json:"native_architecture"`
	Syslog             bool     `json:"syslog"`
	Bestmatching       bool     `json:"bestmatching"`
	Keepconf           bool     `json:"keepconf"`
	Repositories       []string `json:"repositories"`
	Ignorepkg          []string `json:"ignorepkg"`
	Noextract          []string `json:"noextract"`
	Preserve           []string `json:"preserve"`
}

// strs is the strings of an array of the handle, which is nil when
// the configuration has none.
func strs(a *plist.Array) []string {
	list := []string{}
	if a == nil {
		return list
	}
	for i := 0; i < a.Len(); i++ {
		if s, ok := a.GetString(i); ok {
			list = append(list, s)
		}
	}
	return list
}

func init() {
	register(&command{
		name: "config", alias: "cfg", group: "Maintenance",
		summary: "Show the configuration XBPS works with",
		long: "Shows what the files of xbps.d come to, with the options of this command\n" +
			"line over them: the directories, the architecture, the switches (syslog,\n" +
			"bestmatching, keepconf), the repositories in the order they are asked,\n" +
			"and the lists of ignorepkg, noextract and preserve. The tools read those\n" +
			"files each time and have no way to show the outcome; a line that is\n" +
			"overridden by a later file, or a key that is misspelt, shows here as what\n" +
			"it did not change. See xbps.d(5) for what each means.",
		json: true, reads: true,
		run: func(e *env, _ []string) int {
			h, err := e.handle()
			if err != nil {
				e.errorf("%v", err)
				return exitFailure
			}
			c := jsonConfig{
				Rootdir: h.Rootdir, Confdir: h.Confdir, Sysconfdir: h.Sysconfdir, Cachedir: h.Cachedir, Metadir: h.Metadir,
				Architecture: h.Arch(), NativeArchitecture: h.NativeArch,
				Syslog:       h.Flags&xbps.FlagDisableSyslog == 0,
				Bestmatching: h.Flags&xbps.FlagBestmatch != 0,
				Keepconf:     h.Flags&xbps.FlagKeepConfig != 0,
				Repositories: []string{},
				Ignorepkg:    strs(h.IgnoredPkgs), Noextract: strs(h.Noextract), Preserve: strs(h.PreservedFiles),
			}
			for _, r := range h.Repositories {
				c.Repositories = append(c.Repositories, redactURL(r))
			}
			if e.opts.has("json") {
				return e.jsonOut(c)
			}
			yn := map[bool]string{true: "yes", false: "no"}
			arch := c.Architecture
			if c.NativeArchitecture != c.Architecture {
				arch += " (this machine is " + c.NativeArchitecture + ")"
			}
			e.printf("Root directory:    %s\n", c.Rootdir)
			e.printf("Configuration:     %s, after %s\n", c.Confdir, c.Sysconfdir)
			e.printf("Package database:  %s\n", c.Metadir)
			e.printf("Cache:             %s\n", c.Cachedir)
			e.printf("Architecture:      %s\n", arch)
			e.printf("syslog:            %s\n", yn[c.Syslog])
			e.printf("bestmatching:      %s\n", yn[c.Bestmatching])
			e.printf("keepconf:          %s\n", yn[c.Keepconf])
			list := func(label string, items []string) {
				if len(items) == 0 {
					e.printf("%-18s none\n", label)
					return
				}
				e.printf("%-18s %s\n", label, strings.Join(items, "\n"+strings.Repeat(" ", 19)))
			}
			list("repository:", c.Repositories)
			list("ignorepkg:", c.Ignorepkg)
			list("noextract:", c.Noextract)
			list("preserve:", c.Preserve)
			return exitOK
		},
	})
}
