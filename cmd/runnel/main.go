// SPDX-License-Identifier: GPL-3.0-or-later

// Command runnel is the Runnel media server, and the tool that manages it.
//
// What it does so far is the work of the stages of docs/01-roadmap.md, as
// far as they have been built.
package main

import (
	"fmt"
	"io"
	"os"
)

// version is set at build time with -ldflags "-X main.version=<tag>".
var version = "dev"

const usage = `Usage: runnel <command>

Commands:
  serve                        Run the server.
  user add <name> [--admin]    Add a user to the running server.
  user passwd <name>           Give a user a new password.
  user list                    Print the users and their devices.
  setup-code                   Print the setup code the first run asks for.
  pair approve <code> --user <name> [--full]
                               Sign in the device that shows the code.
  library add --name <name> --kind movies|shows|mixed|videos [--profile anime] --root <folder>...
                               Add a library to the running server.
  library list                 Print the libraries and their folders' last scans.
  library change <id> [--name <name>] [--profile default|anime] [--kind mixed] [--yes]
                               Rename a library, set its profile, or make it mixed.
  library move-root <folder id> <path>
                               Say that a library's folder is at another path now.
  library remove <id> [--yes]  Remove a library, with its items and watch state.
  scan [--library <id>]        Ask the running server to scan.
  report [--library <id>] [--class <class>|all]
                               Print how every file's name parsed.
  import jellyfin --url <address> [--user <jellyfin>=<here>]... [--path <from>=<to>]... [--write]
                               Import from Jellyfin; a dry run without --write.
  backup                       Copy the running server's database into backup/ now, and print where.
  doctor                       Check ffmpeg, ffprobe, the GPU and what can be encoded.
  health                       Exit with 0 if the running server answers, and with 1 if not.
  version                      Print the version.

Settings are environment variables that start with RUNNEL_. They are listed
in docs/02-architecture.md, section 6.
`

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// run runs one command and returns the process's exit status.
func run(args []string, stdin *os.File, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	switch args[0] {
	case "serve":
		return serve(args[1:], stderr)
	case "user":
		return userCmd(args[1:], stdin, stdout, stderr)
	case "library":
		return libraryCmd(args[1:], stdin, stdout, stderr)
	case "pair":
		return pairCmd(args[1:], stdout, stderr)
	case "setup-code":
		return setupCodeCmd(args[1:], stdout, stderr)
	case "scan":
		return scanCmd(args[1:], stdout, stderr)
	case "report":
		return reportCmd(args[1:], stdout, stderr)
	case "import":
		return importCmd(args[1:], stdin, stdout, stderr)
	case "backup":
		return backupCmd(args[1:], stdout, stderr)
	case "doctor":
		return doctorCmd(args[1:], stdout, stderr)
	case "health":
		return healthCmd(args[1:], stderr)
	case "version":
		fmt.Fprintln(stdout, version)
		if providerStandIn != "" {
			fmt.Fprintln(stdout, "A development build: TMDB is a stand-in at "+providerStandIn)
		}
		if releasesStandIn != "" {
			fmt.Fprintln(stdout, "A development build: GitHub's releases are a stand-in at "+releasesStandIn)
		}
		return 0
	case "help", "-h", "-help", "--help":
		fmt.Fprint(stdout, usage)
		return 0
	}
	fmt.Fprintf(stderr, "runnel: unknown command %q\n\n%s", args[0], usage)
	return 2
}
