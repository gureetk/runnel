// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package main

import (
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	tm "github.com/gureetk/runnel/internal/testmedia"
)

// TestMemoryAtRest runs the server as a process on a library of 316 films,
// waits until every file is probed and then 20 seconds more, and fails when
// it holds more than 40 MiB. The goal is under 30 MB on a real library
// (docs/02-architecture.md, section 8); the limit here is above it, since it
// is meant to catch a change that costs megabytes on any machine, not to
// hold the figure. It takes about half a minute, so it runs only where
// RUNNEL_TEST_MEMORY is set, as CI sets it.
func TestMemoryAtRest(t *testing.T) {
	if os.Getenv("RUNNEL_TEST_MEMORY") == "" {
		t.Skip("set RUNNEL_TEST_MEMORY to measure the server's memory at rest")
	}
	const films, limitMiB = 316, 40.0
	tm.Tools(t)
	bin := builtBinary(t)

	// One small film, copied with a few bytes of its own at the end of each
	// copy, which ffprobe passes over, so that no two are the same file.
	lib := t.TempDir()
	first := filepath.Join(t.TempDir(), "film.mkv")
	tm.Make(t, first, tm.Join(tm.Video("1"), []string{"-c:v", "libx264"})...)
	data, err := os.ReadFile(first)
	if err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour) // or the scan takes a file as still being written
	for i := range films {
		name := fmt.Sprintf("Film %03d (2001)", i)
		path := filepath.Join(lib, name, name+".mkv")
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, fmt.Appendf(data, "%03d", i), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}

	// On every address, so that the server also answers on the local network,
	// as it does where it is installed.
	ln, err := net.Listen("tcp", "0.0.0.0:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	ln.Close()
	// GOMEMLIMIT as the service sets it (deploy/runnel.service).
	env := append(os.Environ(), "RUNNEL_LISTEN="+addr, "RUNNEL_DATA="+filepath.Join(t.TempDir(), "data"),
		"RUNNEL_NAME=Memory", "RUNNEL_LOG=info", "GOMEMLIMIT=64MiB")

	logs := &logBuffer{}
	serve := exec.Command(bin, "serve")
	serve.Env = env
	serve.Stdout, serve.Stderr = logs, logs
	if err := serve.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		serve.Process.Kill()
		serve.Wait()
	})
	(&running{logs: logs}).waitFor(t, `msg=listening addr=`+regexp.QuoteMeta(addr))
	add := exec.Command(bin, "library", "add", "--name", "Films", "--kind", "movies", "--root", lib)
	add.Env = env
	if out, err := add.CombinedOutput(); err != nil {
		t.Fatalf("library add: %v\n%s", err, out)
	}

	done := regexp.MustCompile(`msg="probing done" probed=(\d+)`)
	for deadline := time.Now().Add(5 * time.Minute); ; time.Sleep(200 * time.Millisecond) {
		probed := 0
		for _, m := range done.FindAllStringSubmatch(logs.String(), -1) {
			n, _ := strconv.Atoi(m[1])
			probed += n
		}
		if probed >= films {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("%d of %d films probed:\n%s", probed, films, logs.String())
		}
	}
	time.Sleep(20 * time.Second)

	status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", serve.Process.Pid))
	if err != nil {
		t.Fatal(err)
	}
	_, after, found := strings.Cut(string(status), "VmRSS:")
	fields := strings.Fields(after)
	if !found || len(fields) == 0 {
		t.Fatalf("no VmRSS in:\n%s", status)
	}
	kib, err := strconv.Atoi(fields[0])
	if err != nil {
		t.Fatal(err)
	}
	mib := float64(kib) / 1024
	t.Logf("%.1f MiB resident at rest, with %d films probed", mib, films)
	if mib > limitMiB {
		t.Errorf("%.1f MiB resident at rest, over %.0f", mib, limitMiB)
	}
}
