// ratio runs one command with the C tools and with the Go tools in
// turn, and compares what they take: the processor time and the peak of
// memory of the Go tool as multiples of the C tool's.
//
//	ratio [-n ROUNDS] [-times N] [-cpu MAX] [-rss MAX] [-status S] [-prep SH] NAME TOOL [ARG...]
//
// The least of ROUNDS counts, which is what the machine's other work
// disturbs least. The exit status is 1 when a ratio is above its limit
// or the tool does not end as it should.
package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

// A difference below these is not looked at: a ratio of two small
// numbers says little, and the memory of a process counts from that of
// the one that started it.
const (
	cpuFloor = 5 * time.Millisecond
	rssFloor = 8 << 10 // KiB
)

type usage struct {
	cpu time.Duration
	rss int64 // KiB
}

func run(times, status int, path string, args []string) (u usage, err error) {
	for range times {
		cmd := exec.Command(path, args...)
		err := cmd.Run()
		if cmd.ProcessState == nil {
			return u, err
		}
		if got := cmd.ProcessState.ExitCode(); got != status {
			return u, fmt.Errorf("%s ends with %d, want %d", path, got, status)
		}
		ru := cmd.ProcessState.SysUsage().(*syscall.Rusage)
		u.cpu += cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
		u.rss = max(u.rss, int64(ru.Maxrss))
	}
	return u, nil
}

func main() {
	rounds := flag.Int("n", 7, "rounds")
	times := flag.Int("times", 1, "runs in a round, their times added up")
	cpuMax := flag.Float64("cpu", 1.5, "most processor time, as a multiple of C's")
	rssMax := flag.Float64("rss", 2, "most memory, as a multiple of C's")
	status := flag.Int("status", 0, "exit status both have to end with")
	prep := flag.String("prep", "", "shell command before each run")
	flag.Parse()
	if flag.NArg() < 2 {
		flag.Usage()
		os.Exit(2)
	}
	name, tool, args := flag.Arg(0), flag.Arg(1), flag.Args()[2:]
	var best [2]usage
	for i := range *rounds {
		for j, dir := range []string{"/ref/", "/slx/"} {
			if *prep != "" {
				if msg, err := exec.Command("sh", "-c", *prep).CombinedOutput(); err != nil {
					fmt.Printf("FAIL  %s: %s: %v\n%s", name, *prep, err, msg)
					os.Exit(1)
				}
			}
			u, err := run(*times, *status, dir+tool, args)
			if err != nil {
				fmt.Printf("FAIL  %s: %v\n", name, err)
				os.Exit(1)
			}
			if i == 0 {
				best[j] = u
			}
			best[j].cpu = min(best[j].cpu, u.cpu)
			best[j].rss = min(best[j].rss, u.rss)
		}
	}
	c, g := best[0], best[1]
	cpu := float64(g.cpu) / float64(max(c.cpu, 1))
	rss := float64(g.rss) / float64(max(c.rss, 1))
	verdict := "ok   "
	if cpu > *cpuMax && g.cpu-c.cpu > cpuFloor || rss > *rssMax && g.rss-c.rss > rssFloor {
		verdict = "FAIL "
	}
	ms := func(d time.Duration) float64 { return float64(d) / float64(time.Millisecond) }
	mib := func(k int64) float64 { return float64(k) / 1024 }
	fmt.Printf("%s %-22s cpu %8.1f %8.1f ms %5.2f (%.4g)   rss %6.1f %6.1f MiB %5.2f (%.4g)\n", verdict, name,
		ms(c.cpu), ms(g.cpu), cpu, *cpuMax, mib(c.rss), mib(g.rss), rss, *rssMax)
	if verdict == "FAIL " {
		os.Exit(1)
	}
}
