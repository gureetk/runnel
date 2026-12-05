// SPDX-License-Identifier: GPL-3.0-or-later

package db

// What SQLite allocates comes from the C library's malloc, and what it frees
// goes back there, not to the system. With glibc, malloc keeps much of it:
// threads that allocate get arenas of their own, up to a limit glibc works
// out from the number of CPUs (mallopt(3)), and each arena keeps what is
// freed in it. So the C side is held to one arena from the start, and
// FreeMemory hands back what it has free, as it does Go's
// (docs/02-architecture.md, section 8; D74). Other C libraries are left as
// they are: the release is linked against musl, whose malloc has neither
// call.

/*
#include <stdlib.h>
#include <string.h>

#ifdef __GLIBC__
#include <malloc.h>
#include <stdio.h>

// One arena, set as the program is loaded, before the Go runtime starts a
// thread: a limit set later leaves the arenas made before it. SQLite takes a
// lock of its own around each allocation and each free, so it makes them
// one at a time however many arenas there are. A limit that the
// environment sets is glibc's to apply, and wins.
__attribute__((constructor)) static void runnel_one_arena(void) {
	const char *t = getenv("GLIBC_TUNABLES");
	if (getenv("MALLOC_ARENA_MAX") != NULL || (t != NULL && strstr(t, "glibc.malloc.arena_max") != NULL)) {
		return;
	}
	mallopt(M_ARENA_MAX, 1);
}

static void runnel_trim(void) {
	malloc_trim(0);
}

// runnel_arenas counts the arenas that malloc_info lists.
static int runnel_arenas(void) {
	char *buf = NULL;
	size_t len = 0;
	FILE *f = open_memstream(&buf, &len);
	if (f == NULL) {
		return -1;
	}
	malloc_info(0, f);
	fclose(f);
	int n = 0;
	for (const char *p = buf; p != NULL && (p = strstr(p, "<heap nr=")) != NULL; p++) {
		n++;
	}
	free(buf);
	return n;
}
#else
static void runnel_trim(void) {}
static int runnel_arenas(void) { return -1; }
#endif
*/
import "C"

import "runtime/debug"

// FreeMemory hands back to the system the memory that Go and the C library
// hold free: Go's heap, then malloc's arenas, which hold what SQLite freed.
// The server calls it where section 8 of docs/02-architecture.md names,
// after work that allocated much and freed it. It takes the C allocator's
// lock while it runs, and returns once the memory is handed back.
func FreeMemory() {
	debug.FreeOSMemory()
	C.runnel_trim()
}

// arenas is how many arenas glibc's malloc has, or -1 where the C library
// is not glibc.
func arenas() int {
	return int(C.runnel_arenas())
}
