// SPDX-License-Identifier: GPL-3.0-or-later

package update

import "testing"

func TestParse(t *testing.T) {
	for _, tag := range []string{"v0.4.0", "v0.4.0-rc.1", "v1.0.0-alpha.beta", "v1.0.0+20261203", "v1.0.0-rc.1+build.7", "v10.20.30"} {
		if _, ok := parse(tag); !ok {
			t.Errorf("%s: not read", tag)
		}
	}
	for _, tag := range []string{"0.4.0", "v0.4", "v0.4.0.1", "v01.4.0", "v0.4.0-", "v0.4.0-rc..1", "v0.4.0-rc.01", "v0.4.0-rc_1", "v0.4.0+", "dev", "", "nightly", "v-1.0.0", "v1.0.0 "} {
		if _, ok := parse(tag); ok {
			t.Errorf("%q: read as a version", tag)
		}
	}
}

func TestOrder(t *testing.T) {
	// Semantic Versioning 2.0.0, section 11's example, then this project's.
	in := []string{"v1.0.0-alpha", "v1.0.0-alpha.1", "v1.0.0-alpha.beta", "v1.0.0-beta", "v1.0.0-beta.2", "v1.0.0-beta.11", "v1.0.0-rc.1", "v1.0.0",
		"v1.0.1", "v1.1.0", "v1.10.0", "v2.0.0"}
	ours := []string{"v0.4.0-rc.1", "v0.4.0-rc.2", "v0.4.0-rc.10", "v0.4.0", "v0.4.1", "v0.10.0"}
	// Numbers longer than any integer, which still come before words.
	long := []string{"v1.0.0-2", "v1.0.0-99999999999999999999", "v1.0.0-100000000000000000000", "v1.0.0-100000000000000000001", "v1.0.0-a"}
	for _, list := range [][]string{in, ours, long} {
		for i := range list {
			for j := range list {
				a, _ := parse(list[i])
				b, _ := parse(list[j])
				want := 0
				if i < j {
					want = -1
				} else if i > j {
					want = 1
				}
				if got := compare(a, b); got != want {
					t.Errorf("compare(%s, %s) = %d, want %d", list[i], list[j], got, want)
				}
			}
		}
	}
	a, _ := parse("v1.0.0+one")
	b, _ := parse("v1.0.0+two")
	if compare(a, b) != 0 {
		t.Error("build metadata counted")
	}
}
