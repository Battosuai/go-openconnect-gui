// Package vpn runs the connection: it starts `sudo -n helper connect …`,
// sends the password on stdin, tails openconnect's log file and turns it into
// status and events for the UI.
//
// openconnect writes to a log file rather than a pipe so the VPN survives the
// GUI closing; a restarted GUI reattaches through the helper's pidfile, which
// names only the openconnect this app started.
package vpn

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/Battosuai/go-openconnect-gui/internal/config"
	"github.com/Battosuai/go-openconnect-gui/internal/helper"
	"github.com/Battosuai/go-openconnect-gui/internal/split"
)

const (
	Sudo           = "/usr/bin/sudo"
	logRotateBytes = 5 << 20
	attachPoll     = 2 * time.Second
)

type Status int

const (
	Disconnected Status = iota
	Connecting
	Connected
	Disconnecting
)

// Params for a connection. SplitEntries nil means all traffic via the VPN.
type Params struct {
	Server, User, ServerCert, Password string
	SplitEntries                       []string
}

// Events sent to the UI.
type (
	StatusEvent struct{ Status Status }
	LogEvent    struct{ Line string }
	NoteEvent   struct{ Text string }
	// CertQuestion: openconnect does not trust the server certificate and
	// is waiting for an answer (AnswerCert). Fingerprint may be empty if
	// openconnect did not print one.
	CertQuestion struct{ Fingerprint, Reason string }
	// CertMismatch: the pinned certificate no longer matches; the connection
	// failed. Got is the server's current fingerprint.
	CertMismatch struct{ Got string }
	// SetupNeeded: sudo asked for a password, so the sudoers rule is missing.
	SetupNeeded struct{}
)

// Commands from the UI.
type (
	cmdConnect    struct{ p Params }
	cmdDisconnect struct{}
	cmdRespond    struct{ s string }
)

type Manager struct {
	cmds   chan any
	events chan any

	logPath string
	child   *exec.Cmd
	stdin   io.WriteCloser
	exited  chan struct{}
	tail    *os.File
	buf     []byte
	status  Status

	certAsked  bool   // question already shown for this connection
	lastFP     string // last --servercert fingerprint openconnect printed
	lastReason string
	lastAttach time.Time
}

// Start launches the manager goroutine. Read events from Events().
func Start() *Manager {
	m := &Manager{cmds: make(chan any, 16), events: make(chan any, 1024), logPath: config.LogPath()}
	os.MkdirAll(filepath.Dir(m.logPath), 0o700)
	go m.run()
	return m
}

func (m *Manager) Events() <-chan any      { return m.events }
func (m *Manager) Connect(p Params)        { m.cmds <- cmdConnect{p} }
func (m *Manager) Disconnect()             { m.cmds <- cmdDisconnect{} }
func (m *Manager) Respond(s string)        { m.cmds <- cmdRespond{s} }
func (m *Manager) AnswerCert(trust bool)   { m.Respond(map[bool]string{true: "yes", false: "no"}[trust]) }
func (m *Manager) emit(ev any)             { m.events <- ev }
func (m *Manager) note(f string, a ...any) { m.emit(NoteEvent{fmt.Sprintf(f, a...)}) }

func (m *Manager) run() {
	m.attach(true)
	tick := time.NewTicker(150 * time.Millisecond)
	for {
		select {
		case c := <-m.cmds:
			switch c := c.(type) {
			case cmdConnect:
				m.connect(c.p)
			case cmdDisconnect:
				m.disconnect()
			case cmdRespond:
				m.write(c.s)
			}
		case <-m.exited:
			m.exited, m.child, m.stdin = nil, nil, nil
			m.drain()
			m.setStatus(Disconnected)
		case <-tick.C:
			if m.child == nil && time.Since(m.lastAttach) >= attachPoll {
				m.attach(false)
			}
		}
		m.drain()
	}
}

// attach picks up (or notices the end of) a VPN this app started earlier.
func (m *Manager) attach(startup bool) {
	m.lastAttach = time.Now()
	_, running := helper.Running()
	switch {
	case running && m.status == Disconnected:
		m.setStatus(Connected)
		if startup {
			for _, l := range recentLines(m.logPath, 200) {
				m.emit(LogEvent{l})
			}
		}
		m.note("attached to the VPN this app started earlier")
		m.openTail(-1)
	case !running && (m.status == Connected || m.status == Disconnecting):
		m.setStatus(Disconnected)
	}
}

func (m *Manager) connect(p Params) {
	if _, running := helper.Running(); running || m.child != nil {
		m.note("already connected — disconnect first")
		return
	}
	if _, err := os.Stat(helper.Path); err != nil {
		m.emit(SetupNeeded{})
		m.note("helper not installed at %s — see Setup", helper.Path)
		return
	}
	args := helper.ConnectArgs{
		Server: strings.TrimSpace(p.Server), User: strings.TrimSpace(p.User),
		ServerCert: strings.TrimSpace(p.ServerCert), Split: p.SplitEntries != nil,
	}
	if args.Split {
		if helper.VpncScript() == "" {
			m.note("split tunnel: vpnc-script not found — install vpnc-script (or vpnc) or turn split tunneling off")
			return
		}
		nets, notes := split.Resolve(p.SplitEntries)
		for _, n := range notes {
			m.note("%s", n)
		}
		if len(nets) == 0 {
			m.note("split tunnel: nothing to route — add a host or network, or turn split tunneling off")
			return
		}
		args.Routes = nets
		m.note("split tunnel: %d route(s) through the VPN, everything else direct", len(nets))
	}
	if err := args.Validate(); err != nil {
		m.note("%v", err)
		return
	}

	// Keep the previous log as .1 rather than deleting it.
	if st, err := os.Stat(m.logPath); err == nil && st.Size() > logRotateBytes {
		os.Rename(m.logPath, m.logPath+".1")
	}
	log, err := os.OpenFile(m.logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		m.note("cannot open log file: %v", err)
		return
	}
	defer log.Close() // the child has its own copy
	start, _ := log.Seek(0, io.SeekEnd)
	fmt.Fprintf(log, "--- connecting to %s as %s ---\n", args.Server, args.User)

	cmd := exec.Command(Sudo, append([]string{"-n", helper.Path}, args.Args()...)...)
	cmd.Stdout, cmd.Stderr = log, log
	// Own process group: Ctrl-C in the terminal that launched the GUI must
	// not take the VPN down with it.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	stdin, err := cmd.StdinPipe()
	if err != nil {
		m.note("%v", err)
		return
	}
	if err := cmd.Start(); err != nil {
		m.note("failed to start the helper: %v", err)
		return
	}
	m.child, m.stdin = cmd, stdin
	m.exited = make(chan struct{})
	go func(done chan struct{}) { cmd.Wait(); close(done) }(m.exited)
	m.certAsked, m.lastFP, m.lastReason = false, "", ""
	m.openTail(start)
	m.setStatus(Connecting)
	m.write(p.Password)
}

func (m *Manager) disconnect() {
	if _, running := helper.Running(); !running && m.child == nil {
		m.note("not connected")
		return
	}
	m.setStatus(Disconnecting)
	out, err := exec.Command(Sudo, "-n", helper.Path, "disconnect").CombinedOutput()
	switch {
	case bytes.Contains(out, []byte("password is required")):
		m.emit(SetupNeeded{})
		m.note("sudo needs a password — the sudoers rule from Setup is missing")
	case err != nil:
		m.note("disconnect: %s", strings.TrimSpace(string(out)))
		if m.child != nil {
			// Still authenticating (no pidfile yet): end the attempt.
			m.child.Process.Signal(syscall.SIGTERM)
		}
	}
	if m.stdin != nil {
		m.stdin.Close()
		m.stdin = nil
	}
}

func (m *Manager) write(s string) {
	if m.stdin == nil {
		m.note("openconnect is not accepting input")
		return
	}
	if _, err := io.WriteString(m.stdin, s+"\n"); err != nil {
		m.note("could not write to openconnect: %v", err)
	}
}

// openTail starts reading the log at offset (-1: at the end).
func (m *Manager) openTail(offset int64) {
	if m.tail != nil {
		m.tail.Close()
	}
	m.tail, m.buf = nil, nil
	f, err := os.Open(m.logPath)
	if err != nil {
		return
	}
	if offset < 0 {
		f.Seek(0, io.SeekEnd)
	} else {
		f.Seek(offset, io.SeekStart)
	}
	m.tail = f
}

func (m *Manager) drain() {
	if m.tail == nil {
		return
	}
	chunk := make([]byte, 64<<10)
	for {
		n, _ := m.tail.Read(chunk)
		if n == 0 {
			break
		}
		m.buf = append(m.buf, chunk[:n]...)
	}
	// openconnect sometimes redraws with \r; treat both as line ends.
	for {
		i := bytes.IndexAny(m.buf, "\r\n")
		if i < 0 {
			break
		}
		line := strings.TrimSpace(string(m.buf[:i]))
		m.buf = m.buf[i+1:]
		if line != "" {
			m.handle(line)
		}
	}
	// The certificate question has no trailing newline while openconnect
	// blocks waiting for the answer: handle the partial line.
	if pending := strings.TrimSpace(string(m.buf)); isCertQuestion(pending) && !m.certAsked {
		m.buf = nil
		m.handle(pending)
	}
}

func (m *Manager) handle(line string) {
	if isConnected(line) {
		m.setStatus(Connected)
	}
	if strings.Contains(line, "a password is required") {
		m.emit(SetupNeeded{})
		m.note("sudo needs a password — the sudoers rule from Setup is missing")
	}
	if fp := extractServerCert(line); fp != "" {
		m.lastFP = fp
	}
	if r, ok := strings.CutPrefix(line, "Reason: "); ok {
		m.lastReason = r
	}
	if fp := extractMismatch(line); fp != "" {
		m.emit(CertMismatch{Got: fp})
	}
	m.emit(LogEvent{line})
	if isCertQuestion(line) && !m.certAsked {
		m.certAsked = true
		m.emit(CertQuestion{Fingerprint: m.lastFP, Reason: m.lastReason})
	}
}

func (m *Manager) setStatus(s Status) {
	if m.status != s {
		m.status = s
		m.emit(StatusEvent{s})
	}
}

func isConnected(l string) bool {
	return strings.Contains(l, "CSTP connected") || strings.Contains(l, "ESP connected")
}

// The interactive question openconnect prints for an untrusted certificate.
func isCertQuestion(l string) bool {
	return strings.Contains(l, "to accept") && strings.Contains(l, "to abort")
}

// openconnect prints `--servercert <fingerprint>` with an untrusted
// certificate ("To trust this server in future, perhaps add this…").
func extractServerCert(l string) string {
	_, rest, ok := strings.Cut(l, "--servercert ")
	if !ok {
		return ""
	}
	fp, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
	if len(fp) < 8 {
		return ""
	}
	return fp
}

// "Server SSL certificate didn't match: pin-sha256:…" — the pin is stale.
func extractMismatch(l string) string {
	_, rest, ok := strings.Cut(l, "certificate didn't match: ")
	if !ok {
		return ""
	}
	fp, _, _ := strings.Cut(strings.TrimSpace(rest), " ")
	return fp
}

// recentLines is the tail of the log, for showing context on reattach.
func recentLines(path string, n int) []string {
	f, err := os.Open(path)
	if err != nil {
		return nil
	}
	defer f.Close()
	if st, err := f.Stat(); err == nil && st.Size() > 16<<10 {
		f.Seek(-16<<10, io.SeekEnd)
	}
	b, _ := io.ReadAll(f)
	lines := strings.Split(strings.TrimRight(string(b), "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return lines
}
