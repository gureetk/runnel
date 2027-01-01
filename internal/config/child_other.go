// SPDX-License-Identifier: GPL-3.0-or-later

//go:build !linux

package config

// firstToGo does nothing: how a system picks a process when memory runs out
// is its own, and this is Linux's.
func firstToGo(int) {}
