// SPDX-License-Identifier: GPL-3.0-or-later

package play

import "golang.org/x/sys/unix"

// cpus are the processors this process may run on, which its children
// inherit: those of its affinity, as taskset or a container's cpuset sets
// it, read once, when the transcoder is made. nil for all of them. A
// container's quota of CPU time is not seen.
func cpus() map[int]bool {
	var set unix.CPUSet
	if err := unix.SchedGetaffinity(0, &set); err != nil {
		return nil
	}
	in := map[int]bool{}
	for i := 0; i < len(set)*64; i++ {
		if set.IsSet(i) {
			in[i] = true
		}
	}
	return in
}
