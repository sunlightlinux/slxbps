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
	fuzzFunc = regexp.MustCompile(`^func Fuzz[A-Z0-9_]\w*\(`)
)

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
	// The steps of the slxbps command's suite: lines that run
	// something and check its exit status.
	var steps int
	lines("tests/frontend/inside.sh", func(l string) {
		if len(l) > 2 && l[0] == 't' && l[1] == ' ' && l[2] >= '0' && l[2] <= '9' {
			steps++
		}
	})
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
