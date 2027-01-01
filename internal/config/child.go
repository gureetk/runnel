// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"errors"
	"os/exec"
	"syscall"
)

// StartChild starts a program the server runs, as ffmpeg and ffprobe, and
// marks it as the first process to go when memory runs out, so that the
// kernel takes it, and the stream or the file it was for, and not the
// server with everyone's (docs/05-playback.md, section 4.4).
func StartChild(cmd *exec.Cmd) error {
	if err := cmd.Start(); err != nil {
		return err
	}
	firstToGo(cmd.Process.Pid)
	return nil
}

// RunChild is StartChild, and waits for the program to end, as cmd.Run does.
func RunChild(cmd *exec.Cmd) error {
	if err := StartChild(cmd); err != nil {
		return err
	}
	return cmd.Wait()
}

// Killed reports whether err, a child's end as Wait or RunChild gave it, is
// that it was killed with SIGKILL. Of a child that the server did not kill
// itself, it was the system, as when memory runs out.
func Killed(err error) bool {
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		return false
	}
	status, ok := exit.Sys().(syscall.WaitStatus)
	return ok && status.Signaled() && status.Signal() == syscall.SIGKILL
}
