// SPDX-License-Identifier: GPL-3.0-or-later

package play

import (
	"os"
	"os/exec"
	"testing"
)

// TestThePackageBuildsOffLinux: what reads the machine from /proc is
// Linux's alone, and elsewhere reads nothing (machine_other.go), so the
// package and its tests type-check for other systems, as on main. Only a
// type check: a whole build there needs a C cross-compiler for SQLite.
func TestThePackageBuildsOffLinux(t *testing.T) {
	if testing.Short() {
		t.Skip("runs the go tool")
	}
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("no go tool on PATH")
	}
	for _, target := range [][2]string{{"darwin", "arm64"}, {"freebsd", "amd64"}} {
		cmd := exec.Command("go", "vet", ".")
		cmd.Env = append(os.Environ(), "GOOS="+target[0], "GOARCH="+target[1], "CGO_ENABLED=0")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Errorf("go vet for %s/%s: %v\n%s", target[0], target[1], err, out)
		}
	}
}
