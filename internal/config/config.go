// Package config stores user settings, cookies and runtime paths for ncmpv.
package config

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

const (
	defaultQuality = "exhigh"
	defaultVolume  = 80
)

// Version is the application version. It can be overridden at build time via
// -ldflags "-X github.com/shawnfeng0/ncmpv/internal/config.Version=..."
var Version = "0.2.0"

// Config is the persistent user configuration.
type Config struct {
	Quality  string            `json:"quality"`
	Volume   int               `json:"volume"`
	MPVPath  string            `json:"mpv_path"`
	UserID   int64             `json:"user_id,omitempty"`
	Nickname string            `json:"nickname,omitempty"`
	Cookies  map[string]string `json:"cookies,omitempty"`
}

// Dir returns the configuration directory.
func Dir() string {
	if d := os.Getenv("NCMPV_CONFIG_DIR"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_CONFIG_HOME"); d != "" {
		return filepath.Join(d, "ncmpv")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".config", "ncmpv")
}

// StateDir returns the directory used for daemon state and logs.
func StateDir() string {
	if d := os.Getenv("NCMPV_STATE_DIR"); d != "" {
		return d
	}
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, "ncmpv")
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".local", "state", "ncmpv")
}

// SocketPath returns the Unix socket used to talk to the daemon.
func SocketPath() string {
	if p := os.Getenv("NCMPV_SOCKET"); p != "" {
		return p
	}
	if d := os.Getenv("XDG_RUNTIME_DIR"); d != "" {
		return filepath.Join(d, "ncmpv.sock")
	}
	return filepath.Join(os.TempDir(), fmt.Sprintf("ncmpv-%d.sock", os.Getuid()))
}

// StatePath returns the file used to persist the playback queue.
func StatePath() string { return filepath.Join(StateDir(), "state.json") }

// LogPath returns the daemon log file.
func LogPath() string { return filepath.Join(StateDir(), "daemon.log") }

func (c *Config) path() string { return filepath.Join(Dir(), "config.json") }

// Load reads the configuration, creating a default one if needed.
func Load() (*Config, error) {
	c := &Config{
		Quality: defaultQuality,
		Volume:  defaultVolume,
		MPVPath: "mpv",
		Cookies: map[string]string{},
	}
	data, err := os.ReadFile(c.path())
	if err != nil {
		if os.IsNotExist(err) {
			return c, nil
		}
		return nil, err
	}
	if err := json.Unmarshal(data, c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", c.path(), err)
	}
	c.normalize()
	return c, nil
}

// Save writes the configuration atomically with 0600 permissions.
func (c *Config) Save() error {
	c.normalize()
	if err := os.MkdirAll(Dir(), 0o700); err != nil {
		return err
	}
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return writeFileAtomic(c.path(), data)
}

func (c *Config) normalize() {
	if c.Quality == "" {
		c.Quality = defaultQuality
	}
	if !ValidQuality(c.Quality) {
		c.Quality = defaultQuality
	}
	if c.Volume < 0 {
		c.Volume = 0
	}
	if c.Volume > 100 {
		c.Volume = 100
	}
	if c.MPVPath == "" {
		c.MPVPath = "mpv"
	}
	if c.Cookies == nil {
		c.Cookies = map[string]string{}
	}
}

// Set updates one supported configuration key.
func (c *Config) Set(key, value string) error {
	switch key {
	case "quality":
		if !ValidQuality(value) {
			return fmt.Errorf("invalid quality %q (available: standard, higher, exhigh, lossless, hires, jymaster)", value)
		}
		c.Quality = value
	case "volume":
		n, err := strconv.Atoi(value)
		if err != nil || n < 0 || n > 100 {
			return fmt.Errorf("volume must be an integer between 0 and 100")
		}
		c.Volume = n
	case "mpv_path":
		if value == "" {
			return fmt.Errorf("mpv_path cannot be empty")
		}
		c.MPVPath = value
	default:
		return fmt.Errorf("unknown config key %q", key)
	}
	return c.Save()
}

// Get returns one configuration value as a string.
func (c *Config) Get(key string) (string, error) {
	switch key {
	case "quality":
		return c.Quality, nil
	case "volume":
		return strconv.Itoa(c.Volume), nil
	case "mpv_path":
		return c.MPVPath, nil
	}
	return "", fmt.Errorf("unknown config key %q", key)
}

// ValidQuality reports whether the given stream quality is supported.
func ValidQuality(q string) bool {
	switch q {
	case "standard", "higher", "exhigh", "lossless", "hires", "jymaster":
		return true
	}
	return false
}

// HasLogin reports whether a MUSIC_U cookie is present.
func (c *Config) HasLogin() bool { return c.Cookies["MUSIC_U"] != "" }

// ClearCookies removes all saved login cookies and cached account metadata.
func (c *Config) ClearCookies() {
	c.Cookies = map[string]string{}
	c.UserID = 0
	c.Nickname = ""
}

// writeFileAtomic writes data to path via a temporary file and rename.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		return err
	}
	if _, err := f.Write(data); err != nil {
		f.Close()
		return err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}
