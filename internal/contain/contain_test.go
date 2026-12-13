// SPDX-License-Identifier: GPL-3.0-or-later

package contain

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// layout makes a library folder, a folder outside it, and a data
// directory, each with one file, and returns their paths. Names are
// invented. The temporary folder's own path is resolved, as a link in it
// would otherwise change what the tests compare.
func layout(t *testing.T) (root, outside, data string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, outside, data = filepath.Join(base, "library"), filepath.Join(base, "elsewhere"), filepath.Join(base, "data")
	for dir, file := range map[string]string{root: "Film (2020).mkv", outside: "other.srt", data: "secret"} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return root, outside, data
}

func link(t *testing.T, target, at string) string {
	t.Helper()
	if err := os.Symlink(target, at); err != nil {
		t.Fatal(err)
	}
	return at
}

func TestAFileInTheRootIsRead(t *testing.T) {
	root, _, data := layout(t)
	p := New(false, data)
	if err := p.Check(root, filepath.Join(root, "Film (2020).mkv")); err != nil {
		t.Fatal(err)
	}
	// A link that stays inside is the file it leads to.
	at := link(t, filepath.Join(root, "Film (2020).mkv"), filepath.Join(root, "Copy (2020).mkv"))
	if err := p.Check(root, at); err != nil {
		t.Fatal(err)
	}
	// So is one with a relative target, and one through another link.
	at = link(t, "Film (2020).mkv", filepath.Join(root, "Relative (2020).mkv"))
	if err := p.Check(root, at); err != nil {
		t.Fatal(err)
	}
	at = link(t, at, filepath.Join(root, "Twice (2020).mkv"))
	if err := p.Check(root, at); err != nil {
		t.Fatal(err)
	}
}

func TestALinkOutOfTheRootIsRefused(t *testing.T) {
	root, outside, data := layout(t)
	p := New(false, data)

	file := link(t, filepath.Join(outside, "other.srt"), filepath.Join(root, "Film (2020).en.srt"))
	if err := p.Check(root, file); !errors.Is(err, ErrLeavesRoot) {
		t.Errorf("a link to a file outside: %v", err)
	}
	// A relative link that climbs out.
	up := link(t, filepath.Join("..", "elsewhere", "other.srt"), filepath.Join(root, "Climb (2020).en.srt"))
	if err := p.Check(root, up); !errors.Is(err, ErrLeavesRoot) {
		t.Errorf("a link that climbs out: %v", err)
	}
	// A link to a folder outside, and a file through it: the stored path
	// has a link in its folders, not in its name.
	dir := link(t, outside, filepath.Join(root, "Folder"))
	if err := p.Check(root, filepath.Join(dir, "other.srt")); !errors.Is(err, ErrLeavesRoot) {
		t.Errorf("a file below a link to a folder outside: %v", err)
	}
	// A link inside that leads to one that leaves.
	hop := link(t, file, filepath.Join(root, "Hop (2020).en.srt"))
	if err := p.Check(root, hop); !errors.Is(err, ErrLeavesRoot) {
		t.Errorf("a link to a link that leaves: %v", err)
	}
	// Not a file of the root by its name, though it begins with it.
	near := filepath.Join(filepath.Dir(root), "library-two")
	os.MkdirAll(near, 0o755)
	os.WriteFile(filepath.Join(near, "x.srt"), []byte("x"), 0o600)
	if err := p.Check(root, link(t, filepath.Join(near, "x.srt"), filepath.Join(root, "Near.srt"))); !errors.Is(err, ErrLeavesRoot) {
		t.Errorf("a link to a folder whose name begins with the root's: %v", err)
	}
}

func TestTheSettingFollowsLinksButNotIntoTheDataDirectory(t *testing.T) {
	root, outside, data := layout(t)
	p := New(true, data)

	out := link(t, filepath.Join(outside, "other.srt"), filepath.Join(root, "Film (2020).en.srt"))
	if err := p.Check(root, out); err != nil {
		t.Errorf("following links, a link to a file outside: %v", err)
	}
	in := link(t, filepath.Join(data, "secret"), filepath.Join(root, "Film (2020).fr.srt"))
	if err := p.Check(root, in); !errors.Is(err, ErrKept) {
		t.Errorf("following links, a link into the data directory: %v", err)
	}
	// Not through a folder link either, nor by a longer way round.
	dir := link(t, data, filepath.Join(root, "Data"))
	if err := p.Check(root, filepath.Join(dir, "secret")); !errors.Is(err, ErrKept) {
		t.Errorf("following links, a file below a link to the data directory: %v", err)
	}
	hop := link(t, in, filepath.Join(root, "Hop (2020).fr.srt"))
	if err := p.Check(root, hop); !errors.Is(err, ErrKept) {
		t.Errorf("following links, a link to a link into the data directory: %v", err)
	}
	if !p.Follows() || New(false).Follows() {
		t.Error("Follows does not say what New was given")
	}
}

func TestNotFollowingStillKeepsTheDataDirectory(t *testing.T) {
	root, _, data := layout(t)
	p := New(false, data)
	in := link(t, filepath.Join(data, "secret"), filepath.Join(root, "Film (2020).fr.srt"))
	if err := p.Check(root, in); !errors.Is(err, ErrKept) {
		t.Errorf("a link into the data directory: %v", err)
	}
}

// A data directory that is itself reached through a link is the folder it
// leads to.
func TestAKeptFolderThatIsALink(t *testing.T) {
	root, _, data := layout(t)
	named := link(t, data, filepath.Join(filepath.Dir(root), "data-link"))
	p := New(true, named)
	in := link(t, filepath.Join(data, "secret"), filepath.Join(root, "Film (2020).fr.srt"))
	if err := p.Check(root, in); !errors.Is(err, ErrKept) {
		t.Errorf("%v", err)
	}
}

// A root that is a link to a folder is that folder: what is in it is not
// outside it.
func TestARootThatIsALink(t *testing.T) {
	root, outside, data := layout(t)
	named := link(t, root, filepath.Join(filepath.Dir(root), "library-link"))
	p := New(false, data)
	if err := p.Check(named, filepath.Join(named, "Film (2020).mkv")); err != nil {
		t.Errorf("a file below a root that is a link: %v", err)
	}
	out := link(t, filepath.Join(outside, "other.srt"), filepath.Join(root, "Film (2020).en.srt"))
	if err := p.Check(named, filepath.Join(named, "Film (2020).en.srt")); !errors.Is(err, ErrLeavesRoot) {
		t.Errorf("a link out of a root that is a link: %v (%s)", err, out)
	}
}

// What is not there, or cannot be followed, is not this package's to
// refuse: opening it fails by itself.
func TestWhatCannotBeFollowedIsNotRefused(t *testing.T) {
	root, _, data := layout(t)
	p := New(false, data)
	if err := p.Check(root, filepath.Join(root, "gone.mkv")); err != nil {
		t.Errorf("a file that is not there: %v", err)
	}
	dangling := link(t, filepath.Join(root, "nowhere"), filepath.Join(root, "Dangling (2020).mkv"))
	if err := p.Check(root, dangling); err != nil {
		t.Errorf("a link that leads nowhere: %v", err)
	}
	loop := link(t, filepath.Join(root, "loop-b"), filepath.Join(root, "loop-a"))
	link(t, loop, filepath.Join(root, "loop-b"))
	if err := p.Check(root, loop); err != nil {
		t.Errorf("links that lead to each other: %v", err)
	}
}

func TestTheZeroValueFollowsNothingOut(t *testing.T) {
	root, outside, _ := layout(t)
	var p Policy
	out := link(t, filepath.Join(outside, "other.srt"), filepath.Join(root, "Film (2020).en.srt"))
	if err := p.Check(root, out); !errors.Is(err, ErrLeavesRoot) {
		t.Errorf("%v", err)
	}
}
