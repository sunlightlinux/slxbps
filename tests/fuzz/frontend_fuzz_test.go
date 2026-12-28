package fuzz

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/sunlightlinux/slxbps/internal/history"
	"github.com/sunlightlinux/slxbps/internal/repoconf"
	"github.com/sunlightlinux/slxbps/internal/reponews"
	"github.com/sunlightlinux/slxbps/internal/settings"
)

// What the slxbps command reads of its own: configuration files that
// an administrator or a package wrote, and the record of operations,
// which may be damaged. Whatever is in them, nothing panics; the
// system directory is never written to; and disabling a repository
// and enabling it again leaves the repositories as they were.
func FuzzRepoConf(f *testing.F) {
	f.Add([]byte("repository=https://example.org/current\n"), []byte("repository=/srv/repo\n"))
	f.Add([]byte("# a comment\n#repository=https://a/b\nrepository=https://c/d\nrepository=https://c/d\n"), []byte(""))
	f.Add([]byte("repository = https://x\ncachedir=/tmp\ninclude=/etc/other.conf\n"), []byte("#repository=https://x\n"))
	f.Add([]byte("repository=\n\n\x00repository=a\r\n"), []byte("repository=https://example.org/current"))
	f.Fuzz(func(t *testing.T, conf, sys []byte) {
		dir := t.TempDir()
		c := repoconf.Conf{Confdir: filepath.Join(dir, "etc"), Sysconfdir: filepath.Join(dir, "sys")}
		os.MkdirAll(c.Confdir, 0o755)
		os.MkdirAll(c.Sysconfdir, 0o755)
		os.WriteFile(filepath.Join(c.Confdir, "50-repository-mine.conf"), conf, 0o644)
		sysFile := filepath.Join(c.Sysconfdir, "00-repository-main.conf")
		os.WriteFile(sysFile, sys, 0o644)

		urls := func() []string {
			repos, err := c.List()
			if err != nil {
				return nil
			}
			var l []string
			for _, r := range repos {
				state := " on"
				if r.Disabled {
					state = " off"
				}
				l = append(l, r.URL+state)
				// A name that List gives is one Find takes, and finds
				// that line by.
				if got, err := c.Find(r.Name); err != nil || got.URL != r.URL || got.File != r.File {
					t.Fatalf("List names %q (%s), and Find gives %v, %v", r.Name, r.URL, got, err)
				}
			}
			sort.Strings(l)
			return l
		}
		before := urls()
		repos, err := c.List()
		if err != nil {
			return
		}
		for _, r := range repos {
			if _, err := c.SetEnabled(r.Disabled, r.Name); err != nil {
				continue
			}
			if _, err := c.SetEnabled(!r.Disabled, r.Name); err != nil {
				// It may be refused on the way back, another enabled
				// line having the URL; then nothing more is claimed.
				return
			}
			after := urls()
			if len(after) != len(before) {
				t.Fatalf("toggling %q twice: %q became %q", r.Name, before, after)
			}
			for i := range after {
				if after[i] != before[i] {
					t.Fatalf("toggling %q twice: %q became %q", r.Name, before, after)
				}
			}
		}
		if now, err := os.ReadFile(sysFile); err != nil || string(now) != string(sys) {
			t.Fatalf("the system file was changed: %q, %v", now, err)
		}
	})
}

// An entry of the record that cannot be read is an error, not a
// panic; one that can be read comes back equal when it is written
// again, and going from its state to its state is no change.
func FuzzHistoryEntry(f *testing.F) {
	f.Add([]byte(historySeed))
	f.Add([]byte(`<plist><dict><key>packages</key><array/></dict></plist>`))
	f.Add([]byte(`<plist><dict/></plist>`))
	f.Fuzz(func(t *testing.T, in []byte) {
		root := t.TempDir()
		st := history.Open(root)
		os.MkdirAll(st.Dir, 0o755)
		os.WriteFile(filepath.Join(st.Dir, "00000001.plist"), in, 0o644)
		st.IDs()
		st.Last()
		en, err := st.Load(1)
		if err != nil {
			return
		}
		if !history.Diff(en.State, en.State).Empty() || !history.MakePlan(en.State, en.State).Empty() {
			t.Fatalf("a state differs from itself: %v", en.State)
		}
		again := &history.Entry{Date: time.Now(), Type: en.Type, Command: en.Command, Status: en.Status, State: en.State}
		if err := st.Add(again); err != nil {
			t.Fatalf("an entry that was read cannot be written: %v", err)
		}
		back, err := st.Load(again.ID)
		if err != nil || !back.State.Equal(en.State) || back.Type != en.Type {
			t.Fatalf("written and read again it is not the same: %v\n%v\n%v", err, en, back)
		}
	})
}

// historySeed is an entry as the record writes it.
const historySeed = `<plist version="1.0"><dict><key>command</key><array><string>install</string><string>a</string></array>` +
	`<key>date</key><string>2026-12-08T10:00:00Z</string><key>format</key><integer>1</integer><key>id</key><integer>1</integer>` +
	`<key>packages</key><dict><key>a</key><dict><key>automatic-install</key><true/><key>hold</key><true/>` +
	`<key>pkgver</key><string>a-1.0_1</string><key>state</key><string>installed</string></dict>` +
	`<key>b</key><dict><key>pkgver</key><string>b-2_1</string><key>repolock</key><true/><key>state</key><string>unpacked</string></dict></dict>` +
	`<key>status</key><integer>2</integer><key>type</key><string>install</string></dict></plist>`

// The seed must get past the reader, or FuzzHistoryEntry starts from
// nothing that reaches its checks.
func TestHistorySeedIsAnEntry(t *testing.T) {
	st := history.Open(t.TempDir())
	os.MkdirAll(st.Dir, 0o755)
	os.WriteFile(filepath.Join(st.Dir, "00000001.plist"), []byte(historySeed), 0o644)
	en, err := st.Load(1)
	if err != nil || len(en.State) != 2 || en.Type != "install" || en.Status != 2 || !en.State["a"].Hold {
		t.Fatalf("%v, %v", en, err)
	}
}

// The settings file of the slxbps command: whatever is in it, the
// parser does not panic; an error hands out no settings; what is
// read is within bounds; and writing out what was read and reading
// that gives the same.
func FuzzSettings(f *testing.F) {
	f.Add("repack=true\n")
	f.Add("# keep\nrepack = false\r\nhistory-keep=50\n")
	f.Add("history-keep=+5\n")
	f.Add("exclude=linux* [a-c]?\t#x\nexclude = [\n")
	f.Add("download-retries=3\nbandwidth-limit=500\nexclude=a b\n")
	f.Add("repack\n=\x00\nhistory-keep=99999999999999999999")
	f.Fuzz(func(t *testing.T, text string) {
		s, err := settings.Parse(text)
		if err != nil {
			if !reflect.DeepEqual(s, settings.Settings{}) {
				t.Fatalf("settings %+v with the error %v", s, err)
			}
			return
		}
		if s.HistoryKeep < 0 || s.HistoryKeep > settings.MaxHistoryKeep {
			t.Fatalf("history-keep %d", s.HistoryKeep)
		}
		out := "repack=" + strconv.FormatBool(s.Repack) + "\n"
		if s.HistoryKeep > 0 {
			out += "history-keep=" + strconv.Itoa(s.HistoryKeep) + "\n"
		}
		out += "download-retries=" + strconv.Itoa(s.DownloadRetries) + "\nbandwidth-limit=" + strconv.Itoa(s.BandwidthLimit) + "\n"
		out += "exclude=" + strings.Join(s.Exclude, " ") + "\n"
		if again, err := settings.Parse(out); err != nil || !reflect.DeepEqual(again, s) {
			t.Fatalf("%q read back as %+v, %v; it was %+v", out, again, err, s)
		}
	})
}

// What list-newest keeps: the two files are read back at every look,
// by root, and may be damaged or put there by somebody else. Whatever
// is in them nothing panics, a look ends, the next finds nothing new
// in a repository that did not change, and a change is written down
// and read back, or said and not written over news that cannot be
// read.
func FuzzRepoNews(f *testing.F) {
	f.Add([]byte(`{"format":1,"repositories":{"/r":{"stamp":"1","seen":"2026-12-08T10:00:00Z","packages":{"a":"a-1_1"}}}}`),
		[]byte(`{"time":"2026-12-08T10:00:00Z","repository":"/r","name":"a","pkgver":"a-1_1","old":""}`+"\n"))
	f.Add([]byte(`{"format":1,"repositories":{"/r":null}}`), []byte("\n\n{}\n"))
	f.Add([]byte(`{"format":1,"repositories":{"/r":{"packages":null}}}`), []byte("not json"))
	f.Add([]byte(`[]`), []byte(`{"time":"x"}`))
	f.Add([]byte(""), []byte(""))
	f.Fuzz(func(t *testing.T, state, news []byte) {
		dir := t.TempDir()
		os.MkdirAll(filepath.Join(dir, filepath.Dir(reponews.StatePath)), 0o755)
		os.WriteFile(filepath.Join(dir, reponews.StatePath), state, 0o644)
		os.WriteFile(filepath.Join(dir, reponews.NewsPath), news, 0o644)
		reponews.News(dir)
		repos := []reponews.Repo{{URL: "/r", Stamp: "2", Load: func() (map[string]string, error) {
			return map[string]string{"a": "a-2_1", "b": "b-1_1"}, nil
		}}}
		now := time.Date(2026, 12, 8, 12, 0, 0, 0, time.UTC)
		if _, err := reponews.Update(dir, repos, now, true); err != nil {
			t.Fatalf("a look: %v", err)
		}
		if c, err := reponews.Update(dir, repos, now.Add(time.Minute), true); err != nil || len(c) != 0 {
			t.Fatalf("the next look: %d new, %v", len(c), err)
		}
		// A change is found, written down and read back; where the
		// news cannot be read it is found and said, and they are left
		// as they are.
		was, _ := os.ReadFile(filepath.Join(dir, reponews.NewsPath))
		_, damaged := reponews.News(dir)
		repos[0].Stamp = "3"
		repos[0].Load = func() (map[string]string, error) { return map[string]string{"a": "a-3_1", "b": "b-1_1"}, nil }
		c, err := reponews.Update(dir, repos, now.Add(time.Hour), true)
		if len(c) != 1 || c[0].Pkgver != "a-3_1" || c[0].Old != "a-2_1" {
			t.Fatalf("a change: %+v, %v", c, err)
		}
		if damaged != nil {
			if is, _ := os.ReadFile(filepath.Join(dir, reponews.NewsPath)); err == nil || string(is) != string(was) {
				t.Fatalf("damaged news: %v, written over: %v", err, string(is) != string(was))
			}
			return
		}
		got, err2 := reponews.News(dir)
		if err != nil || err2 != nil || len(got) == 0 || got[len(got)-1] != c[0] {
			t.Fatalf("the news it wrote: %+v, %v, %v", got, err, err2)
		}
	})
}
