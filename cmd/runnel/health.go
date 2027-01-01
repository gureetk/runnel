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
		err = health("http://" + localAddress(cfg.Listen) + "/healthz")
	}
	if err != nil {
		fmt.Fprintf(stderr, "runnel: %v\n", err)
		return 1
	}
	return 0
}

// health asks the server at url, with no proxy between: it is this
// machine's.
func health(url string) error {
	c := http.Client{Timeout: healthTime, Transport: &http.Transport{DisableKeepAlives: true}}
	resp, err := c.Get(url)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s answered %s", url, resp.Status)
	}
	return nil
}
