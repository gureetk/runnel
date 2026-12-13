// SPDX-License-Identifier: GPL-3.0-or-later

// Package contain decides whether a file of a library may be read, when
// the path to it goes through a link (docs/02-architecture.md, section
// 10; D78).
//
// A library folder is a place anyone who can write to it can put a link
// in, and a link can lead anywhere the server's user can read. Without a
// rule, a link named like a subtitle file beside a video is a way to ask
// the server for any file it can read, the data directory's among them.
package contain

import (
	"errors"
	"path/filepath"
	"strings"
)

var (
	// ErrLeavesRoot is for a file that is reached through a link which
	// leaves the library folder it was found in.
	ErrLeavesRoot = errors.New("the link leads out of the library folder (RUNNEL_FOLLOW_LINKS=on follows such links)")
	// ErrKept is for a file in a folder that is never read through a
	// library, the data directory, whatever the setting.
	ErrKept = errors.New("the link leads into the server's data directory, which is never followed")
)

// Policy is the rule. The zero value follows no link out of a folder
// and keeps nothing apart.
type Policy struct {
	follow bool
	keep   []string // folders, with their own links resolved
}

// New makes the rule. With follow, a link may lead out of the library
// folder it is in. Whatever follow says, nothing in a kept folder is
// read: they are the data directory and anything else that holds the
// server's own secrets.
func New(follow bool, keep ...string) Policy {
	p := Policy{follow: follow}
	for _, k := range keep {
		if abs, err := filepath.Abs(k); err == nil {
			k = abs
		}
		if real, err := filepath.EvalSymlinks(k); err == nil {
			k = real
		}
		p.keep = append(p.keep, k)
	}
	return p
}

// Follows reports whether a link may lead out of a library folder.
func (p Policy) Follows() bool { return p.follow }

// Check reports whether the file at path, which was found under root,
// may be read: ErrKept when where it really is lies in a kept folder,
// and, unless links are followed, ErrLeavesRoot when it lies outside
// the root. Where it really is comes from following every link on the
// way, in the path's folders and in the file itself, and the root is
// taken the same way, so a root that is itself a link is the folder it
// leads to.
//
// A path that cannot be followed to its end, because something on the
// way is not there or cannot be read, is not refused: opening it fails
// the same way.
//
// The check and the open that follows it are two steps. A link put in
// place between them is not stopped. A library that the server's user
// cannot write to, which section 10 asks for, leaves that to whoever
// can write to it.
func (p Policy) Check(root, path string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return nil
	}
	for _, k := range p.keep {
		if inside(k, real) {
			return ErrKept
		}
	}
	if p.follow {
		return nil
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return nil
	}
	if !inside(realRoot, real) {
		return ErrLeavesRoot
	}
	return nil
}

// inside reports whether path is dir or below it. Both are clean.
func inside(dir, path string) bool {
	if path == dir {
		return true
	}
	return strings.HasPrefix(path, strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator))
}
