// Package helper is the trust boundary between the unprivileged GUI and root.
//
// The GUI runs `sudo -n /usr/local/libexec/openconnect-gui-helper connect …`.
// sudoers allows only that helper, never openconnect itself, so the user
// cannot pass openconnect arbitrary options such as --script (which would run
// any command as root). The helper validates every argument, finds
// openconnect and vpnc-script at fixed paths, builds the split-tunnel script
// itself, records its PID and execs openconnect (same PID). Disconnect only
// ever signals the PID it recorded, so other openconnect processes on the
// machine are never touched.
package helper

import (
	"errors"
	"fmt"
	"net/netip"
	"os"
	"regexp"
	"strconv"
	"strings"
	"syscall"
)

// Path is where installers put the helper; the sudoers rule names it.
// Distribution packages override it at build time:
//
//	-ldflags "-X github.com/Battosuai/go-openconnect-gui/internal/helper.Path=/usr/lib/go-openconnect-gui/openconnect-gui-helper"
var Path = "/usr/local/libexec/openconnect-gui-helper"

// PidFile holds the PID of the openconnect started by the helper. Only root
// can write /run; everyone can read it.
var PidFile = "/var/run/openconnect-gui.pid"

// Version is printed by `helper --version`; preflight uses it to prove the
// sudoers rule works.
const Version = "openconnect-gui-helper 1"

// MaxRoutes caps the split-tunnel list (each route becomes 3 env variables).
const MaxRoutes = 256

var openconnectCandidates = []string{
	"/usr/bin/openconnect", "/usr/sbin/openconnect",
	"/usr/local/bin/openconnect", "/usr/local/sbin/openconnect",
}

var vpncCandidates = []string{
	"/etc/vpnc/vpnc-script",
	"/usr/share/vpnc-scripts/vpnc-script",
	"/usr/local/etc/vpnc/vpnc-script",
	"/usr/local/share/vpnc-scripts/vpnc-script",
}

func firstFile(paths []string) string {
	for _, p := range paths {
		if st, err := os.Stat(p); err == nil && st.Mode().IsRegular() {
			return p
		}
	}
	return ""
}

// Openconnect returns the openconnect binary, or "" when none is installed.
func Openconnect() string { return firstFile(openconnectCandidates) }

// VpncScript returns the vpnc-script, or "" when none is installed.
func VpncScript() string { return firstFile(vpncCandidates) }

// ConnectArgs are the validated inputs of `helper connect`.
type ConnectArgs struct {
	Server     string
	User       string
	ServerCert string
	Split      bool // route only Routes through the VPN
	Routes     []netip.Prefix
}

// Args is the helper command line for these arguments (GUI side).
func (a ConnectArgs) Args() []string {
	out := []string{"connect", "--server", a.Server, "--user", a.User}
	if a.ServerCert != "" {
		out = append(out, "--servercert", a.ServerCert)
	}
	if a.Split {
		out = append(out, "--split")
		for _, r := range a.Routes {
			out = append(out, "--route", r.String())
		}
	}
	return out
}

// ParseConnect parses and validates `connect` arguments (helper side). Every
// flag takes its value as the next argument; anything unknown is rejected.
func ParseConnect(args []string) (ConnectArgs, error) {
	var a ConnectArgs
	for i := 0; i < len(args); i++ {
		flag := args[i]
		if flag == "--split" {
			a.Split = true
			continue
		}
		if i+1 >= len(args) {
			return a, fmt.Errorf("%s: missing value", flag)
		}
		val := args[i+1]
		i++
		switch flag {
		case "--server":
			a.Server = val
		case "--user":
			a.User = val
		case "--servercert":
			a.ServerCert = val
		case "--route":
			p, err := netip.ParsePrefix(val)
			if err != nil {
				return a, fmt.Errorf("--route %q: not a network", val)
			}
			a.Routes = append(a.Routes, p.Masked())
		default:
			return a, fmt.Errorf("unknown option %q", flag)
		}
	}
	return a, a.Validate()
}

// Validate checks every field; both the GUI and the helper call it.
func (a ConnectArgs) Validate() error {
	if err := ValidServer(a.Server); err != nil {
		return err
	}
	if err := ValidUser(a.User); err != nil {
		return err
	}
	if a.ServerCert != "" && !certRE.MatchString(a.ServerCert) {
		return fmt.Errorf("servercert %q: not a certificate fingerprint", a.ServerCert)
	}
	if a.Split && len(a.Routes) == 0 {
		return errors.New("split tunnel with no routes")
	}
	if !a.Split && len(a.Routes) > 0 {
		return errors.New("--route needs --split")
	}
	if len(a.Routes) > MaxRoutes {
		return fmt.Errorf("too many routes (max %d)", MaxRoutes)
	}
	return nil
}

var (
	certRE     = regexp.MustCompile(`^(pin-sha256:[A-Za-z0-9+/]+={0,2}|sha1:[0-9a-fA-F]{40}|sha256:[0-9a-fA-F]{64}|[0-9a-fA-F]{8,128})$`)
	hostRE     = regexp.MustCompile(`^[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?(\.[A-Za-z0-9]([A-Za-z0-9-]*[A-Za-z0-9])?)*\.?$`)
	pathRE     = regexp.MustCompile(`^[A-Za-z0-9._~%/-]*$`)
	controlCut = func(r rune) bool { return r < 0x20 || r == 0x7f }
)

// ValidServer accepts `[https://]host[:port][/path]` where host is a
// hostname, IPv4 address or bracketed IPv6 address.
func ValidServer(s string) error {
	bad := func(why string) error { return fmt.Errorf("server %q: %s", s, why) }
	if s == "" {
		return bad("empty")
	}
	if len(s) > 255 {
		return bad("too long")
	}
	rest := s
	if len(rest) >= 8 && strings.EqualFold(rest[:8], "https://") {
		rest = rest[8:]
	}
	hostport, path, _ := strings.Cut(rest, "/")
	if !pathRE.MatchString(path) {
		return bad("path has unsupported characters")
	}
	host, port, hasPort := hostport, "", false
	if strings.HasPrefix(hostport, "[") {
		end := strings.Index(hostport, "]")
		if end < 0 {
			return bad("unclosed [")
		}
		host = hostport[1:end]
		after := hostport[end+1:]
		if after != "" {
			if !strings.HasPrefix(after, ":") {
				return bad("junk after ]")
			}
			port, hasPort = after[1:], true
		}
		if a, err := netip.ParseAddr(host); err != nil || !a.Is6() {
			return bad("not an IPv6 address in []")
		}
	} else {
		host, port, hasPort = strings.Cut(hostport, ":")
		if _, err := netip.ParseAddr(host); err != nil && !hostRE.MatchString(host) {
			return bad("not a hostname or IP address")
		}
	}
	if hasPort {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return bad("bad port")
		}
	}
	return nil
}

// ValidUser rejects empty, overlong, option-like or control-character names.
func ValidUser(u string) error {
	switch {
	case strings.TrimSpace(u) == "":
		return errors.New("username is empty")
	case len(u) > 128:
		return errors.New("username too long")
	case strings.HasPrefix(u, "-"):
		return fmt.Errorf("username %q may not start with -", u)
	case strings.IndexFunc(u, controlCut) >= 0:
		return errors.New("username has control characters")
	}
	return nil
}

// ScriptCommand is the openconnect --script value for split tunneling.
// openconnect runs it via /bin/sh -c with the server's settings in the
// environment; we replace the split-include lists with ours (a count of 0
// means no routes, so no default route is installed), unset DNS so the
// system resolver is untouched, then exec the real vpnc-script. The same
// overrides apply on disconnect, so exactly these routes are removed.
// Every interpolated value is a formatted IP or number; only the script path
// needs quoting.
func ScriptCommand(vpnc string, routes []netip.Prefix) string {
	var v4, v6 []netip.Prefix
	for _, r := range routes {
		if r.Addr().Is4() {
			v4 = append(v4, r)
		} else {
			v6 = append(v6, r)
		}
	}
	assigns := []string{fmt.Sprintf("CISCO_SPLIT_INC=%d", len(v4))}
	for i, r := range v4 {
		assigns = append(assigns,
			fmt.Sprintf("CISCO_SPLIT_INC_%d_ADDR=%s", i, r.Addr()),
			fmt.Sprintf("CISCO_SPLIT_INC_%d_MASK=%s", i, dottedMask(r.Bits())),
			fmt.Sprintf("CISCO_SPLIT_INC_%d_MASKLEN=%d", i, r.Bits()))
	}
	assigns = append(assigns, fmt.Sprintf("CISCO_IPV6_SPLIT_INC=%d", len(v6)))
	for i, r := range v6 {
		assigns = append(assigns,
			fmt.Sprintf("CISCO_IPV6_SPLIT_INC_%d_ADDR=%s", i, r.Addr()),
			fmt.Sprintf("CISCO_IPV6_SPLIT_INC_%d_MASKLEN=%d", i, r.Bits()))
	}
	return fmt.Sprintf("unset INTERNAL_IP4_DNS INTERNAL_IP6_DNS CISCO_DEF_DOMAIN CISCO_SPLIT_DNS "+
		"CISCO_SPLIT_EXC CISCO_IPV6_SPLIT_EXC; export %s; exec '%s'",
		strings.Join(assigns, " "), strings.ReplaceAll(vpnc, "'", `'\''`))
}

func dottedMask(bits int) string {
	var m uint32
	if bits > 0 {
		m = ^uint32(0) << (32 - bits)
	}
	return fmt.Sprintf("%d.%d.%d.%d", m>>24, m>>16&0xff, m>>8&0xff, m&0xff)
}

// Argv is the openconnect command line (helper side). The server goes after
// `--` so it can never be read as an option.
func (a ConnectArgs) Argv(openconnect, vpnc string) []string {
	argv := []string{openconnect, "--passwd-on-stdin", "--user=" + a.User}
	if a.ServerCert != "" {
		argv = append(argv, "--servercert="+a.ServerCert)
	}
	if a.Split {
		argv = append(argv, "--script="+ScriptCommand(vpnc, a.Routes))
	}
	return append(argv, "--", a.Server)
}

// Running returns the PID of the openconnect the helper started, if it is
// still alive. Works unprivileged: the pidfile is world-readable and the
// process name is public.
func Running() (int, bool) {
	b, err := os.ReadFile(PidFile)
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil || pid <= 1 {
		return 0, false
	}
	return pid, procName(pid) == "openconnect"
}

// procName is the executable name of pid, or "" if it does not exist.
func procName(pid int) string {
	b, err := os.ReadFile(fmt.Sprintf("/proc/%d/comm", pid))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// Connect runs in the root helper: record our PID, then become openconnect.
func Connect(a ConnectArgs) error {
	if _, ok := Running(); ok {
		return errors.New("a VPN started by this app is already running")
	}
	oc := Openconnect()
	if oc == "" {
		return errors.New("openconnect is not installed")
	}
	vpnc := ""
	if a.Split {
		if vpnc = VpncScript(); vpnc == "" {
			return errors.New("split tunnel needs vpnc-script, which is not installed")
		}
	}
	if err := os.WriteFile(PidFile, []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		return fmt.Errorf("write pidfile: %w", err)
	}
	// exec keeps our PID, so the pidfile now names openconnect.
	return syscall.Exec(oc, a.Argv(oc, vpnc), []string{"PATH=/usr/sbin:/usr/bin:/sbin:/bin", "LANG=C"})
}

// Disconnect runs in the root helper: SIGINT makes openconnect log out of the
// gateway cleanly, like Ctrl-C.
func Disconnect() error {
	pid, ok := Running()
	if !ok {
		return errors.New("no VPN started by this app is running")
	}
	return syscall.Kill(pid, syscall.SIGINT)
}
