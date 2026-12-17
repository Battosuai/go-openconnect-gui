package helper

import (
	"net/netip"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func TestParseConnectAccepts(t *testing.T) {
	cases := [][]string{
		{"--server", "vpn.example.com", "--user", "alice"},
		{"--server", "https://vpn.example.com:8443/group", "--user", "alice@corp"},
		{"--server", "198.51.100.1", "--user", "bob", "--servercert", "pin-sha256:abc+/DEF0123456789="},
		{"--server", "[2001:db8::1]:443", "--user", "bob", "--servercert", "9f86d081884c7d659a2feaa0c55ad015a3bf4f1b"},
		{"--server", "vpn.example.com", "--user", "a b", "--split", "--route", "10.1.2.3/8", "--route", "2001:db8::/32"},
	}
	for _, c := range cases {
		if _, err := ParseConnect(c); err != nil {
			t.Errorf("%q rejected: %v", c, err)
		}
	}
	a, _ := ParseConnect([]string{"--server", "v.example.com", "--user", "u", "--split", "--route", "10.1.2.3/8"})
	if a.Routes[0] != netip.MustParsePrefix("10.0.0.0/8") {
		t.Errorf("route not masked: %v", a.Routes[0])
	}
}

func TestParseConnectRejects(t *testing.T) {
	ok := []string{"--server", "vpn.example.com", "--user", "alice"}
	with := func(extra ...string) []string { return append(append([]string{}, ok...), extra...) }
	cases := map[string][]string{
		"script option":      with("--script", "/bin/sh"),
		"script =":           with("--script=/bin/sh"),
		"unknown":            with("--protocol", "gp"),
		"missing value":      with("--servercert"),
		"server option-like": {"--server", "-x", "--user", "alice"},
		"server spaces":      {"--server", "vpn example.com", "--user", "alice"},
		"server shell":       {"--server", "a;id", "--user", "alice"},
		"server http":        {"--server", "http://evil", "--user", "alice"},
		"server bad port":    {"--server", "vpn.example.com:99999", "--user", "alice"},
		"server bad path":    {"--server", "vpn.example.com/$(id)", "--user", "alice"},
		"server empty":       {"--user", "alice"},
		"user empty":         {"--server", "vpn.example.com"},
		"user option-like":   {"--server", "vpn.example.com", "--user", "--script=x"},
		"user newline":       {"--server", "vpn.example.com", "--user", "a\nb"},
		"cert junk":          with("--servercert", "x; id"),
		"cert short":         with("--servercert", "abc"),
		"route junk":         with("--split", "--route", "10.0.0.0/8;id"),
		"route host":         with("--split", "--route", "example.com"),
		"route no split":     with("--route", "10.0.0.0/8"),
		"split no routes":    with("--split"),
	}
	for name, c := range cases {
		if _, err := ParseConnect(c); err == nil {
			t.Errorf("%s: %q accepted", name, c)
		}
	}
	many := with("--split")
	for i := 0; i <= MaxRoutes; i++ {
		many = append(many, "--route", "10.0.0."+strconv.Itoa(i%250)+"/32")
	}
	if _, err := ParseConnect(many); err == nil {
		t.Error("too many routes accepted")
	}
}

func TestArgsRoundTrip(t *testing.T) {
	a := ConnectArgs{Server: "vpn.example.com", User: "alice", ServerCert: "pin-sha256:AAAA",
		Split: true, Routes: []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")}}
	b, err := ParseConnect(a.Args()[1:])
	if err != nil || b.Server != a.Server || b.User != a.User || b.ServerCert != a.ServerCert ||
		!b.Split || len(b.Routes) != 1 || b.Routes[0] != a.Routes[0] {
		t.Fatalf("roundtrip: %+v, %v", b, err)
	}
}

func TestArgv(t *testing.T) {
	a := ConnectArgs{Server: "vpn.example.com", User: "alice"}
	got := strings.Join(a.Argv("/usr/bin/openconnect", ""), " ")
	if got != "/usr/bin/openconnect --passwd-on-stdin --user=alice -- vpn.example.com" {
		t.Errorf("argv: %s", got)
	}
}

func TestScriptCommand(t *testing.T) {
	cmd := ScriptCommand("/etc/vpnc/vpnc-script", []netip.Prefix{
		netip.MustParsePrefix("10.0.0.0/8"),
		netip.MustParsePrefix("192.0.2.7/32"),
		netip.MustParsePrefix("2001:db8::1/128"),
	})
	for _, want := range []string{
		"CISCO_SPLIT_INC=2 ",
		"CISCO_SPLIT_INC_0_ADDR=10.0.0.0 CISCO_SPLIT_INC_0_MASK=255.0.0.0 CISCO_SPLIT_INC_0_MASKLEN=8",
		"CISCO_SPLIT_INC_1_MASK=255.255.255.255",
		"CISCO_IPV6_SPLIT_INC=1 CISCO_IPV6_SPLIT_INC_0_ADDR=2001:db8::1 CISCO_IPV6_SPLIT_INC_0_MASKLEN=128",
	} {
		if !strings.Contains(cmd, want) {
			t.Errorf("missing %q in %s", want, cmd)
		}
	}
	if !strings.HasPrefix(cmd, "unset INTERNAL_IP4_DNS") || !strings.HasSuffix(cmd, "exec '/etc/vpnc/vpnc-script'") {
		t.Errorf("shape: %s", cmd)
	}
	none := ScriptCommand("/x", []netip.Prefix{netip.MustParsePrefix("10.0.0.0/8")})
	if !strings.Contains(none, "CISCO_IPV6_SPLIT_INC=0;") {
		t.Errorf("no IPv6 default route: %s", none)
	}
	if q := ScriptCommand("/a'b", nil); !strings.HasSuffix(q, `exec '/a'\''b'`) {
		t.Errorf("quoting: %s", q)
	}
}

func TestRunningOnlyMatchesOpenconnect(t *testing.T) {
	PidFile = filepath.Join(t.TempDir(), "pid")
	if _, ok := Running(); ok {
		t.Error("no pidfile but running")
	}
	// Our own PID is alive but is not openconnect: must not count.
	os.WriteFile(PidFile, []byte(strconv.Itoa(os.Getpid())), 0o644)
	if _, ok := Running(); ok {
		t.Error("test binary taken for openconnect")
	}
	os.WriteFile(PidFile, []byte("garbage"), 0o644)
	if _, ok := Running(); ok {
		t.Error("garbage pidfile accepted")
	}
}
