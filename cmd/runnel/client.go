// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/url"
	"path/filepath"
	"time"

	"github.com/gureetk/runnel/internal/api"
	"github.com/gureetk/runnel/internal/auth"
	"github.com/gureetk/runnel/internal/config"
)

// adminClient is how the subcommands change data: through the running
// server's API, with the local admin token that the server wrote into its
// data directory. They never open the database themselves
// (docs/02-architecture.md, section 6).
type adminClient struct {
	at    string // where the server is, such as 127.0.0.1:8610
	token string
	http  *http.Client
}

// newAdminClient finds the server from the same RUNNEL_LISTEN and
// RUNNEL_DATA that the server reads.
func newAdminClient(cfg config.Config) (*adminClient, error) {
	token, err := auth.ReadAdminToken(cfg.DataDir)
	path := filepath.Join(cfg.DataDir, auth.AdminTokenFile)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("there is no %s: is the server running, with the same RUNNEL_DATA?", path)
	case errors.Is(err, fs.ErrPermission):
		return nil, fmt.Errorf("cannot read %s: run this as the user the server runs as, for example with sudo -u runnel", path)
	case err != nil:
		return nil, err
	}
	at := localAddress(cfg.Listen)
	return &adminClient{at: at, token: token, http: &http.Client{Transport: dials(at)}}, nil
}

// serverURL stands for the server in a request's URL, whatever its address:
// one that it can listen on, such as [fe80::1%eth0]:8610 or :http-alt, does
// not always fit a URL. Where the request goes is what dials was given.
const serverURL = "http://localhost"

// dials is a transport that connects to addr, whatever a request's URL says,
// and through no proxy: the server is this machine's.
func dials(addr string) *http.Transport {
	return &http.Transport{DialContext: func(ctx context.Context, network, _ string) (net.Conn, error) {
		return new(net.Dialer).DialContext(ctx, network, addr)
	}}
}

// localAddress turns the address the server listens on into one to reach
// it from the same machine.
func localAddress(listen string) string {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return listen
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return net.JoinHostPort(host, port)
}

// apiError is an error the server answered with (docs/04-api.md, section 9).
type apiError struct {
	Status  int
	Code    string
	Message string
}

func (e *apiError) Error() string { return e.Message + " (" + e.Code + ")" }

// patience is how long an answer is waited for past the limit the server
// gives its own work, which is time for it to say that the limit passed.
const patience = 30 * time.Second

// do sends body as JSON and decodes the answer into out, when out is not nil.
func (c *adminClient) do(ctx context.Context, method, path string, body, out any) error {
	return c.doFor(ctx, 0, method, path, body, out)
}

// doFor is do for a call that can take the server long: limit is the time
// it has there, such as api.BackupLimit.
func (c *adminClient) doFor(ctx context.Context, limit time.Duration, method, path string, body, out any) error {
	wait := limit + patience
	waited, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	var payload io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return err
		}
		payload = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(waited, method, serverURL+api.Prefix+path, payload)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	resp, err := c.http.Do(req)
	if errors.Is(err, context.DeadlineExceeded) {
		return fmt.Errorf("the server at %s did not answer in %s", c.at, wait)
	}
	if err != nil {
		return fmt.Errorf("cannot reach the server at %s: is runnel serve running? (%w)", c.at, cause(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode >= 300 {
		var e struct {
			Error struct{ Code, Message string } `json:"error"`
		}
		if json.NewDecoder(resp.Body).Decode(&e) != nil || e.Error.Code == "" {
			return fmt.Errorf("the server answered %s", resp.Status)
		}
		return &apiError{Status: resp.StatusCode, Code: e.Error.Code, Message: e.Error.Message}
	}
	if out == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(out)
}

// cause is err without the URL that http.Client puts before it, which is not
// the server's address.
func cause(err error) error {
	var u *url.Error
	if errors.As(err, &u) {
		return u.Err
	}
	return err
}

// parseArgs parses flags that may come before, between or after the
// positional arguments, which it returns.
func parseArgs(fs *flag.FlagSet, args []string) ([]string, error) {
	var positional []string
	for {
		if err := fs.Parse(args); err != nil {
			return nil, err
		}
		args = fs.Args()
		if len(args) == 0 {
			return positional, nil
		}
		positional = append(positional, args[0])
		args = args[1:]
	}
}
