// Package config stores profiles in a TOML file.
package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

const AppName = "go-openconnect-gui"

type Profile struct {
	ID           string   `toml:"id"`
	Name         string   `toml:"name"`
	Server       string   `toml:"server"`
	Username     string   `toml:"username"`
	SavePassword bool     `toml:"save_password"`
	ServerCert   string   `toml:"servercert"`
	SplitTunnel  bool     `toml:"split_tunnel"`
	SplitRoutes  []string `toml:"split_routes"`
}

func NewProfile(name string) Profile {
	return Profile{ID: "p" + strconv.FormatInt(time.Now().UnixNano(), 36), Name: name}
}

func (p Profile) Ready() bool {
	return strings.TrimSpace(p.Server) != "" && strings.TrimSpace(p.Username) != ""
}

// Label is the name shown in lists; never empty.
func (p Profile) Label() string {
	if n := strings.TrimSpace(p.Name); n != "" {
		return n
	}
	if s := strings.TrimSpace(p.Server); s != "" {
		return s
	}
	return "Unnamed profile"
}

// Routes is the non-blank split-tunnel entries.
func (p Profile) Routes() []string {
	var out []string
	for _, r := range p.SplitRoutes {
		if strings.TrimSpace(r) != "" {
			out = append(out, r)
		}
	}
	return out
}

type Config struct {
	Active      string    `toml:"active"`
	AutoConnect bool      `toml:"auto_connect"`
	Profiles    []Profile `toml:"profiles"`
}

// normalize guarantees at least one profile and a valid Active id. The
// fixed id keeps the keyring account stable before the first save.
func (c *Config) normalize() {
	if len(c.Profiles) == 0 {
		c.Profiles = []Profile{{ID: "default", Name: "Default"}}
	}
	if c.Index(c.Active) < 0 {
		c.Active = c.Profiles[0].ID
	}
}

// Index of the profile with id, or -1.
func (c *Config) Index(id string) int {
	for i, p := range c.Profiles {
		if p.ID == id {
			return i
		}
	}
	return -1
}

// Current is the active profile (always exists after load).
func (c *Config) Current() *Profile {
	i := c.Index(c.Active)
	if i < 0 {
		i = 0
	}
	return &c.Profiles[i]
}

func parse(text string) Config {
	var c Config
	if _, err := toml.Decode(text, &c); err != nil {
		c = Config{}
	}
	c.normalize()
	return c
}

func Dir() (string, error) {
	d, err := os.UserConfigDir()
	return filepath.Join(d, AppName), err
}

func path() (string, error) {
	d, err := Dir()
	return filepath.Join(d, "config.toml"), err
}

// StateDir holds the openconnect log: $XDG_STATE_HOME or ~/.local/state.
func StateDir() string {
	home, _ := os.UserHomeDir()
	if d := os.Getenv("XDG_STATE_HOME"); d != "" {
		return filepath.Join(d, AppName)
	}
	return filepath.Join(home, ".local/state", AppName)
}

func LogPath() string { return filepath.Join(StateDir(), "openconnect.log") }

// Load reads the config, or returns defaults when there is none yet.
func Load() Config {
	if p, err := path(); err == nil {
		if b, err := os.ReadFile(p); err == nil {
			return parse(string(b))
		}
	}
	return parse("")
}

// Save writes atomically (temp file + rename), so a crash mid-write never
// leaves a truncated config.
func Save(c *Config) error {
	p, err := path()
	if err != nil {
		return fmt.Errorf("no config directory: %w", err)
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(p), ".config-*.toml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	if err := toml.NewEncoder(f).Encode(c); err != nil {
		f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	return os.Rename(f.Name(), p)
}
