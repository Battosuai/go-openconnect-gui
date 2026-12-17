// Package preflight runs the system checks behind `--check` and the
// Preflight button.
package preflight

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/Battosuai/go-openconnect-gui/internal/config"
	"github.com/Battosuai/go-openconnect-gui/internal/helper"
	"github.com/Battosuai/go-openconnect-gui/internal/secrets"
	"github.com/Battosuai/go-openconnect-gui/internal/split"
	"github.com/Battosuai/go-openconnect-gui/internal/vpn"
)

type Check struct {
	Name   string
	OK     bool
	Detail string
}

func Run(cfg config.Config) []Check {
	return []Check{checkHelper(), checkSudo(), checkKeyring(cfg), checkLauncher(),
		checkProfile(cfg), checkSplit(cfg), checkConfigDir()}
}

// SudoOK: can the helper run without a password? Decides whether the Setup
// card is shown.
func SudoOK() bool {
	return exec.Command(vpn.Sudo, "-n", helper.Path, "--version").Run() == nil
}

// rootOnly: path is owned by root and nobody else can write it. A helper
// the user could replace would turn the sudoers rule into full root.
func rootOnly(path string) error {
	st, err := os.Stat(path)
	if err != nil {
		return err
	}
	if s, ok := st.Sys().(*syscall.Stat_t); ok && s.Uid != 0 {
		return fmt.Errorf("%s is not owned by root", path)
	}
	if st.Mode().Perm()&0o022 != 0 {
		return fmt.Errorf("%s is writable by group or others", path)
	}
	return nil
}

func checkHelper() Check {
	c := Check{Name: "helper installed"}
	// The file and every directory above it: a user-writable parent would
	// let the helper be swapped out by renaming.
	for p := helper.Path; ; p = filepath.Dir(p) {
		if err := rootOnly(p); err != nil {
			c.Detail = err.Error() + " — reinstall with install.sh"
			return c
		}
		if p == "/" {
			break
		}
	}
	c.OK, c.Detail = true, helper.Path+" (root-owned)"
	return c
}

func checkSudo() Check {
	c := Check{Name: "sudoers rule"}
	out, err := exec.Command(vpn.Sudo, "-n", helper.Path, "--version").CombinedOutput()
	s := strings.TrimSpace(string(out))
	switch {
	case err == nil && strings.Contains(s, "openconnect not found"):
		c.Detail = "helper works, but openconnect is not installed"
	case err == nil:
		c.OK, c.Detail = true, "helper runs without a password: "+s
	case strings.Contains(s, "password is required"):
		c.Detail = "sudoers rule not set up — see Setup in the app"
	default:
		c.Detail = "sudo -n failed: " + s
	}
	return c
}

func checkKeyring(cfg config.Config) Check {
	d, err := secrets.Probe(cfg.Active)
	if err != nil {
		return Check{"password keyring", false, err.Error()}
	}
	return Check{"password keyring", true, d}
}

// App launchers list .desktop entries, not binaries.
func checkLauncher() Check {
	const name = "go-openconnect-gui.desktop"
	var dirs []string
	if d := os.Getenv("XDG_DATA_HOME"); d != "" {
		dirs = append(dirs, d)
	} else if h, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(h, ".local/share"))
	}
	if d := os.Getenv("XDG_DATA_DIRS"); d != "" {
		dirs = append(dirs, strings.Split(d, ":")...)
	}
	dirs = append(dirs, "/usr/local/share", "/usr/share")
	for _, d := range dirs {
		p := filepath.Join(d, "applications", name)
		if _, err := os.Stat(p); err == nil {
			return Check{"launcher entry", true, p}
		}
	}
	return Check{"launcher entry", false, name + " not found — install with install.sh"}
}

func checkProfile(cfg config.Config) Check {
	p := cfg.Current()
	suffix := ""
	if n := len(cfg.Profiles) - 1; n > 0 {
		suffix = fmt.Sprintf(" (+%d other profile(s))", n)
	}
	if !p.Ready() {
		return Check{"profile configured", false, p.Label() + ": server and/or username not set yet" + suffix}
	}
	if err := (helper.ConnectArgs{Server: p.Server, User: p.Username}).Validate(); err != nil {
		return Check{"profile configured", false, err.Error()}
	}
	return Check{"profile configured", true, fmt.Sprintf("%s: %s as %s%s", p.Label(), p.Server, p.Username, suffix)}
}

func checkSplit(cfg config.Config) Check {
	p := cfg.Current()
	script := helper.VpncScript()
	if !p.SplitTunnel {
		return Check{"split tunnel", true, "off — all traffic uses the VPN"}
	}
	if script == "" {
		return Check{"split tunnel", false, "on, but vpnc-script was not found — install vpnc-script (Arch: vpnc)"}
	}
	routes := p.Routes()
	if len(routes) == 0 {
		return Check{"split tunnel", false, "on, but the route list is empty"}
	}
	var bad []string
	for _, r := range routes {
		if _, err := split.ParseEntry(r); err != nil {
			bad = append(bad, err.Error())
		}
	}
	if len(bad) > 0 {
		return Check{"split tunnel", false, "invalid entries: " + strings.Join(bad, "; ")}
	}
	return Check{"split tunnel", true, fmt.Sprintf("on — %d entries via %s", len(routes), script)}
}

func checkConfigDir() Check {
	d, err := config.Dir()
	if err == nil {
		err = os.MkdirAll(d, 0o700)
	}
	if err != nil {
		return Check{"config directory", false, err.Error()}
	}
	return Check{"config directory", true, d}
}
