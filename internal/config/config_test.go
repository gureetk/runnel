// SPDX-License-Identifier: GPL-3.0-or-later

package config

import (
	"fmt"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
)

func env(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDefaults(t *testing.T) {
	c, err := FromEnv(env(nil))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != ":8610" || c.DataDir != "/var/lib/runnel" || c.Name != "" || c.LogLevel != slog.LevelInfo ||
		c.HWAccel != "auto" || c.VAAPIDevice != "/dev/dri/renderD128" || c.TranscodeSlots != 0 || c.FFmpegMaxRSSMB != 1024 || c.SidecarCacheMB != 4096 || !c.Discovery || !c.UpdateCheck || !c.NightlyBackup || c.FollowLinks {
		t.Fatalf("defaults: %+v", c)
	}
}

func TestValues(t *testing.T) {
	c, err := FromEnv(env(map[string]string{
		"RUNNEL_LISTEN":            "127.0.0.1:9000",
		"RUNNEL_DATA":              "relative/data",
		"RUNNEL_NAME":              "  Upstairs ",
		"RUNNEL_LOG":               "DEBUG",
		"RUNNEL_HWACCEL":           "None",
		"RUNNEL_VAAPI_DEVICE":      "/dev/dri/renderD129/",
		"RUNNEL_TRANSCODE_SLOTS":   "2",
		"RUNNEL_FFMPEG_MAX_RSS_MB": "512",
		"RUNNEL_SIDECAR_CACHE_MB":  "256",
		"RUNNEL_TMDB_KEY":          " an-invented-key-0123 ",
		"RUNNEL_DISCOVERY":         "OFF",
		"RUNNEL_LANGUAGE":          " DE-de ",
		"RUNNEL_UPDATE_CHECK":      "Off",
		"RUNNEL_NIGHTLY_BACKUP":    "Off",
		"RUNNEL_INSTALL":           "Container",
	}))
	if err != nil {
		t.Fatal(err)
	}
	if c.Listen != "127.0.0.1:9000" {
		t.Errorf("Listen = %q", c.Listen)
	}
	if !filepath.IsAbs(c.DataDir) || !strings.HasSuffix(c.DataDir, "relative/data") {
		t.Errorf("DataDir = %q, want an absolute path ending in relative/data", c.DataDir)
	}
	if c.Name != "Upstairs" {
		t.Errorf("Name = %q", c.Name)
	}
	if c.TMDBKey != "an-invented-key-0123" {
		t.Errorf("TMDBKey = %q", c.TMDBKey)
	}
	if c.Language != "de-DE" {
		t.Errorf("Language = %q", c.Language)
	}
	if c.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %v", c.LogLevel)
	}
	if c.Discovery {
		t.Error("Discovery is on with RUNNEL_DISCOVERY=OFF")
	}
	if c.UpdateCheck {
		t.Error("UpdateCheck is on with RUNNEL_UPDATE_CHECK=Off")
	}
	if c.NightlyBackup {
		t.Error("NightlyBackup is on with RUNNEL_NIGHTLY_BACKUP=Off")
	}
	if c.Install != InstallContainer {
		t.Errorf("Install = %q with RUNNEL_INSTALL=Container", c.Install)
	}
	if c.HWAccel != "none" || c.VAAPIDevice != "/dev/dri/renderD129" || c.TranscodeSlots != 2 || c.FFmpegMaxRSSMB != 512 || c.SidecarCacheMB != 256 {
		t.Errorf("HWAccel = %q, VAAPIDevice = %q", c.HWAccel, c.VAAPIDevice)
	}
}

// TestTranscodeSlots: auto, the default, lets the machine decide (0); a
// number set keeps its meaning, from 1 to 16 (D76).
func TestTranscodeSlots(t *testing.T) {
	for v, want := range map[string]int{"": 0, "auto": 0, "Auto": 0, "1": 1, "16": 16} {
		c, err := FromEnv(env(map[string]string{"RUNNEL_TRANSCODE_SLOTS": v}))
		if err != nil || c.TranscodeSlots != want {
			t.Errorf("RUNNEL_TRANSCODE_SLOTS=%q: %d, %v; want %d", v, c.TranscodeSlots, err, want)
		}
	}
}

// TestFollowLinks: links that leave a library folder are not followed
// unless the setting says on, or 1 (D78).
func TestFollowLinks(t *testing.T) {
	for v, want := range map[string]bool{"": false, "off": false, "Off": false, "0": false, "on": true, "On": true, "1": true} {
		c, err := FromEnv(env(map[string]string{"RUNNEL_FOLLOW_LINKS": v}))
		if err != nil || c.FollowLinks != want {
			t.Errorf("RUNNEL_FOLLOW_LINKS=%q: %v, %v; want %v", v, c.FollowLinks, err, want)
		}
	}
}

// TestTrustedProxies: addresses and ranges, and none by default (D112).
func TestTrustedProxies(t *testing.T) {
	for v, want := range map[string]string{
		"":                         "[]",
		" , ":                      "[]",
		"127.0.0.1":                "[127.0.0.1/32]",
		"127.0.0.1, ::1,":          "[127.0.0.1/32 ::1/128]",
		"192.0.2.7/24":             "[192.0.2.0/24]",
		"2001:db8::/64,192.0.2.70": "[2001:db8::/64 192.0.2.70/32]",
		"::ffff:192.0.2.70":        "[192.0.2.70/32]",
	} {
		c, err := FromEnv(env(map[string]string{"RUNNEL_TRUSTED_PROXIES": v}))
		if got := fmt.Sprint(c.TrustedProxies); err != nil || got != want {
			t.Errorf("RUNNEL_TRUSTED_PROXIES=%q: %s, %v; want %s", v, got, err, want)
		}
	}
}

func TestRejects(t *testing.T) {
	for _, m := range []map[string]string{
		{"RUNNEL_LISTEN": "8610"},
		{"RUNNEL_LOG": "loud"},
		{"RUNNEL_DATA": "/srv/what?"},
		{"RUNNEL_HWACCEL": "qsv"},
		{"RUNNEL_VAAPI_DEVICE": "renderD128"},
		{"RUNNEL_TRANSCODE_SLOTS": "0"},
		{"RUNNEL_TRANSCODE_SLOTS": "two"},
		{"RUNNEL_TRANSCODE_SLOTS": "17"},
		{"RUNNEL_TRANSCODE_SLOTS": "automatic"},
		{"RUNNEL_FFMPEG_MAX_RSS_MB": "10"},
		{"RUNNEL_SIDECAR_CACHE_MB": "1"},
		{"RUNNEL_TMDB_KEY": "an invented key"},
		{"RUNNEL_DISCOVERY": "yes"},
		{"RUNNEL_UPDATE_CHECK": "daily"},
		{"RUNNEL_LANGUAGE": "de"},
		{"RUNNEL_LANGUAGE": "de_DE"},
		{"RUNNEL_LANGUAGE": "deu-DE"},
		{"RUNNEL_LANGUAGE": "de-DE-x"},
		{"RUNNEL_LANGUAGE": "d3-DE"},
		{"RUNNEL_LANGUAGE": "en-UK"},
		{"RUNNEL_LANGUAGE": "uk-UK"},
		{"RUNNEL_LANGUAGE": "en-EN"},
		{"RUNNEL_LANGUAGE": "cn-CN"},
		{"RUNNEL_LANGUAGE": "s -SE"},
		{"RUNNEL_NIGHTLY_BACKUP": "0"},
		{"RUNNEL_INSTALL": "docker"},
		{"RUNNEL_FOLLOW_LINKS": "yes"},
		{"RUNNEL_TRUSTED_PROXIES": "proxy.example"},
		{"RUNNEL_TRUSTED_PROXIES": "192.0.2.1 192.0.2.2"},
		{"RUNNEL_TRUSTED_PROXIES": "127.0.0.1,192.0.2.0/33"},
		{"RUNNEL_TRUSTED_PROXIES": "192.0.2.1:8080"},
		{"RUNNEL_TRUSTED_PROXIES": "fe80::1%eth0"},
		{"RUNNEL_TRUSTED_PROXIES": "::ffff:192.0.2.0/120"},
		{"RUNNEL_TRUSTED_PROXIES": "0.0.0.0/0"},
		{"RUNNEL_TRUSTED_PROXIES": "127.0.0.1,::/0"},
	} {
		_, err := FromEnv(env(m))
		if err == nil {
			t.Errorf("%v: no error", m)
		} else if strings.Contains(err.Error(), "invented") {
			t.Errorf("the error holds the key: %v", err)
		}
	}
}

// TestLanguageCodes: a code that no standard has is refused, since TMDB
// would have no text or no age rating of it, and the one that is often
// written for the United Kingdom is told apart.
func TestLanguageCodes(t *testing.T) {
	for _, v := range []string{"en-US", "en-GB", "uk-UA", "zh-HK", "da-DK", "aa-AD", "zu-ZW"} {
		if c, err := FromEnv(env(map[string]string{"RUNNEL_LANGUAGE": v})); err != nil || c.Language != v {
			t.Errorf("%s: %q, %v", v, c.Language, err)
		}
	}
	if _, err := FromEnv(env(map[string]string{"RUNNEL_LANGUAGE": "en-uk"})); err == nil || !strings.Contains(err.Error(), "want en-GB") {
		t.Errorf("en-uk: %v", err)
	}
	if n, m := len(strings.Fields(languages)), len(strings.Fields(countries)); n != 184 || m != 249 {
		t.Errorf("%d languages and %d countries", n, m)
	}
}
