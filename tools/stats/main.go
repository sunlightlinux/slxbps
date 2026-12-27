// stats prints the counts the documentation quotes, from the tree
// itself: run it from the repository root before writing a number into
// README.md or CONTRIBUTING.md.
//
//	go run ./tools/stats
package main

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	testFunc = regexp.MustCompile(`^func Test[A-Z0-9_]\w*\(`)
	testMain = regexp.MustCompile(`^func TestMain\(\w+ \*testing\.M\)`)
	fuzzFunc = regexp.MustCompile(`^func Fuzz[A-Z0-9_]\w*\(`)

	// A step is a call of t, first on its line or after another command.
	stepCall = regexp.MustCompile(`(?:^|;\s+)t [0-9]+ `)
	forLoop  = regexp.MustCompile(`^for \w+ in (.*); *do$`)
	condLoop = regexp.MustCompile(`^(?:while|until) .*; *do$`)
	loopEnd  = regexp.MustCompile(`^done\b`)
	heredoc  = regexp.MustCompile(`<<-?\s*['"]?(\w+)['"]?$`)
	word     = regexp.MustCompile(`"[^"]*"|'[^']*'|\S+`)
)

// countSteps is the number of times a shell script calls t: a call in a
// "for" loop over words counts once for each word. A call whose number
// of runs cannot be read off the script is an error.
func countSteps(script []string) (int, error) {
	var steps int
	var loops []int // runs of each loop that is open; 0 if unknown
	end := ""       // of the here-document being skipped
	for i, l := range script {
		l = strings.TrimSpace(l)
		if end != "" {
			if l == end {
				end = ""
			}
			continue
		}
		if strings.HasPrefix(l, "#") {
			continue
		}
		if m := heredoc.FindStringSubmatch(l); m != nil {
			end = m[1]
		}
		if m := forLoop.FindStringSubmatch(l); m != nil {
			runs := len(word.FindAllString(m[1], -1))
			if strings.ContainsAny(m[1], "$*?`") {
				runs = 0
			}
			loops = append(loops, runs)
			continue
		}
		if condLoop.MatchString(l) {
			loops = append(loops, 0)
			continue
		}
		if loopEnd.MatchString(l) && len(loops) > 0 {
			loops = loops[:len(loops)-1]
			continue
		}
		n := len(stepCall.FindAllString(l, -1))
		if n == 0 {
			continue
		}
		for _, runs := range loops {
			if runs == 0 {
				return 0, fmt.Errorf("line %d: a step in a loop whose runs cannot be counted", i+1)
			}
			n *= runs
		}
		steps += n
	}
	return steps, nil
}

func dirs(root string) int {
	ents, _ := os.ReadDir(root)
	n := 0
	for _, e := range ents {
		if e.IsDir() {
			n++
		}
	}
	return n
}

func lines(path string, f func(string)) {
	fh, err := os.Open(path)
	if err != nil {
		return
	}
	defer fh.Close()
	sc := bufio.NewScanner(fh)
	sc.Buffer(make([]byte, 1<<20), 1<<20)
	for sc.Scan() {
		f(sc.Text())
	}
}

func main() {
	if _, err := os.Stat("go.mod"); err != nil {
		fmt.Fprintln(os.Stderr, "stats: run from the repository root")
		os.Exit(1)
	}
	var tests, fuzz, testFiles int
	filepath.WalkDir(".", func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, "_test.go") {
			return nil
		}
		testFiles++
		lines(path, func(l string) {
			switch {
			case testMain.MatchString(l): // runs the tests, is none
			case testFunc.MatchString(l):
				tests++
			case fuzzFunc.MatchString(l):
				fuzz++
			}
		})
		return nil
	})
	var cases, divergences int
	files, _ := filepath.Glob("tests/container/cases/*.cases")
	for _, f := range files {
		lines(f, func(l string) {
			l = strings.TrimSpace(l)
			if l == "" || strings.HasPrefix(l, "#") {
				return
			}
			cases++
			if strings.HasPrefix(l, "! ") {
				divergences++
			}
		})
	}
	// The steps of the slxbps command's suite: what inside.sh counts
	// when it runs.
	var script []string
	lines("tests/frontend/inside.sh", func(l string) { script = append(script, l) })
	steps, err := countSteps(script)
	if err != nil {
		fmt.Fprintf(os.Stderr, "stats: tests/frontend/inside.sh: %v\n", err)
		os.Exit(1)
	}
	man, _ := filepath.Glob("doc/man/*.[0-9]")
	fmt.Printf("cmd/ directories:        %d\n", dirs("cmd"))
	fmt.Printf("pkg/ directories:        %d\n", dirs("pkg"))
	fmt.Printf("internal/ directories:   %d\n", dirs("internal"))
	fmt.Printf("test functions:          %d in %d files\n", tests, testFiles)
	fmt.Printf("fuzz targets:            %d\n", fuzz)
	fmt.Printf("container cases:         %d in %d files (%d documented divergences)\n", cases, len(files), divergences)
	fmt.Printf("front-end steps:         %d\n", steps)
	fmt.Printf("man pages:               %d\n", len(man))
}
