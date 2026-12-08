package main

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// A signal sent to slxbps while a tool runs does not end slxbps: it
// waits for the tool, so that what the tool did can be recorded and
// cleaned up after. The tool gets the signal.
func TestSignalWhileAToolRuns(t *testing.T) {
	dir := t.TempDir()
	got := filepath.Join(dir, "got")
	done := filepath.Join(dir, "done")
	script := "#!/bin/sh\ntrap 'echo term >" + got + "' TERM\n: >" + filepath.Join(dir, "started") + "\n" +
		"i=0; while [ $i -lt 100 ] && ! [ -s " + got + " ]; do sleep 0.05; i=$((i+1)); done\n: >" + done + "\nexit 7\n"
	if err := os.WriteFile(filepath.Join(dir, "xbps-install"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SLXBPS_TOOLS", dir)
	go func() {
		for i := 0; i < 200; i++ {
			if _, err := os.Stat(filepath.Join(dir, "started")); err == nil {
				break
			}
			time.Sleep(10 * time.Millisecond)
		}
		syscall.Kill(os.Getpid(), syscall.SIGTERM)
	}()
	rv := runTool("xbps-install", nil, nil)
	if rv != 7 {
		t.Errorf("status %d", rv)
	}
	if _, err := os.Stat(done); err != nil {
		t.Error("the tool was not waited for")
	}
	if data, _ := os.ReadFile(got); string(data) != "term\n" {
		t.Errorf("the tool did not get the signal: %q", data)
	}
}

func TestToolNotFound(t *testing.T) {
	t.Setenv("SLXBPS_TOOLS", t.TempDir())
	if rv := runTool("xbps-install", nil, nil); rv != 126 && rv != 127 {
		t.Errorf("status %d", rv)
	}
}
