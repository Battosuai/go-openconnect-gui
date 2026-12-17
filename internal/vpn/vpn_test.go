package vpn

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/Battosuai/go-openconnect-gui/internal/helper"
)

func TestLineDetection(t *testing.T) {
	if !isConnected("CSTP connected. DPD 30, Keepalive 10") || isConnected("Establishing DTLS connection") {
		t.Error("isConnected")
	}
	if !isCertQuestion("Enter 'yes' to accept, 'no' to abort; anything else to view: ") ||
		isCertQuestion(`Certificate from VPN server "198.51.100.1" failed verification.`) {
		t.Error("isCertQuestion")
	}
	if got := extractServerCert("\t--servercert pin-sha256:AbC123+/xyz="); got != "pin-sha256:AbC123+/xyz=" {
		t.Errorf("extractServerCert: %q", got)
	}
	if extractServerCert("--servercert ") != "" || extractServerCert("To trust this server in future") != "" {
		t.Error("extractServerCert false positive")
	}
	if got := extractMismatch("Server SSL certificate didn't match: pin-sha256:NEW="); got != "pin-sha256:NEW=" {
		t.Errorf("extractMismatch: %q", got)
	}
}

// The real openconnect order: reason and fingerprint lines, then the
// question without a newline while it waits. The UI must get one question
// carrying both, and nothing must be answered automatically.
func TestCertQuestionFromPartialLine(t *testing.T) {
	log := filepath.Join(t.TempDir(), "log")
	os.WriteFile(log, []byte("Certificate from VPN server \"vpn\" failed verification.\n"+
		"Reason: signer not found\n"+
		"To trust this server in future, perhaps add this to your command line:\n"+
		"    --servercert pin-sha256:AAAABBBB=\n"+
		"Enter 'yes' to accept, 'no' to abort; anything else to view: "), 0o600)
	m := &Manager{events: make(chan any, 64), logPath: log}
	m.openTail(0)
	m.drain()
	m.drain() // second pass must not ask again
	var qs []CertQuestion
	for len(m.events) > 0 {
		if q, ok := (<-m.events).(CertQuestion); ok {
			qs = append(qs, q)
		}
	}
	if len(qs) != 1 || qs[0].Fingerprint != "pin-sha256:AAAABBBB=" || qs[0].Reason != "signer not found" {
		t.Fatalf("questions: %+v", qs)
	}
}

// Without the helper, connect must not spawn sudo and must point to Setup.
func TestMissingHelper(t *testing.T) {
	dir := t.TempDir()
	helper.Path, helper.PidFile = filepath.Join(dir, "no-helper"), filepath.Join(dir, "pid")
	m := &Manager{events: make(chan any, 64), logPath: filepath.Join(dir, "log")}
	m.connect(Params{Server: "vpn.example.com", User: "u"})
	setup := false
	for len(m.events) > 0 {
		if _, ok := (<-m.events).(SetupNeeded); ok {
			setup = true
		}
	}
	if !setup || m.child != nil {
		t.Fatalf("setup=%v child=%v", setup, m.child)
	}
}
