// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/gureetk/runnel/internal/config"
)

const healthUsage = `Usage: runnel health

Asks the running server whether it answers, at GET /healthz on the address
of RUNNEL_LISTEN. Prints nothing and exits with 0 when it does; says why and
exits with 1 when it does not. The container's health check runs it. It
needs no token, and can run as any user.
`

// healthTime is how long the server has to answer. The image's health check
// has more than this, so that what runs out is said here.
const healthTime = 3 * time.Second

// healthCmd exits with 0 or 1 and nothing else: Docker keeps 2, which the
// other subcommands give for a wrong argument, for itself
// (docs/02-architecture.md, section 11.2).
func healthCmd(args []string, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprint(stderr, healthUsage)
		return 1
	}
	cfg, err := config.FromEnv(os.Getenv)
	if err == nil {
		err = health(localAddress(cfg.Listen))
	}
	if err != nil {
		fmt.Fprintf(stderr, "runnel: %v\n", err)
		return 1
	}
	return 0
}

// health asks the server at an address.
func health(at string) error {
	t := dials(at)
	t.DisableKeepAlives = true
	resp, err := (&http.Client{Timeout: healthTime, Transport: t}).Get(serverURL + "/healthz")
	if err != nil {
		return fmt.Errorf("the server at %s: %w", at, cause(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("the server at %s answered %s", at, resp.Status)
	}
	return nil
}
