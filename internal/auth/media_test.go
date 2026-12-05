// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMediaToken(t *testing.T) {
	key := NewMediaKey()
	_, stored := NewToken()
	ends := time.UnixMilli(1_800_000_000_000)
	token := NewMediaToken(key, 42, stored, ends)

	if len(token) != 67 || !strings.HasPrefix(token, "rm_") {
		t.Fatalf("a media token is rm_ and 64 characters, got %q", token)
	}
	for _, c := range token[3:] {
		if !strings.ContainsRune("ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789-_", c) {
			t.Fatalf("%q has %q, which an address would have to escape", token, c)
		}
	}
	m, ok := ParseMediaToken(token)
	if !ok || m.TokenID != 42 || m.Ends != ends.UnixMilli() {
		t.Fatalf("parsed %+v %v", m, ok)
	}
	if !m.Signed(key, stored) {
		t.Fatal("the server's own media token is not signed")
	}

	// Another key, another device's stored hash, and no key at all.
	_, other := NewToken()
	for name, signed := range map[string]bool{
		"another key":         m.Signed(NewMediaKey(), stored),
		"another token's row": m.Signed(key, other),
		"no key":              m.Signed(nil, stored),
		"a short key":         m.Signed(key[:16], stored),
		"no stored hash":      m.Signed(key, nil),
	} {
		if signed {
			t.Errorf("signed with %s", name)
		}
	}

	// The two kinds of token are never taken for each other.
	device, _ := NewToken()
	if LooksLikeToken(token) {
		t.Error("a media token looks like a device's token")
	}
	if _, ok := ParseMediaToken(device); ok {
		t.Error("a device's token parses as a media token")
	}
	if _, ok := ParseMediaToken("rm_" + device[3:]); ok {
		t.Error("a device's token under the media prefix parses as a media token")
	}

	// The same token, made again, is the same: nothing in it is random,
	// and nothing is stored.
	if again := NewMediaToken(key, 42, stored, ends); again != token {
		t.Errorf("made again: %q, was %q", again, token)
	}
	if later := NewMediaToken(key, 42, stored, ends.Add(time.Millisecond)); later == token {
		t.Error("another end gave the same token")
	}
}

// TestMediaTokenTampering: no change to a media token leaves it signed.
func TestMediaTokenTampering(t *testing.T) {
	key := NewMediaKey()
	_, stored := NewToken()
	ends := time.UnixMilli(1_800_000_000_000)
	token := NewMediaToken(key, 42, stored, ends)

	// Every character, changed to another of the alphabet.
	for i := len(MediaTokenPrefix); i < len(token); i++ {
		for _, c := range []byte{'A', 'b', '7', '-', '_'} {
			if token[i] == c {
				continue
			}
			changed := token[:i] + string(c) + token[i+1:]
			if m, ok := ParseMediaToken(changed); ok && m.Signed(key, stored) {
				t.Fatalf("character %d changed to %q is still signed", i, c)
			}
		}
	}

	// Another device, or a later end, under the signature of this one.
	raw, err := base64.RawURLEncoding.DecodeString(token[len(MediaTokenPrefix):])
	if err != nil || len(raw) != 48 {
		t.Fatalf("decoded %d bytes (%v)", len(raw), err)
	}
	for name, change := range map[string]func(b []byte){
		"another device's id": func(b []byte) { binary.BigEndian.PutUint64(b[:8], 43) },
		"a later end":         func(b []byte) { binary.BigEndian.PutUint64(b[8:16], uint64(ends.Add(time.Hour).UnixMilli())) },
		"no signature":        func(b []byte) { clear(b[16:]) },
	} {
		b := bytes.Clone(raw)
		change(b)
		m, ok := ParseMediaToken(MediaTokenPrefix + base64.RawURLEncoding.EncodeToString(b))
		if !ok {
			t.Errorf("%s does not parse, so the signature was not what refused it", name)
		} else if m.Signed(key, stored) {
			t.Errorf("%s is signed", name)
		}
	}

	// What is not the one spelling of a token is no token.
	body := token[len(MediaTokenPrefix):]
	for name, s := range map[string]string{
		"empty":                "",
		"the prefix alone":     MediaTokenPrefix,
		"another prefix":       "rn_" + body,
		"no prefix":            body,
		"one character short":  token[:len(token)-1],
		"one character long":   token + "A",
		"padded":               token[:len(token)-1] + "=",
		"a line end inside":    MediaTokenPrefix + body[:10] + "\n" + body[11:],
		"a line end after":     token + "\n",
		"a space before":       " " + token,
		"the other alphabet +": MediaTokenPrefix + "+" + body[1:],
		"the other alphabet /": MediaTokenPrefix + "/" + body[1:],
		"an escaped character": MediaTokenPrefix + "%41" + body[3:],
		"a device id of 0":     MediaTokenPrefix + base64.RawURLEncoding.EncodeToString(append(make([]byte, 8), raw[8:]...)),
		"a device id below 0":  MediaTokenPrefix + base64.RawURLEncoding.EncodeToString(append(bytes.Repeat([]byte{0xff}, 8), raw[8:]...)),
		"an end below 0":       MediaTokenPrefix + base64.RawURLEncoding.EncodeToString(append(append(bytes.Clone(raw[:8]), bytes.Repeat([]byte{0xff}, 8)...), raw[16:]...)),
	} {
		if _, ok := ParseMediaToken(s); ok {
			t.Errorf("%s parses as a media token: %q", name, s)
		}
	}
}

// TestMediaKeyFile: the key is made once, kept for the next start, readable
// by its owner only, and made again when the file does not hold one.
func TestMediaKeyFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, MediaKeyFile)
	key, err := LoadMediaKey(dir)
	if err != nil || len(key) != 32 {
		t.Fatalf("a new key: %d bytes (%v)", len(key), err)
	}
	fi, err := os.Stat(path)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("the key's file: %v (%v)", fi.Mode(), err)
	}
	b, _ := os.ReadFile(path)
	if len(b) != 65 || b[64] != '\n' {
		t.Fatalf("the file holds %d bytes", len(b))
	}
	again, err := LoadMediaKey(dir)
	if err != nil || !bytes.Equal(again, key) {
		t.Fatalf("the next start read another key (%v)", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Fatalf("%d files in the directory, want the key alone", len(entries))
	}

	// A file anyone may read is the owner's alone again.
	if err := os.Chmod(path, 0o644); err != nil {
		t.Fatal(err)
	}
	if again, err := LoadMediaKey(dir); err != nil || !bytes.Equal(again, key) {
		t.Fatalf("after a chmod: %v", err)
	}
	if fi, _ := os.Stat(path); fi.Mode().Perm() != 0o600 {
		t.Fatalf("the key's file stayed %v", fi.Mode())
	}

	// What is not a key is replaced by one.
	for name, content := range map[string]string{"empty": "", "short": "abcd\n", "not hexadecimal": strings.Repeat("z", 64) + "\n", "long": strings.Repeat("ab", 33)} {
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		fresh, err := LoadMediaKey(dir)
		if err != nil || len(fresh) != 32 || bytes.Equal(fresh, key) {
			t.Fatalf("%s: %d bytes (%v)", name, len(fresh), err)
		}
		if kept, _ := LoadMediaKey(dir); !bytes.Equal(kept, fresh) {
			t.Fatalf("%s: the key made in its place was not kept", name)
		}
	}
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if fresh, err := LoadMediaKey(dir); err != nil || len(fresh) != 32 || bytes.Equal(fresh, key) {
		t.Fatalf("after the file was deleted: %v", err)
	}

	// A directory that cannot be written to is an error, not a key that
	// the next start would not know.
	if _, err := LoadMediaKey(filepath.Join(dir, "missing")); err == nil {
		t.Fatal("no error for a data directory that is not there")
	}
}
