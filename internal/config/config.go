// SPDX-License-Identifier: GPL-3.0-or-later

// Package config reads the server's settings from its environment.
//
// There is no configuration file (docs/08-decisions.md, D17). Everything
// that changes while the server runs lives in the database. The variables
// are listed in docs/02-architecture.md, section 6; this package reads the
// ones the server uses so far.
package config

import (
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"path/filepath"
	"strconv"
	"strings"
)

// Config is what the server needs in order to start.
type Config struct {
	// Listen is the address to listen on, as net.Listen takes it.
	Listen string
	// DataDir holds the database and everything the server rebuilds.
	// Always an absolute path.
	DataDir string
	// Name is the server's name as clients show it. Empty means the
	// machine's host name.
	Name string
	// TMDBKey is the metadata key, which replaces the one an admin sets.
	// Empty means the one an admin sets, if any. It is never logged.
	TMDBKey string
	// Language is the language of titles and descriptions and the country
	// of age ratings, as the provider is asked for them, such as "de-DE"
	// (D120).
	Language string
	// FFprobe and FFmpeg are the paths of ffprobe and ffmpeg. Empty means
	// the ones found on PATH.
	FFprobe string
	FFmpeg  string
	// HWAccel is how the server encodes on a GPU: "auto", "vaapi" or
	// "none" (D50).
	HWAccel string
	// VAAPIDevice is the render device. Always an absolute path.
	VAAPIDevice string
	// TranscodeSlots is how many transcodes run at once, 1 to 16, or 0
	// for auto, the default: as many as the machine keeps up with, at
	// most 16 (D76).
	TranscodeSlots int
	// FFmpegMaxRSSMB is the resident memory above which an ffmpeg child is
	// killed, in megabytes.
	FFmpegMaxRSSMB int
	// SidecarCacheMB caps the files the server extracts from videos, in
	// megabytes: their fonts and subtitle tracks now, and the sidecars
	// with stage 10.
	SidecarCacheMB int
	// LogLevel is the lowest level that is logged.
	LogLevel slog.Level
	// Discovery is whether the server announces itself on the local network
	// (P6; docs/04-api.md, section 3.6).
	Discovery bool
	// UpdateCheck is whether the server asks GitHub once a day for a newer
	// release (D47).
	UpdateCheck bool
	// NightlyBackup is whether the server copies its database into backup/
	// each night, before the walk (D65). The copy before a migration, and
	// the ones an admin asks for, do not depend on it.
	NightlyBackup bool
	// Install is how the server was installed, for the notice of a newer
	// release: InstallService or InstallContainer.
	Install string
	// TrustedProxies are the reverse proxies whose word on a client's
	// address is taken, from X-Forwarded-For: single addresses and ranges
	// that hold proxies only. Empty, the default, takes nobody's (D112).
	TrustedProxies []netip.Prefix
	// FollowLinks is whether a link in a library folder may lead out of it.
	// Off, the default, a link that does is not scanned and not served. A
	// link into the data directory is never followed (D78).
	FollowLinks bool
}

// Defaults, as docs/02-architecture.md, section 6, gives them.
const (
	DefaultListen      = ":8610"
	DefaultDataDir     = "/var/lib/runnel"
	DefaultLanguage    = "en-US"
	DefaultHWAccel     = "auto"
	DefaultVAAPIDevice = "/dev/dri/renderD128"
)

// The ways to install the server (docs/02-architecture.md, section 11):
// the systemd service of deploy/install.sh (D46), the default, and
// Runnel's image (D57), which sets RUNNEL_INSTALL=container.
const (
	InstallService   = "service"
	InstallContainer = "container"
)

// FromEnv reads the configuration through getenv, which is os.Getenv
// outside tests.
func FromEnv(getenv func(string) string) (Config, error) {
	c := Config{
		Listen:         DefaultListen,
		DataDir:        DefaultDataDir,
		Language:       DefaultLanguage,
		HWAccel:        DefaultHWAccel,
		VAAPIDevice:    DefaultVAAPIDevice,
		TranscodeSlots: 0,
		FFmpegMaxRSSMB: 1024,
		SidecarCacheMB: 4096,
		LogLevel:       slog.LevelInfo,
		Discovery:      true,
		UpdateCheck:    true,
		NightlyBackup:  true,
		Install:        InstallService,
	}

	if v := getenv("RUNNEL_LISTEN"); v != "" {
		if _, _, err := net.SplitHostPort(v); err != nil {
			return Config{}, fmt.Errorf("RUNNEL_LISTEN=%q: want host:port or :port: %w", v, err)
		}
		c.Listen = v
	}

	if v := getenv("RUNNEL_DATA"); v != "" {
		c.DataDir = v
	}
	// The SQLite driver reads everything after a '?' in its file name as
	// options, so a data directory cannot contain one.
	if strings.ContainsRune(c.DataDir, '?') {
		return Config{}, fmt.Errorf("RUNNEL_DATA=%q: the path must not contain '?'", c.DataDir)
	}
	abs, err := filepath.Abs(c.DataDir)
	if err != nil {
		return Config{}, fmt.Errorf("RUNNEL_DATA=%q: %w", c.DataDir, err)
	}
	c.DataDir = abs

	c.Name = strings.TrimSpace(getenv("RUNNEL_NAME"))
	c.TMDBKey = strings.TrimSpace(getenv("RUNNEL_TMDB_KEY"))
	if !printable(c.TMDBKey) {
		// The error never holds the key.
		return Config{}, fmt.Errorf("RUNNEL_TMDB_KEY: want TMDB's API read access token or API key: up to 1000 printable characters, without spaces")
	}
	if v := strings.TrimSpace(getenv("RUNNEL_LANGUAGE")); v != "" {
		language, country, _ := strings.Cut(v, "-")
		language, country = strings.ToLower(language), strings.ToUpper(country)
		switch {
		case language == "uk" && country == "UK":
			return Config{}, fmt.Errorf("RUNNEL_LANGUAGE=%q: Ukraine's code is UA: want uk-UA", v)
		case country == "UK":
			return Config{}, fmt.Errorf("RUNNEL_LANGUAGE=%q: the United Kingdom's code is GB: want %s-GB", v, language)
		case !isCode(languages, language) || !isCode(countries, country):
			return Config{}, fmt.Errorf("RUNNEL_LANGUAGE=%q: want a language of ISO 639-1 and a country of ISO 3166-1, such as en-US or de-DE", v)
		}
		c.Language = language + "-" + country
	}
	c.FFprobe = getenv("RUNNEL_FFPROBE")
	c.FFmpeg = getenv("RUNNEL_FFMPEG")

	if v := getenv("RUNNEL_HWACCEL"); v != "" {
		switch v = strings.ToLower(v); v {
		case "auto", "vaapi", "none":
			c.HWAccel = v
		default:
			return Config{}, fmt.Errorf("RUNNEL_HWACCEL=%q: want auto, vaapi or none", v)
		}
	}
	if v := getenv("RUNNEL_VAAPI_DEVICE"); v != "" {
		if !filepath.IsAbs(v) {
			return Config{}, fmt.Errorf("RUNNEL_VAAPI_DEVICE=%q: want an absolute path, such as %s", v, DefaultVAAPIDevice)
		}
		c.VAAPIDevice = filepath.Clean(v)
	}
	if v := getenv("RUNNEL_TRANSCODE_SLOTS"); v != "" && !strings.EqualFold(v, "auto") {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 16 {
			return Config{}, fmt.Errorf("RUNNEL_TRANSCODE_SLOTS=%q: want auto, or a number from 1 to 16", v)
		}
		c.TranscodeSlots = n
	}
	if v := getenv("RUNNEL_FFMPEG_MAX_RSS_MB"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 64 || n > 65536 {
			return Config{}, fmt.Errorf("RUNNEL_FFMPEG_MAX_RSS_MB=%q: want a number of megabytes from 64 to 65536", v)
		}
		c.FFmpegMaxRSSMB = n
	}
	if v := getenv("RUNNEL_SIDECAR_CACHE_MB"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 64 || n > 1<<20 {
			return Config{}, fmt.Errorf("RUNNEL_SIDECAR_CACHE_MB=%q: want a number of megabytes from 64 to 1048576", v)
		}
		c.SidecarCacheMB = n
	}

	if v := getenv("RUNNEL_LOG"); v != "" {
		switch strings.ToLower(v) {
		case "debug":
			c.LogLevel = slog.LevelDebug
		case "info":
			c.LogLevel = slog.LevelInfo
		case "warn":
			c.LogLevel = slog.LevelWarn
		case "error":
			c.LogLevel = slog.LevelError
		default:
			return Config{}, fmt.Errorf("RUNNEL_LOG=%q: want debug, info, warn or error", v)
		}
	}

	if v := getenv("RUNNEL_DISCOVERY"); v != "" {
		switch strings.ToLower(v) {
		case "on":
			c.Discovery = true
		case "off":
			c.Discovery = false
		default:
			return Config{}, fmt.Errorf("RUNNEL_DISCOVERY=%q: want on or off", v)
		}
	}

	if v := getenv("RUNNEL_UPDATE_CHECK"); v != "" {
		switch strings.ToLower(v) {
		case "on":
			c.UpdateCheck = true
		case "off":
			c.UpdateCheck = false
		default:
			return Config{}, fmt.Errorf("RUNNEL_UPDATE_CHECK=%q: want on or off", v)
		}
	}

	if v := getenv("RUNNEL_NIGHTLY_BACKUP"); v != "" {
		switch strings.ToLower(v) {
		case "on":
			c.NightlyBackup = true
		case "off":
			c.NightlyBackup = false
		default:
			return Config{}, fmt.Errorf("RUNNEL_NIGHTLY_BACKUP=%q: want on or off", v)
		}
	}

	if v := getenv("RUNNEL_INSTALL"); v != "" {
		switch strings.ToLower(v) {
		case InstallService, InstallContainer:
			c.Install = strings.ToLower(v)
		default:
			return Config{}, fmt.Errorf("RUNNEL_INSTALL=%q: want %s or %s", v, InstallService, InstallContainer)
		}
	}

	if v := getenv("RUNNEL_FOLLOW_LINKS"); v != "" {
		switch strings.ToLower(v) {
		case "on", "1":
			c.FollowLinks = true
		case "off", "0":
			c.FollowLinks = false
		default:
			return Config{}, fmt.Errorf("RUNNEL_FOLLOW_LINKS=%q: want on or off", v)
		}
	}

	if c.TrustedProxies, err = proxies(getenv("RUNNEL_TRUSTED_PROXIES")); err != nil {
		return Config{}, err
	}

	return c, nil
}

// proxies reads a list of addresses and CIDR ranges, separated by commas. An
// IPv4 address written as an IPv6 one is refused in a range: a client's
// address is compared as IPv4, which such a range would never hold.
func proxies(list string) ([]netip.Prefix, error) {
	var out []netip.Prefix
	for _, v := range strings.Split(list, ",") {
		if v = strings.TrimSpace(v); v == "" {
			continue
		}
		p, err := netip.ParsePrefix(v)
		if ip, aerr := netip.ParseAddr(v); aerr == nil && ip.Zone() == "" {
			ip = ip.Unmap()
			p, err = netip.PrefixFrom(ip, ip.BitLen()), nil
		}
		if err == nil && p.Bits() == 0 {
			return nil, fmt.Errorf("RUNNEL_TRUSTED_PROXIES: %q is every address there is, so that each client could choose the one it is counted under: name the proxies only", v)
		}
		if err != nil || p.Addr().Is4In6() {
			return nil, fmt.Errorf("RUNNEL_TRUSTED_PROXIES: %q: want addresses and ranges separated by commas, such as 127.0.0.1,192.0.2.0/24", v)
		}
		out = append(out, p.Masked())
	}
	return out, nil
}

// printable reports whether a key, if set, has the form of TMDB's
// credentials (docs/04-api.md, section 8.1).
func printable(key string) bool {
	if len(key) > 1000 {
		return false
	}
	for _, r := range key {
		if r <= ' ' || r > '~' {
			return false
		}
	}
	return true
}
