// SPDX-License-Identifier: GPL-3.0-or-later

package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// TestALinkedRootIsWalked: a library's folder may be a link to a folder
// (docs/04-api.md, section 8.2), and a scan walks it as that folder.
func TestALinkedRootIsWalked(t *testing.T) {
	ctx := context.Background()
	e := newEnv(t, "movies")
	real := filepath.Join(t.TempDir(), "real")
	if err := os.MkdirAll(filepath.Join(real, "Paper Comets (2019)"), 0o755); err != nil {
		t.Fatal(err)
	}
	film := filepath.Join(real, "Paper Comets (2019)", "Paper Comets (2019).mkv")
	if err := os.WriteFile(film, make([]byte, 4000), 0o644); err != nil {
		t.Fatal(err)
	}
	old := e.now.Add(-time.Hour)
	os.Chtimes(film, old, old)
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	lib, err := e.db.CreateLibrary(ctx, "Linked", "movies", "default", []string{link}, 1)
	if err != nil {
		t.Fatal(err)
	}
	res, err := e.s.ScanLibrary(ctx, lib)
	if err != nil || len(res) != 1 || res[0].Added != 1 || res[0].Error != "" {
		t.Fatalf("a first scan of a linked root: %+v %v, want one file added", res, err)
	}
	// Nothing changed: nothing is added, changed or missing, and the paths
	// are those under the root as it is named.
	res, err = e.s.ScanLibrary(ctx, lib)
	if err != nil || res[0].Added+res[0].Changed+res[0].Removed != 0 {
		t.Fatalf("a second scan: %+v %v", res, err)
	}
	known, err := e.db.KnownFiles(ctx, lib.Roots[0].ID)
	if err != nil {
		t.Fatal(err)
	}
	if k, ok := known["Paper Comets (2019)/Paper Comets (2019).mkv"]; !ok || k.MissingSince != 0 {
		t.Fatalf("known files: %+v", known)
	}
}

// TestARootThatBecomesALinkKeepsItsFiles: a folder moved to another disk
// with a link left at its old path is the same root, and marks nothing
// missing.
func TestARootThatBecomesALinkKeepsItsFiles(t *testing.T) {
	e := newEnv(t, "movies")
	e.put("Paper Comets (2019)/Paper Comets (2019).mkv", 5000)
	e.put("Lone Lantern (1999)/Lone Lantern (1999).mkv", 6000)
	if r := e.scan(); r.Added != 2 {
		t.Fatalf("first scan: %+v", r)
	}
	moved := e.root + "-moved"
	if err := os.Rename(e.root, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, e.root); err != nil {
		t.Fatal(err)
	}
	r := e.scan()
	if r.Added+r.Changed+r.Removed != 0 || r.Error != "" {
		t.Fatalf("a scan of the root as a link: %+v", r)
	}
	for rel, k := range e.known() {
		if k.MissingSince != 0 {
			t.Errorf("%s was marked missing", rel)
		}
	}
	if !e.available() {
		t.Error("the root is not available")
	}
}

// TestIgnoredFolderNamesAreComparedWithoutCase (docs/06, section 2.3).
func TestIgnoredFolderNamesAreComparedWithoutCase(t *testing.T) {
	e := newEnv(t, "movies")
	e.put("Paper Comets (2019)/Paper Comets (2019).mkv", 5000)
	e.put("@eaDir/Paper Comets (2019).mkv/SYNOFILE_THUMB.mkv", 3000)
	e.put("@EADIR/Lone Lantern (1999).mkv", 3000)
	e.put("Lost+Found/Lone Lantern (1999).mkv", 3000)
	if r := e.scan(); r.Added != 1 {
		t.Fatalf("a scan added %d files, want only the film", r.Added)
	}
}

// TestALinkThatLeadsNowhere: a link to a video that is not there cannot be
// read. Nothing at its own path is marked missing, and the other files of
// its folder are judged as always. The scan says what it could not read.
func TestALinkThatLeadsNowhere(t *testing.T) {
	e := newEnv(t, "movies")
	e.put("Paper Comets (2019)/Paper Comets (2019).mkv", 5000)
	e.put("Paper Comets (2019)/Paper Comets (2019) - 720p.mkv", 4000)
	e.scan()
	kept := filepath.Join(e.root, "Paper Comets (2019)", "Paper Comets (2019) - 720p.mkv")
	os.Remove(kept)
	if err := os.Symlink(filepath.Join(t.TempDir(), "gone.mkv"), kept); err != nil {
		t.Fatal(err)
	}
	os.Remove(filepath.Join(e.root, "Paper Comets (2019)", "Paper Comets (2019).mkv"))
	r := e.scan()
	if r.Error == "" || r.Removed != 1 {
		t.Fatalf("a scan with a broken link: %+v, want one file missing and the error set", r)
	}
	known := e.known()
	if known["Paper Comets (2019)/Paper Comets (2019).mkv"].MissingSince == 0 {
		t.Error("a file that is gone was not marked missing")
	}
	if known["Paper Comets (2019)/Paper Comets (2019) - 720p.mkv"].MissingSince != 0 {
		t.Error("a file replaced by a link that cannot be read was marked missing")
	}
}
