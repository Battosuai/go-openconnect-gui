package ui

import (
	"path/filepath"
	"testing"

	"fyne.io/fyne/v2/test"
	"github.com/zalando/go-keyring"

	"github.com/Battosuai/go-openconnect-gui/internal/config"
	"github.com/Battosuai/go-openconnect-gui/internal/helper"
	"github.com/Battosuai/go-openconnect-gui/internal/vpn"
)

func setup(t *testing.T) (*UI, func() config.Config) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(home, ".state"))
	helper.PidFile = filepath.Join(home, "pid")
	keyring.MockInit()
	a := test.NewApp()
	t.Cleanup(a.Quit)
	New(a)
	reload := func() config.Config { return config.Load() }
	return lastUI, reload
}

func TestEditsSaveWithoutConnecting(t *testing.T) {
	u, reload := setup(t)
	test.Type(u.server, "vpn.example.com")
	test.Type(u.user, "alice")
	if c := reload(); c.Current().Server != "vpn.example.com" || c.Current().Username != "alice" {
		t.Fatalf("edits not saved: %+v", c.Current())
	}
	if len(u.cfg.Current().SplitRoutes) != 0 {
		t.Errorf("new profile got default routes: %v", u.cfg.Current().SplitRoutes)
	}
}

func TestProfilesAndLocking(t *testing.T) {
	u, reload := setup(t)
	u.addProfile()
	if c := reload(); len(c.Profiles) != 2 || c.Active != c.Profiles[1].ID {
		t.Fatalf("add: %+v", c)
	}
	u.name.SetText("Work")
	if got := u.picker.Selected; got != "2. Work" {
		t.Errorf("picker label %q", got)
	}
	u.handle(vpn.StatusEvent{Status: vpn.Connected})
	if !u.server.Disabled() || !u.picker.Disabled() || u.connectBtn.Text != "Disconnect" {
		t.Error("form must lock while connected")
	}
	u.handle(vpn.StatusEvent{Status: vpn.Disconnected})
	if u.server.Disabled() || u.connectBtn.Text != "Connect" {
		t.Error("form must unlock after disconnect")
	}
}

func TestPinGoesToConnectingProfile(t *testing.T) {
	u, reload := setup(t)
	first := u.cfg.Active
	u.connectingID = first
	u.addProfile() // selection moves away while connecting
	u.pin("pin-sha256:AAAA")
	c := reload()
	if c.Profiles[c.Index(first)].ServerCert != "pin-sha256:AAAA" || c.Current().ServerCert != "" {
		t.Errorf("pin landed on wrong profile: %+v", c.Profiles)
	}
}

func TestCopyLog(t *testing.T) {
	u, _ := setup(t)
	u.log = nil
	u.appendLog("line one")
	u.appendLog("line two")
	test.Tap(u.logCopy)
	if got := u.app.Clipboard().Content(); got != "line one\nline two" {
		t.Fatalf("clipboard = %q", got)
	}
}
