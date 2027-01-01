// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"strconv"
)

// firstToGo raises a child's oom_score_adj to its highest, 1000, which the
// kernel adds to the score it picks a process by when memory runs out: of
// the machine, or of the container or unit the server runs in. Raising a
// process's own user's value takes no privilege; lowering it does (the
// kernel's Documentation/filesystems/proc.rst, section 3.1). Where it
// cannot be written the child runs as it is.
func firstToGo(pid int) {
	f, err := os.OpenFile("/proc/"+strconv.Itoa(pid)+"/oom_score_adj", os.O_WRONLY, 0)
	if err != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString("1000")
}
