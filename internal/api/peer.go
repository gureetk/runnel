// SPDX-License-Identifier: GPL-3.0-or-later

package api

import "time"

const (
	// peerTimeout is how long a transcode's client may leave what it was
	// sent unacknowledged before its connection is given up: the client is
	// gone, as a TV that lost its power is (D63; docs/05-playback.md,
	// section 4.4). Not a setting.
	peerTimeout = 30 * time.Second
	// peerEvery is how often watchPeer looks at a transcode's connection.
	// It must be well inside peerTimeout, since a pause that began just
	// after a look has until peerTimeout to be seen.
	peerEvery = 5 * time.Second
)
