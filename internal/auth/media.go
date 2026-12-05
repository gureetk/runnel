// SPDX-License-Identifier: GPL-3.0-or-later

package auth

import (
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// A media token is what an address carries as ?t=, for a player that
// cannot send a header (docs/04-api.md, sections 1 and 3.5; D62). It reads
// media and does nothing else, for one person on one device, for
// MediaTokenLife.
//
// The server stores none. A media token names the device's own token by
// its id, says when it ends, and is signed with a key that only the
// server holds, over those two and over the hash that the device's token
// is stored as:
//
//	rm_ base64url( id: 8 bytes | ends: 8 bytes, Unix ms | HMAC-SHA-256: 32 bytes )
//
// So a media token is checked against the device's row. It ends when that
// row goes, as it does when the device is signed out or signs in again;
// an id that a put-back database gave to another token signs nothing,
// since that token's hash is another; and neither the key without the
// database nor the database without the key makes one.

// MediaTokenPrefix starts every media token.
const MediaTokenPrefix = "rm_"

// MediaTokenLife is how long a media token is good for (D62: to confirm in
// use).
const MediaTokenLife = 12 * time.Hour

const (
	mediaKeyLen     = 32
	mediaPayloadLen = 8 + 8 + sha256.Size
	// mediaTokenLen is the prefix and 48 bytes as 64 characters: base64
	// without padding, which 48 bytes fill exactly.
	mediaTokenLen = len(MediaTokenPrefix) + mediaPayloadLen/3*4
	// mediaTokenDomain keeps the signature from meaning anything elsewhere.
	mediaTokenDomain = "runnel media token v1\x00"
)

// MediaToken is a media token as read from an address. Nothing in it is to
// be believed until Signed has said so.
type MediaToken struct {
	TokenID int64 // the id of the device's token
	Ends    int64 // Unix milliseconds
	mac     [sha256.Size]byte
}

// NewMediaKey makes a key for signing media tokens.
func NewMediaKey() []byte {
	key := make([]byte, mediaKeyLen)
	if _, err := rand.Read(key); err != nil {
		panic("auth: no randomness: " + err.Error())
	}
	return key
}

// mediaMAC signs a device's token id, the end, and the hash the device's
// token is stored as. Every part has a fixed length, so no two inputs
// make the same message.
func mediaMAC(key []byte, tokenID, ends int64, tokenHash []byte) []byte {
	var head [16]byte
	binary.BigEndian.PutUint64(head[:8], uint64(tokenID))
	binary.BigEndian.PutUint64(head[8:], uint64(ends))
	h := hmac.New(sha256.New, key)
	h.Write([]byte(mediaTokenDomain))
	h.Write(head[:])
	h.Write(tokenHash)
	return h.Sum(nil)
}

// NewMediaToken makes a media token for the device whose token has this id
// and is stored as this hash, good until ends.
func NewMediaToken(key []byte, tokenID int64, tokenHash []byte, ends time.Time) string {
	var payload [mediaPayloadLen]byte
	binary.BigEndian.PutUint64(payload[:8], uint64(tokenID))
	binary.BigEndian.PutUint64(payload[8:16], uint64(ends.UnixMilli()))
	copy(payload[16:], mediaMAC(key, tokenID, ends.UnixMilli(), tokenHash))
	return MediaTokenPrefix + base64.RawURLEncoding.EncodeToString(payload[:])
}

// ParseMediaToken reads a media token's parts, and reports false for what
// cannot be one. It checks the shape only: the caller checks the end, and
// the signature with Signed.
func ParseMediaToken(s string) (MediaToken, bool) {
	if len(s) != mediaTokenLen || !strings.HasPrefix(s, MediaTokenPrefix) {
		return MediaToken{}, false
	}
	body := s[len(MediaTokenPrefix):]
	// The decoder passes over line ends, so the alphabet is checked here:
	// one token has one spelling.
	for i := 0; i < len(body); i++ {
		c := body[i]
		if !(c >= 'A' && c <= 'Z' || c >= 'a' && c <= 'z' || c >= '0' && c <= '9' || c == '-' || c == '_') {
			return MediaToken{}, false
		}
	}
	var payload [mediaPayloadLen]byte
	if n, err := base64.RawURLEncoding.Strict().Decode(payload[:], []byte(body)); err != nil || n != mediaPayloadLen {
		return MediaToken{}, false
	}
	m := MediaToken{
		TokenID: int64(binary.BigEndian.Uint64(payload[:8])),
		Ends:    int64(binary.BigEndian.Uint64(payload[8:16])),
	}
	copy(m.mac[:], payload[16:])
	if m.TokenID <= 0 || m.Ends <= 0 {
		return MediaToken{}, false
	}
	return m, true
}

// Signed reports whether this server made the media token for the device
// whose token is stored as tokenHash. It takes as long for a wrong
// signature as for a right one.
func (m MediaToken) Signed(key, tokenHash []byte) bool {
	if len(key) != mediaKeyLen || len(tokenHash) != sha256.Size {
		return false
	}
	return hmac.Equal(m.mac[:], mediaMAC(key, m.TokenID, m.Ends, tokenHash))
}

// MediaKeyFile is the name of the key that signs media tokens, in the data
// directory.
const MediaKeyFile = "media.key"

// LoadMediaKey reads the key that signs media tokens from media.key in
// dataDir, and makes the file, readable by the server's own user only,
// when it is not there or does not hold a key. The key is kept in a file
// and not in the database, so that a copy of the database signs nothing.
// It outlives a restart, so that a media token does too. Deleting the file
// ends every media token: the server makes a new key at its next start
// (docs/02-architecture.md, sections 7 and 10).
func LoadMediaKey(dataDir string) ([]byte, error) {
	path := filepath.Join(dataDir, MediaKeyFile)
	if b, err := os.ReadFile(path); err == nil {
		if key, err := hex.DecodeString(strings.TrimSpace(string(b))); err == nil && len(key) == mediaKeyLen {
			// A file that was copied back with wider permissions is the
			// owner's alone again.
			_ = os.Chmod(path, 0o600)
			return key, nil
		}
	}
	key := NewMediaKey()
	tmp, err := os.CreateTemp(dataDir, ".media.key-*")
	if err != nil {
		return nil, fmt.Errorf("auth: media key: %w", err)
	}
	defer os.Remove(tmp.Name()) // a no-op once renamed
	if err := tmp.Chmod(0o600); err != nil {
		tmp.Close()
		return nil, fmt.Errorf("auth: media key: %w", err)
	}
	if _, err := tmp.WriteString(hex.EncodeToString(key) + "\n"); err != nil {
		tmp.Close()
		return nil, fmt.Errorf("auth: media key: %w", err)
	}
	if err := tmp.Close(); err != nil {
		return nil, fmt.Errorf("auth: media key: %w", err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return nil, fmt.Errorf("auth: media key: %w", err)
	}
	return key, nil
}
