// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package play

// The server runs on Linux. Elsewhere there is no /proc to read: every
// reading of the machine fails, and nothing is refused for it (D76).

// cpus is nil: all the processors.
func cpus() map[int]bool { return nil }
