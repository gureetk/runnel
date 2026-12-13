// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package scan

import (
	"os"
	"path/filepath"
	"testing"
)

// TestWatchARootThatIsALink: a root that is a link to a folder is watched
// as that folder.
func TestWatchARootThatIsALink(t *testing.T) {
	real := filepath.Join(t.TempDir(), "real")
	if err := os.MkdirAll(filepath.Join(real, "Paper Comets (2019)"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	e := newWatchEnvAt(t, link)
	os.WriteFile(filepath.Join(real, "Paper Comets (2019)", "Paper Comets (2019).mkv"), []byte("x"), 0o644)
	e.want("Paper Comets (2019)")
	e.w.mu.Lock()
	n := len(e.w.sys.byWD)
	e.w.mu.Unlock()
	if n != 2 { // the root and its folder
		t.Errorf("%d watches, want 2", n)
	}
}
