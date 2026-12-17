package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDefaults(t *testing.T) {
	c := parse("")
	p := c.Current()
	if len(c.Profiles) != 1 || c.Active != p.ID || p.Name != "Default" {
		t.Fatalf("defaults: %+v", c)
	}
	if len(p.SplitRoutes) != 0 {
		t.Errorf("new profiles must not get default routes: %v", p.SplitRoutes)
	}
}

func TestSaveLoad(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))

	file := filepath.Join(home, ".config", AppName, "config.toml")
	os.MkdirAll(filepath.Dir(file), 0o700)
	os.WriteFile(file, []byte(`active = "p2"
auto_connect = false
[[profiles]]
id = "default"
name = "Default"
server = "198.51.100.1"
username = "alice"
[[profiles]]
id = "p2"
name = "Work"
server = "vpn.example.com"
username = "bob"
split_tunnel = true
split_routes = ["10.0.0.0/8"]
`), 0o600)
	c := Load()
	if len(c.Profiles) != 2 || c.Current().Name != "Work" || c.Current().SplitRoutes[0] != "10.0.0.0/8" {
		t.Fatalf("load: %+v", c)
	}

	c.Current().Username = "carol"
	if err := Save(&c); err != nil {
		t.Fatal(err)
	}
	if c2 := Load(); c2.Current().Username != "carol" {
		t.Fatalf("reload: %+v", c2)
	}
}

func TestInvalidActiveFallsBack(t *testing.T) {
	c := parse("active = \"gone\"\n[[profiles]]\nid = \"a\"\n")
	if c.Active != "a" {
		t.Errorf("active = %q", c.Active)
	}
}
