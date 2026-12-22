// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"os"
	"slices"
	"strings"
)

// ChildEnv is the environment for a program the server starts, as ffmpeg
// and ffprobe: the server's own, without the server's settings (RUNNEL_…),
// which can hold the metadata key and which no child has a use for.
func ChildEnv() []string {
	return slices.DeleteFunc(os.Environ(), func(kv string) bool { return strings.HasPrefix(kv, "RUNNEL_") })
}
