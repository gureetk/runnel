// SPDX-License-Identifier: GPL-3.0-or-later

//go:build linux

package deploy

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

// TestTheUnitInTheDocument: docs/02-architecture.md, section 11, shows the
// unit's settings as they are, without most of its comments.
func TestTheUnitInTheDocument(t *testing.T) {
	settings := func(text string) string {
		var out []string
		for _, line := range strings.Split(text, "\n") {
			if line = strings.TrimSpace(line); line != "" && line[0] != '#' {
				out = append(out, line)
			}
		}
		return strings.Join(out, "\n")
	}
	unit, err := os.ReadFile("runnel.service")
	if err != nil {
		t.Fatal(err)
	}
	doc, err := os.ReadFile("../docs/02-architecture.md")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile("(?s)```ini\n(\\[Unit\\].*?)```").FindSubmatch(doc)
	if m == nil {
		t.Fatal("the document shows no unit")
	}
	if got, want := settings(string(m[1])), settings(string(unit)); got != want {
		t.Errorf("the document's unit:\n%s\n\nthe unit:\n%s", got, want)
	}
	// An ffmpeg that the kernel takes does not take the server with it.
	if !strings.Contains(settings(string(unit)), "\nOOMPolicy=continue\n") {
		t.Error("the unit stops the server when one of its ffmpeg children is killed for memory")
	}
}

// TestTheContainersFiles: the image checks the server's health with its own
// subcommand, which the compose file leaves as it is, and the compose file
// sets a memory limit that a line in .env changes.
func TestTheContainersFiles(t *testing.T) {
	for file, want := range map[string]string{
		"Dockerfile":   `(?m)^HEALTHCHECK .*\\\n +CMD \["/usr/local/bin/runnel", "health"\]$`,
		"compose.yaml": `(?m)^    mem_limit: \$\{RUNNEL_MEMORY:-3g\}$`,
	} {
		b, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if !regexp.MustCompile(want).Match(b) {
			t.Errorf("%s does not hold %s", file, want)
		}
	}
}
