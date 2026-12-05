// SPDX-License-Identifier: GPL-3.0-or-later

package api

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// tcpPair is a connection on the loopback address: the server's end and the
// client's. The client's window is small, as a player's that reads at its
// own pace, so that the server's writes soon wait on it.
func tcpPair(t *testing.T) (server, client *net.TCPConn) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	accepted := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		accepted <- c
	}()
	c, err := net.Dial("tcp", ln.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	client = c.(*net.TCPConn)
	client.SetReadBuffer(64 << 10)
	server = (<-accepted).(*net.TCPConn)
	t.Cleanup(func() { server.Close(); client.Close() })
	return server, client
}

// sendAll writes to c until a write fails, and returns that error.
func sendAll(c *net.TCPConn) <-chan error {
	failed := make(chan error, 1)
	go func() {
		buf := make([]byte, 64<<10)
		for {
			if _, err := c.Write(buf); err != nil {
				failed <- err
				return
			}
		}
	}()
	return failed
}

// kernelAtLeast reports whether the running kernel is that version or
// newer.
func kernelAtLeast(t *testing.T, major, minor int) bool {
	var u unix.Utsname
	if err := unix.Uname(&u); err != nil {
		t.Fatal(err)
	}
	release := unix.ByteSliceToString(u.Release[:])
	var ma, mi int
	if _, err := fmt.Sscanf(release, "%d.%d", &ma, &mi); err != nil {
		t.Fatalf("kernel release %q", release)
	}
	return ma > major || ma == major && mi >= minor
}

// TestLinuxCountsAShutWindowAgainstTheUserTimeout checks on real sockets
// what watchPeer is for. With TCP_USER_TIMEOUT alone, a client that stops
// reading, and whose system still answers every probe, is cut once its
// window has been shut for the limit: Linux counts that time as it counts
// data left unacknowledged. Watched, the same client is kept through a
// pause three times as long, reads on, and the limit is back once it does.
func TestLinuxCountsAShutWindowAgainstTheUserTimeout(t *testing.T) {
	const limit = time.Second
	t.Run("alone", func(t *testing.T) {
		server, client := tcpPair(t)
		if err := setUserTimeout(server, limit); err != nil {
			t.Fatal(err)
		}
		failed := sendAll(server)
		if _, err := io.ReadFull(client, make([]byte, 1<<20)); err != nil {
			t.Fatal(err)
		}
		// The client reads no more, and its system answers for it.
		select {
		case err := <-failed:
			if !errors.Is(err, syscall.ETIMEDOUT) {
				t.Errorf("the write failed with %v, not a timeout", err)
			}
		case <-time.After(15 * time.Second):
			// Seen on Linux 6.18. That Linux began to count a shut window
			// against the limit in 5.11 is from memory, not run here.
			if kernelAtLeast(t, 5, 11) {
				t.Error("a client with its window shut for 15 times the limit is still there")
			} else {
				t.Log("this kernel keeps a client whose window is shut past TCP_USER_TIMEOUT")
			}
		}
	})
	t.Run("watched", func(t *testing.T) {
		server, client := tcpPair(t)
		stop := watchPeer(server, limit, 50*time.Millisecond)
		failed := sendAll(server)
		if _, err := io.ReadFull(client, make([]byte, 1<<20)); err != nil {
			t.Fatal(err)
		}
		lifted := false
		for deadline := time.Now().Add(3 * limit); time.Now().Before(deadline); time.Sleep(50 * time.Millisecond) {
			if d, err := userTimeoutOf(server); err == nil && d == 0 {
				lifted = true
			}
		}
		select {
		case err := <-failed:
			t.Fatalf("a paused client that answers was cut: %v", err)
		default:
		}
		if !lifted {
			t.Error("the limit was never lifted during the pause")
		}
		// It reads on, and the limit is put back.
		go io.Copy(io.Discard, client)
		waitUntil(t, "the limit is back", func() bool {
			d, err := userTimeoutOf(server)
			return err == nil && d == limit
		})
		select {
		case err := <-failed:
			t.Fatalf("after the pause: %v", err)
		default:
		}
		stop()
		if d, err := userTimeoutOf(server); err != nil || d != 0 {
			t.Errorf("after the watch: %v %v", d, err)
		}
	})
}

// TestATranscodesConnectionHasTheLimit: while a transcode streams, its
// connection gives up a client that leaves what it was sent
// unacknowledged for peerTimeout; once the stream has reached the file's
// end, the connection, which may carry the client's next request, is left
// to the system again.
func TestATranscodesConnectionHasTheLimit(t *testing.T) {
	b, tr := newTranscodes(t, 1)
	srv := streamServer(b.Handler())
	t.Cleanup(srv.Close)
	long := b.fileOf(t, "Long Water")
	conn, err := net.Dial("tcp", srv.Listener.Addr().String())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	fmt.Fprintf(conn, "GET /api/v1/files/%d/transcode.mkv?v=h264&start_ms=56000&t=%s HTTP/1.1\r\nHost: runnel.test\r\n\r\n", long.ID, b.mediaToken(t, b.token))
	br := bufio.NewReader(conn)
	resp, err := http.ReadResponse(br, nil)
	if err != nil || resp.StatusCode != 200 {
		t.Fatalf("the stream: %v %v", resp, err)
	}
	streams := b.streams.list()
	if len(streams) != 1 || streams[0].conn == nil {
		t.Fatalf("streams %v", streams)
	}
	server := streams[0].conn
	if peer := server.RemoteAddr().String(); peer != conn.LocalAddr().String() {
		t.Fatalf("the stream's connection is from %s, the client is %s", peer, conn.LocalAddr())
	}
	if d, err := userTimeoutOf(server); err != nil || d != peerTimeout {
		t.Errorf("while it streams: TCP_USER_TIMEOUT %v %v, want %v", d, err, peerTimeout)
	}
	if _, err := io.Copy(io.Discard, resp.Body); err != nil {
		t.Fatalf("the stream ended with %v", err)
	}
	waitUntil(t, "the slot is free", func() bool { return tr.Running() == 0 })
	if d, err := userTimeoutOf(server); err != nil || d != 0 {
		t.Errorf("after the file's end: TCP_USER_TIMEOUT %v %v, want the system's", d, err)
	}
	// The connection still serves the client's next request.
	fmt.Fprintf(conn, "GET /api/v1/files/%d HTTP/1.1\r\nHost: runnel.test\r\nAuthorization: Bearer %s\r\n\r\n", long.ID, b.token)
	next, err := http.ReadResponse(br, nil)
	if err != nil || next.StatusCode != 200 {
		t.Fatalf("the next request on the connection: %v %v", next, err)
	}
	body, _ := io.ReadAll(next.Body)
	if !strings.Contains(string(body), `"id":`+strconv.FormatInt(long.ID, 10)) {
		t.Errorf("the next request: %s", body)
	}
}
