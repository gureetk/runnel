// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"bytes"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

// TestAChildIsTheFirstToGo: a child has the highest oom_score_adj as soon
// as StartChild returns, and the process that started it keeps its own.
func TestAChildIsTheFirstToGo(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("oom_score_adj is Linux's")
	}
	score := func(pid int) string {
		t.Helper()
		b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/oom_score_adj")
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(b))
	}
	own := score(os.Getpid())
	cmd := exec.Command("sleep", "60")
	if err := StartChild(cmd); err != nil {
		t.Skip("no sleep to run: ", err)
	}
	defer cmd.Wait()
	defer cmd.Process.Kill()
	if got := score(cmd.Process.Pid); got != "1000" {
		t.Errorf("the child's oom_score_adj is %s, want 1000", got)
	}
	if got := score(os.Getpid()); got != own {
		t.Errorf("this process's went from %s to %s", own, got)
	}
}

// TestRunChild: RunChild ends as the program does.
func TestRunChild(t *testing.T) {
	var out bytes.Buffer
	cmd := exec.Command("sh", "-c", "echo made; exit 3")
	cmd.Stdout = &out
	err := RunChild(cmd)
	if exit, ok := err.(*exec.ExitError); !ok || exit.ExitCode() != 3 || out.String() != "made\n" {
		t.Errorf("%v, and %q", err, out.String())
	}
	if err := RunChild(exec.Command("/nowhere/ffmpeg")); err == nil || Killed(err) {
		t.Errorf("a program that is not there: %v", err)
	}
	if Killed(err) || Killed(nil) {
		t.Error("a program that ended by itself counts as killed")
	}
	if err := RunChild(exec.Command("sh", "-c", "kill -9 $$")); !Killed(err) {
		t.Errorf("a program that was killed: %v", err)
	}
	if err := RunChild(exec.Command("sh", "-c", "kill -TERM $$")); err == nil || Killed(err) {
		t.Errorf("a program that was asked to end: %v", err)
	}
}

// TestEveryChildIsStartedHere: no other code of the server starts a program
// by itself, which would leave the child as likely to go as the server is.
func TestEveryChildIsStartedHere(t *testing.T) {
	alone := regexp.MustCompile(`\bcmd\.(Start|Run|Output|CombinedOutput)\(\)|exec\.Command(Context)?\([^\n]*\)\.(Start|Run|Output|CombinedOutput)\(\)`)
	read := 0
	err := filepath.WalkDir("..", func(p string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() && (e.Name() == "testmedia" || e.Name() == "config") {
			return fs.SkipDir
		}
		if !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		read++
		if m := alone.Find(b); m != nil {
			t.Errorf("%s: %s, in place of config.StartChild or config.RunChild", p, m)
		}
		return nil
	})
	if err != nil || read < 50 {
		t.Fatalf("%d files read: %v", read, err)
	}
}
