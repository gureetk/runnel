// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestHealth: runnel health exits with 0 while the server answers, and with
// 1, and never another status, when it does not.
func TestHealth(t *testing.T) {
	check := func(listen string, args ...string) (int, string) {
		t.Helper()
		t.Setenv("RUNNEL_LISTEN", listen)
		var out, errs strings.Builder
		code := run(append([]string{"health"}, args...), nil, &out, &errs)
		if out.Len() != 0 {
			t.Errorf("it printed %q", out.String())
		}
		return code, errs.String()
	}
	srv := startServer(t)
	if code, said := check(srv.addr); code != 0 || said != "" {
		t.Errorf("a running server: %d %q", code, said)
	}
	// One that listens on every address is asked at 127.0.0.1.
	_, port, _ := net.SplitHostPort(srv.addr)
	if code, said := check(":" + port); code != 0 || said != "" {
		t.Errorf("a server on every address: %d %q", code, said)
	}
	if code, said := check(srv.addr, "now"); code != 1 || !strings.Contains(said, "Usage: runnel health") {
		t.Errorf("with an argument: %d %q", code, said)
	}
	srv.stop()
	if code, said := check(srv.addr); code != 1 || said == "" {
		t.Errorf("a server that stopped: %d %q", code, said)
	}
	if code, said := check("nowhere"); code != 1 || said == "" {
		t.Errorf("an address that is none: %d %q", code, said)
	}

	ill := httptest.NewServer(http.NotFoundHandler())
	defer ill.Close()
	if code, said := check(ill.Listener.Addr().String()); code != 1 || !strings.Contains(said, "404") {
		t.Errorf("something else on the port: %d %q", code, said)
	}

	// A server that takes the connection and never answers, as one that
	// hangs does.
	deaf, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer deaf.Close()
	start := time.Now()
	if code, said := check(deaf.Addr().String()); code != 1 || said == "" {
		t.Errorf("a server that hangs: %d %q", code, said)
	}
	if took := time.Since(start); took > healthTime+time.Second {
		t.Errorf("it took %v to say that the server hangs", took)
	}
}
