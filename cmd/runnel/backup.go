// SPDX-License-Identifier: GPL-3.0-or-later

package main

import (
	"context"
	"fmt"
	"io"

	"github.com/gureetk/runnel/internal/api"
)

const backupUsage = `Usage: runnel backup

Asks the running server to copy its whole database into backup/ in its data
directory, now, and prints the copy's path and size. The copy is one file,
an ordinary database: to go back to it, stop the server, copy it over
runnel.db, delete runnel.db-wal and runnel.db-shm, and start a release that
knows its schema version, which is in its name. The server sees by itself
that its database went back, and has every app fetch its copy of the
library again.

The server also copies its database before every migration, and each night
before the walk (RUNNEL_NIGHTLY_BACKUP=off stops that). Run this before a
change that is hard to undo.
`

func backupCmd(args []string, stdout, stderr io.Writer) int {
	if len(args) != 0 {
		fmt.Fprint(stderr, backupUsage)
		return 2
	}
	return subcommand(stderr, func(ctx context.Context, c *adminClient) error { return backup(ctx, c, stdout) })
}

// backup asks for a copy of the database, with POST /admin/backup, and
// prints where it is and how large.
func backup(ctx context.Context, c *adminClient, stdout io.Writer) error {
	var out struct {
		Path string `json:"path"`
		Size int64  `json:"size"`
	}
	if err := c.doFor(ctx, api.BackupLimit, "POST", "/admin/backup", nil, &out); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Copied the database to %s (%d bytes).\n", out.Path, out.Size)
	return nil
}
