// Package ui is the Fyne front-end: status card with a big connect button,
// profile card with split-tunnel list, certificate dialogs, diagnostics,
// one-time setup and a live log.
package ui

import (
	"fmt"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"time"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/canvas"
	"fyne.io/fyne/v2/container"
	"fyne.io/fyne/v2/dialog"
	"fyne.io/fyne/v2/layout"
	"fyne.io/fyne/v2/widget"

	"github.com/Battosuai/go-openconnect-gui/internal/config"
	"github.com/Battosuai/go-openconnect-gui/internal/helper"
	"github.com/Battosuai/go-openconnect-gui/internal/preflight"
	"github.com/Battosuai/go-openconnect-gui/internal/secrets"
	"github.com/Battosuai/go-openconnect-gui/internal/split"
	"github.com/Battosuai/go-openconnect-gui/internal/vpn"
)

const maxLogLines = 4000

// lastUI lets tests reach the state behind the window New returns.
var lastUI *UI

type UI struct {
	app fyne.App
	win fyne.Window
	mgr *vpn.Manager
	cfg config.Config

	status       vpn.Status
	connectedAt  time.Time
	connectingID string // profile whose connection is up (pins go there)
	reconnect    bool   // reconnect once the failed attempt has ended
	hasSavedPW   bool
	loading      bool // filling widgets: ignore their change callbacks
	log          []string
	logCopy      *widget.Button

	// status
	pillBg      *canvas.Rectangle
	pillText    *canvas.Text
	dot         *canvas.Circle
	statusTitle *canvas.Text
	uptime      *widget.Label
	info        *widget.Label
	connectBtn  *widget.Button
	answerRow   *fyne.Container
	answer      *widget.Entry

	// profile
	profileAcc                  *widget.Accordion
	picker                      *widget.Select
	deleteBtn                   *widget.Button
	name, server, user, pw      *widget.Entry
	savePW, autoConnect, splitC *widget.Check
	routesBox, routesAdd        *fyne.Container
	newRoute                    *widget.Entry
	editable                    []fyne.Disableable
	lockedNote                  *widget.Label

	diag, setup *fyne.Container
	diagBox     *fyne.Container
	logList     *widget.List
}

// New builds the window. Call from the main goroutine before ShowAndRun.
func New(a fyne.App) fyne.Window {
	a.Settings().SetTheme(mocha{})
	u := &UI{app: a, win: a.NewWindow("OpenConnect GUI")}
	lastUI = u
	cfg := config.Load()
	u.cfg = cfg
	u.mgr = vpn.Start()

	u.win.SetContent(container.NewVScroll(container.New(layout.NewCustomPaddedLayout(12, 18, 16, 16),
		container.NewVBox(u.header(), u.statusCard(), u.profileCard(), u.diagCard(), u.setupCard(), u.logCard()))))
	u.win.Resize(fyne.NewSize(580, 900))

	u.loadProfile()
	u.refreshStatus()
	if !preflight.SudoOK() {
		u.setup.Show()
	}

	go func() {
		for ev := range u.mgr.Events() {
			fyne.Do(func() { u.handle(ev) })
		}
	}()
	go func() {
		for range time.Tick(time.Second) {
			fyne.Do(u.refreshUptime)
		}
	}()

	// Zero-touch launch when everything needed is saved.
	if p := u.cfg.Current(); u.cfg.AutoConnect && p.SavePassword && p.Ready() {
		u.connect()
	}
	return u.win
}

// ---- actions ---------------------------------------------------------------

func (u *UI) save() {
	if err := config.Save(&u.cfg); err != nil {
		u.note("could not save settings: " + err.Error())
	}
}

func (u *UI) connect() {
	p := *u.cfg.Current()
	pw := u.pw.Text
	if pw == "" {
		saved, err := secrets.Load(p.ID)
		if err != nil {
			u.note("keyring: " + err.Error())
			return
		}
		if saved == "" {
			u.note("no password available — type one first")
			return
		}
		pw = saved
	} else if p.SavePassword {
		if err := secrets.Store(p.ID, pw); err != nil {
			u.note(err.Error())
		} else if !u.hasSavedPW {
			u.hasSavedPW = true
			u.note("password saved to keyring")
		}
	}
	params := vpn.Params{Server: p.Server, User: p.Username, ServerCert: p.ServerCert, Password: pw}
	if p.SplitTunnel {
		params.SplitEntries = append([]string{}, p.Routes()...)
	}
	u.connectingID = p.ID
	u.mgr.Connect(params)
}

func (u *UI) forgetPassword() {
	p := u.cfg.Current()
	if err := secrets.Forget(p.ID); err != nil {
		u.note(err.Error())
		return
	}
	u.hasSavedPW = false
	p.SavePassword = false
	u.save()
	u.loadProfile()
	u.note("saved password removed")
}

func (u *UI) selectProfile(id string) {
	if id == u.cfg.Active {
		return
	}
	u.cfg.Active = id
	u.save()
	u.loadProfile()
}

func (u *UI) addProfile() {
	n := len(u.cfg.Profiles) + 1
	for u.hasProfileNamed(fmt.Sprintf("Profile %d", n)) {
		n++
	}
	p := config.NewProfile(fmt.Sprintf("Profile %d", n))
	u.cfg.Profiles = append(u.cfg.Profiles, p)
	u.selectProfile(p.ID)
}

func (u *UI) hasProfileNamed(name string) bool {
	for _, p := range u.cfg.Profiles {
		if p.Name == name {
			return true
		}
	}
	return false
}

func (u *UI) deleteProfile() {
	if len(u.cfg.Profiles) < 2 {
		return
	}
	p := *u.cfg.Current()
	dialog.ShowConfirm("Delete profile", fmt.Sprintf("Delete %q and its saved password?", p.Label()), func(ok bool) {
		if !ok {
			return
		}
		if err := secrets.Forget(p.ID); err != nil {
			u.note(err.Error())
		}
		i := u.cfg.Index(p.ID)
		u.cfg.Profiles = append(u.cfg.Profiles[:i], u.cfg.Profiles[i+1:]...)
		u.cfg.Active = u.cfg.Profiles[min(i, len(u.cfg.Profiles)-1)].ID
		u.save()
		u.loadProfile()
		u.note(fmt.Sprintf("profile %q deleted", p.Label()))
	}, u.win)
}

// ---- events ----------------------------------------------------------------

func (u *UI) handle(ev any) {
	switch ev := ev.(type) {
	case vpn.StatusEvent:
		u.status = ev.Status
		switch ev.Status {
		case vpn.Connected:
			u.connectedAt = time.Now()
		case vpn.Disconnected:
			if u.reconnect {
				u.reconnect = false
				defer u.connect()
			}
		}
		u.refreshStatus()
	case vpn.LogEvent:
		u.appendLog(ev.Line)
	case vpn.NoteEvent:
		u.note(ev.Text)
	case vpn.SetupNeeded:
		u.setup.Show()
	case vpn.CertQuestion:
		u.askCert(ev)
	case vpn.CertMismatch:
		u.certChanged(ev.Got)
	}
}

// askCert: openconnect is waiting; nothing is trusted unless the user says so.
func (u *UI) askCert(q vpn.CertQuestion) {
	server := u.cfg.Profiles[max(0, u.cfg.Index(u.connectingID))].Server
	reason := q.Reason
	if reason == "" {
		reason = "not given"
	}
	msg := fmt.Sprintf("The certificate of %s could not be verified.\nReason: %s\n\n", server, reason)
	if q.Fingerprint == "" {
		body := wrapLabel(msg + "openconnect did not print a fingerprint, so it cannot be pinned. The connection will be aborted.")
		d := dialog.NewCustom("Untrusted server certificate", "Abort", body, u.win)
		d.SetOnClosed(func() { u.mgr.AnswerCert(false) })
		d.Show()
		return
	}
	body := container.NewVBox(
		wrapLabel(msg+"Only trust it if this fingerprint matches what your VPN administrator gave you:"),
		monoLabel(q.Fingerprint))
	d := dialog.NewCustomConfirm("Untrusted server certificate", "Trust and pin", "Cancel", body, func(ok bool) {
		u.mgr.AnswerCert(ok)
		if ok {
			u.pin(q.Fingerprint)
		} else {
			u.note("certificate rejected — connection aborted")
		}
	}, u.win)
	d.Resize(fyne.NewSize(520, 0))
	d.Show()
}

// certChanged: the pinned certificate no longer matches and the attempt
// failed. Could be a legitimate renewal or an attack — say so plainly.
func (u *UI) certChanged(got string) {
	id := u.connectingID
	i := u.cfg.Index(id)
	if i < 0 {
		return
	}
	body := container.NewVBox(
		wrapLabel(fmt.Sprintf("The certificate of %s has CHANGED since you pinned it. "+
			"This happens when the server renews its certificate, but it can also mean someone is "+
			"intercepting the connection. Check with your VPN administrator before trusting it.",
			u.cfg.Profiles[i].Server)),
		widget.NewLabel("Pinned:"), monoLabel(u.cfg.Profiles[i].ServerCert),
		widget.NewLabel("Server now presents:"), monoLabel(got))
	d := dialog.NewCustomConfirm("Server certificate changed", "Trust new and reconnect", "Cancel", body, func(ok bool) {
		if !ok {
			return
		}
		u.pinTo(id, got)
		if u.status == vpn.Disconnected {
			u.connect()
		} else {
			u.reconnect = true
		}
	}, u.win)
	d.Resize(fyne.NewSize(520, 0))
	d.Show()
}

func (u *UI) pin(fp string) { u.pinTo(u.connectingID, fp) }

func (u *UI) pinTo(id, fp string) {
	i := u.cfg.Index(id)
	if i < 0 || u.cfg.Profiles[i].ServerCert == fp {
		return
	}
	u.cfg.Profiles[i].ServerCert = fp
	u.save()
	u.note("server certificate pinned — future connections won't ask")
}

// ---- refresh ---------------------------------------------------------------

func (u *UI) running() bool { return u.status != vpn.Disconnected }

func statusLook(s vpn.Status) (string, color.Color) {
	switch s {
	case vpn.Connected:
		return "Connected", green
	case vpn.Connecting:
		return "Connecting…", yellow
	case vpn.Disconnecting:
		return "Disconnecting…", overlay1
	}
	return "Not connected", overlay1
}

func (u *UI) refreshStatus() {
	label, c := statusLook(u.status)
	u.pillText.Text, u.pillText.Color = label, c
	u.statusTitle.Text, u.statusTitle.Color = label, c
	u.dot.FillColor = c
	u.pillBg.FillColor = withAlpha(c, 0x28)
	u.pillBg.StrokeColor = withAlpha(c, 0x70)
	if c == overlay1 {
		u.pillBg.FillColor, u.pillBg.StrokeColor, u.pillText.Color = surface1, surface2, subtext1
	}
	for _, o := range []fyne.CanvasObject{u.pillText, u.pillBg, u.statusTitle, u.dot} {
		o.Refresh()
	}

	switch u.status {
	case vpn.Disconnected:
		u.connectBtn.SetText("Connect")
		u.connectBtn.Importance = widget.SuccessImportance
		u.connectBtn.Enable()
	case vpn.Disconnecting:
		u.connectBtn.SetText("Disconnecting…")
		u.connectBtn.Disable()
	default:
		u.connectBtn.SetText("Disconnect")
		u.connectBtn.Importance = widget.DangerImportance
		u.connectBtn.Enable()
	}
	u.connectBtn.Refresh()

	if u.running() {
		u.answerRow.Show()
		u.lockedNote.Show()
	} else {
		u.answerRow.Hide()
		u.lockedNote.Hide()
	}
	for _, w := range u.editable {
		if u.running() {
			w.Disable()
		} else {
			w.Enable()
		}
	}
	if len(u.cfg.Profiles) > 1 && !u.running() {
		u.deleteBtn.Enable()
	} else {
		u.deleteBtn.Disable()
	}
	u.refreshInfo()
	u.refreshUptime()
}

func (u *UI) refreshInfo() {
	p := u.cfg.Current()
	if strings.TrimSpace(p.Server) == "" {
		u.info.SetText("Fill in your profile below to get started")
	} else {
		routes := "all traffic via VPN"
		if p.SplitTunnel {
			routes = fmt.Sprintf("split tunnel — %d entries via VPN", len(p.Routes()))
		}
		u.info.SetText(fmt.Sprintf("Profile   %s\nServer    %s\nUser      %s\nRoutes    %s",
			p.Label(), strings.TrimSpace(p.Server), strings.TrimSpace(p.Username), routes))
	}
	hint := p.Label() + " · not configured yet"
	if p.Ready() {
		hint = fmt.Sprintf("%s · %s · %s", p.Label(), strings.TrimSpace(p.Server), strings.TrimSpace(p.Username))
	}
	u.profileAcc.Items[0].Title = "Profile   " + hint
	u.profileAcc.Refresh()
}

func (u *UI) refreshUptime() {
	if u.status != vpn.Connected {
		u.uptime.SetText("")
		return
	}
	s := int(time.Since(u.connectedAt).Seconds())
	if s >= 3600 {
		u.uptime.SetText(fmt.Sprintf("up %dh %02dm", s/3600, s%3600/60))
	} else {
		u.uptime.SetText(fmt.Sprintf("up %dm %02ds", s/60, s%60))
	}
}

// loadProfile fills the form from the active profile.
func (u *UI) loadProfile() {
	u.loading = true
	defer func() { u.loading = false }()
	p := u.cfg.Current()

	labels := make([]string, len(u.cfg.Profiles))
	for i, q := range u.cfg.Profiles {
		labels[i] = fmt.Sprintf("%d. %s", i+1, q.Label())
	}
	u.picker.SetOptions(labels)
	u.picker.SetSelectedIndex(u.cfg.Index(u.cfg.Active))

	u.name.SetText(p.Name)
	u.server.SetText(p.Server)
	u.user.SetText(p.Username)
	u.pw.SetText("")
	saved, err := secrets.Load(p.ID)
	if err != nil {
		u.note("keyring: " + err.Error())
	}
	u.hasSavedPW = saved != ""
	u.pw.PlaceHolder = "password"
	if u.hasSavedPW {
		u.pw.PlaceHolder = "saved in keyring — type to replace"
	}
	u.pw.Refresh()
	u.savePW.SetChecked(p.SavePassword)
	u.autoConnect.SetChecked(u.cfg.AutoConnect)
	u.splitC.SetChecked(p.SplitTunnel)
	u.newRoute.SetText("")
	u.rebuildRoutes()
	if !p.Ready() || !u.hasSavedPW {
		u.profileAcc.Open(0)
	}
	u.refreshStatus()
}

// edited saves a profile change made in the form. Every edit is saved, so
// nothing is lost if the app is closed without connecting.
func (u *UI) edited(change func(p *config.Profile)) {
	if u.loading {
		return
	}
	change(u.cfg.Current())
	u.save()
	u.refreshInfo()
}

// ---- log -------------------------------------------------------------------

func (u *UI) note(s string) { u.appendLog("◈ " + s) }

func (u *UI) appendLog(line string) {
	u.log = append(u.log, line)
	if over := len(u.log) - maxLogLines; over > 0 {
		u.log = u.log[over:]
	}
	u.logList.Refresh()
	u.logList.ScrollToBottom()
}

func logColor(line string) color.Color {
	if strings.HasPrefix(line, "◈") {
		return yellow
	}
	for _, k := range []string{"failed", "Failed", "error", "Error", "denied", "password is required", "aborted", "didn't match"} {
		if strings.Contains(line, k) {
			return red
		}
	}
	if strings.Contains(line, "onnected") || strings.Contains(line, "Established") {
		return green
	}
	return subtext0
}

// ---- sections --------------------------------------------------------------

func (u *UI) header() fyne.CanvasObject {
	title := canvas.NewText("OpenConnect", text)
	title.TextSize, title.TextStyle = 19, fyne.TextStyle{Bold: true}
	vpnT := canvas.NewText("VPN", overlay0)
	vpnT.TextSize = 19
	u.pillText = canvas.NewText("", subtext1)
	u.pillText.TextSize, u.pillText.TextStyle = 11, fyne.TextStyle{Bold: true}
	u.pillBg = canvas.NewRectangle(surface1)
	u.pillBg.CornerRadius, u.pillBg.StrokeWidth = 999, 1
	pill := container.NewStack(u.pillBg, container.New(layout.NewCustomPaddedLayout(3, 3, 10, 10), u.pillText))
	return container.NewHBox(title, vpnT, layout.NewSpacer(), container.NewCenter(pill))
}

func (u *UI) statusCard() fyne.CanvasObject {
	u.dot = canvas.NewCircle(overlay1)
	u.statusTitle = canvas.NewText("", overlay1)
	u.statusTitle.TextSize, u.statusTitle.TextStyle = 16, fyne.TextStyle{Bold: true}
	u.uptime = widget.NewLabel("")
	u.uptime.Importance = widget.LowImportance
	u.info = widget.NewLabel("")
	u.info.TextStyle.Monospace = true
	u.info.Importance = widget.LowImportance

	u.connectBtn = widget.NewButton("Connect", func() {
		if u.status == vpn.Disconnected {
			u.connect()
		} else {
			u.mgr.Disconnect()
		}
	})
	big := container.NewStack(minSize(0, 40), u.connectBtn)

	u.answer = widget.NewEntry()
	u.answer.PlaceHolder = "for extra prompts (e.g. 2FA)"
	send := func() {
		if s := strings.TrimSpace(u.answer.Text); s != "" {
			u.mgr.Respond(s)
			u.answer.SetText("")
		}
	}
	u.answer.OnSubmitted = func(string) { send() }
	u.answerRow = container.NewBorder(nil, nil, dim("Answer"), widget.NewButton("Send", send), u.answer)

	return card(container.NewVBox(
		container.NewBorder(nil, nil, container.NewHBox(container.NewCenter(container.NewGridWrap(fyne.NewSize(12, 12), u.dot)), u.statusTitle), u.uptime),
		u.info,
		big,
		container.NewHBox(
			widget.NewButton("Forget password", u.forgetPassword),
			widget.NewButton("Preflight", u.runPreflight)),
		u.answerRow,
	))
}

func (u *UI) profileCard() fyne.CanvasObject {
	u.picker = widget.NewSelect(nil, func(string) {
		if !u.loading && u.picker.SelectedIndex() >= 0 {
			u.selectProfile(u.cfg.Profiles[u.picker.SelectedIndex()].ID)
		}
	})
	newBtn := widget.NewButton("+ New", u.addProfile)
	u.deleteBtn = widget.NewButton("Delete", u.deleteProfile)

	u.name = widget.NewEntry()
	u.name.PlaceHolder = "e.g. Office"
	u.name.OnChanged = func(s string) {
		u.edited(func(p *config.Profile) { p.Name = s })
		if !u.loading { // keep the picker's labels current
			sel := u.picker.SelectedIndex()
			u.picker.Options[sel] = fmt.Sprintf("%d. %s", sel+1, u.cfg.Current().Label())
			u.picker.Selected = u.picker.Options[sel]
			u.picker.Refresh()
		}
	}
	u.server = entry("VPN gateway (IP, hostname or URL)", func(p *config.Profile, s string) { p.Server = s }, u)
	u.server.Validator = func(s string) error {
		if strings.TrimSpace(s) == "" {
			return nil
		}
		return helper.ValidServer(strings.TrimSpace(s))
	}
	u.user = entry("", func(p *config.Profile, s string) { p.Username = s }, u)
	u.pw = widget.NewPasswordEntry()
	u.pw.OnSubmitted = func(string) {
		if u.status == vpn.Disconnected {
			u.connect()
		}
	}

	u.savePW = widget.NewCheck("Save password in keyring", func(b bool) {
		u.edited(func(p *config.Profile) { p.SavePassword = b })
	})
	u.autoConnect = widget.NewCheck("Connect this profile automatically at launch", func(b bool) {
		if !u.loading {
			u.cfg.AutoConnect = b
			u.save()
		}
	})
	u.splitC = widget.NewCheck("Split tunnel — only the hosts below use the VPN", func(b bool) {
		u.edited(func(p *config.Profile) { p.SplitTunnel = b })
		if !u.loading {
			u.rebuildRoutes()
		}
	})
	u.routesBox = container.NewVBox()
	u.newRoute = widget.NewEntry()
	u.newRoute.PlaceHolder = "add host or network"
	addRoute := func() {
		s := strings.TrimSpace(u.newRoute.Text)
		if s == "" {
			return
		}
		u.edited(func(p *config.Profile) {
			for _, r := range p.SplitRoutes {
				if r == s {
					return
				}
			}
			p.SplitRoutes = append(p.SplitRoutes, s)
		})
		u.newRoute.SetText("")
		u.rebuildRoutes()
	}
	u.newRoute.OnSubmitted = func(string) { addRoute() }
	addBtn := widget.NewButton("Add", addRoute)

	u.lockedNote = widget.NewLabel("Disconnect to edit or switch profiles")
	u.lockedNote.Importance = widget.LowImportance
	u.lockedNote.TextStyle.Italic = true
	u.editable = []fyne.Disableable{u.picker, newBtn, u.name, u.server, u.user, u.pw,
		u.savePW, u.autoConnect, u.splitC, u.newRoute, addBtn}

	form := container.NewVBox(
		container.NewBorder(nil, nil, dim("Profile"), container.NewHBox(newBtn, u.deleteBtn), u.picker),
		row("Name", u.name), row("Server", u.server), row("Username", u.user), row("Password", u.pw),
		u.savePW, u.autoConnect,
		widget.NewSeparator(),
		u.splitC, u.routesBox,
		u.lockedNote,
	)
	u.profileAcc = widget.NewAccordion(widget.NewAccordionItem("Profile", form))
	u.routesAdd = container.NewBorder(nil, nil, nil, addBtn, u.newRoute)
	return card(u.profileAcc)
}

// rebuildRoutes redraws the split-tunnel list for the active profile.
func (u *UI) rebuildRoutes() {
	p := u.cfg.Current()
	box := u.routesBox
	box.Objects = nil
	if !p.SplitTunnel {
		box.Add(hint("Off: all traffic goes through the VPN."))
		box.Refresh()
		return
	}
	box.Add(hint("IPs, networks (10.0.0.0/8), hostnames or URLs. Hostnames are resolved when you connect; your DNS is left unchanged."))
	for i := range p.SplitRoutes {
		e := widget.NewEntry()
		e.SetText(p.SplitRoutes[i])
		e.Validator = func(s string) error {
			if strings.TrimSpace(s) == "" {
				return nil
			}
			_, err := split.ParseEntry(s)
			return err
		}
		e.OnChanged = func(s string) { u.edited(func(p *config.Profile) { p.SplitRoutes[i] = s }) }
		rm := widget.NewButton("✕", func() {
			u.edited(func(p *config.Profile) { p.SplitRoutes = append(p.SplitRoutes[:i], p.SplitRoutes[i+1:]...) })
			u.rebuildRoutes()
		})
		if u.running() {
			e.Disable()
			rm.Disable()
		}
		box.Add(container.NewBorder(nil, nil, nil, rm, e))
	}
	box.Add(u.routesAdd)
	if len(p.Routes()) == 0 {
		w := widget.NewLabel("The list is empty — nothing would be routed.")
		w.Importance = widget.WarningImportance
		box.Add(w)
	}
	box.Refresh()
}

func (u *UI) runPreflight() {
	checks := preflight.Run(u.cfg)
	u.diagBox.Objects = nil
	allOK := true
	for _, c := range checks {
		mark := widget.NewLabel("✓ " + c.Name)
		mark.Importance = widget.SuccessImportance
		if !c.OK {
			allOK = false
			mark.SetText("✗ " + c.Name)
			mark.Importance = widget.DangerImportance
		}
		u.diagBox.Add(mark)
		u.diagBox.Add(hint(c.Detail))
	}
	title := widget.NewLabel("Diagnostics — all checks passed")
	title.Importance = widget.SuccessImportance
	if !allOK {
		title.SetText("Diagnostics — some checks failed")
		title.Importance = widget.WarningImportance
	}
	title.TextStyle.Bold = true
	u.diagBox.Objects = append([]fyne.CanvasObject{title}, u.diagBox.Objects...)
	u.diagBox.Refresh()
	u.diag.Show()
}

func (u *UI) diagCard() fyne.CanvasObject {
	u.diagBox = container.NewVBox()
	u.diag = container.NewVBox(card(u.diagBox))
	u.diag.Hide()
	return u.diag
}

func (u *UI) setupCard() fyne.CanvasObject {
	user := os.Getenv("USER")
	if user == "" {
		user = "your-username"
	}
	const file = "/etc/sudoers.d/openconnect-gui"
	rule := fmt.Sprintf("%s ALL=(root) NOPASSWD: %s", user, helper.Path)
	install := fmt.Sprintf("sudo install -d -o root -m 755 %s && sudo install -o root -m 755 dist/openconnect-gui-helper %s",
		filepath.Dir(helper.Path), helper.Path)
	// tee writes stdin as root; a plain > redirect would run as the user.
	// Validate a temp file before moving it in: a broken sudoers file breaks sudo.
	cmd := fmt.Sprintf("echo '%s' | sudo tee %s.new >/dev/null && sudo chmod 440 %s.new && sudo visudo -cf %s.new && sudo mv %s.new %s",
		rule, file, file, file, file, file)
	copyBtn := func(s string) *widget.Button {
		return widget.NewButton("Copy", func() { u.app.Clipboard().SetContent(s) })
	}
	title := widget.NewLabel("Setup · passwordless sudo · one-time")
	title.TextStyle.Bold = true
	u.setup = container.NewVBox(card(container.NewVBox(
		title,
		hint("The app runs as your user and starts the VPN through a small root-owned helper that "+
			"only accepts connect and disconnect, with checked arguments. sudo needs this rule:"),
		container.NewBorder(nil, nil, nil, copyBtn(rule), monoLabel(rule)),
		hint("If the helper is not installed (install.sh does this): from a source checkout run "+
			"go build -o dist/ ./cmd/... and then, in the same directory:"),
		container.NewBorder(nil, nil, nil, copyBtn(install), monoLabel(install)),
		hint("Then add the sudo rule:"),
		container.NewBorder(nil, nil, nil, copyBtn(cmd), monoLabel(cmd)),
		hint("The rule allows only the helper, never openconnect itself, so it cannot be used to run "+
			"other commands as root. "+
			"Then press Preflight to confirm."),
	)))
	u.setup.Hide()
	return u.setup
}

func (u *UI) logCard() fyne.CanvasObject {
	u.logList = widget.NewList(
		func() int { return len(u.log) },
		func() fyne.CanvasObject {
			t := canvas.NewText("", subtext0)
			t.TextStyle.Monospace, t.TextSize = true, 11.5
			return t
		},
		func(i widget.ListItemID, o fyne.CanvasObject) {
			t := o.(*canvas.Text)
			t.Text, t.Color = u.log[i], logColor(u.log[i])
			t.Refresh()
		})
	bg := canvas.NewRectangle(crust)
	bg.CornerRadius, bg.StrokeColor, bg.StrokeWidth = 12, surface0, 1
	title := widget.NewLabel("Log")
	title.TextStyle.Bold = true
	// canvas.Text can't be selected, so copying goes through this button.
	u.logCopy = widget.NewButton("Copy", func() {
		u.app.Clipboard().SetContent(strings.Join(u.log, "\n"))
		u.note("log copied to clipboard")
	})
	return container.NewVBox(container.NewBorder(nil, nil, nil, u.logCopy, title),
		container.NewStack(bg, minSize(0, 220), container.NewPadded(u.logList)))
}

// ---- helpers ---------------------------------------------------------------

func card(content fyne.CanvasObject) fyne.CanvasObject {
	bg := canvas.NewRectangle(mantle)
	bg.CornerRadius, bg.StrokeColor, bg.StrokeWidth = 12, surface0, 1
	return container.NewStack(bg, container.New(layout.NewCustomPaddedLayout(10, 10, 12, 12), content))
}

func minSize(w, h float32) fyne.CanvasObject {
	r := canvas.NewRectangle(color.Transparent)
	r.SetMinSize(fyne.NewSize(w, h))
	return r
}

func entry(placeholder string, set func(*config.Profile, string), u *UI) *widget.Entry {
	e := widget.NewEntry()
	e.PlaceHolder = placeholder
	e.OnChanged = func(s string) { u.edited(func(p *config.Profile) { set(p, s) }) }
	return e
}

func row(label string, w fyne.CanvasObject) fyne.CanvasObject {
	l := dim(label)
	return container.NewBorder(nil, nil, container.NewStack(minSize(78, 0), l), nil, w)
}

func dim(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.Importance = widget.LowImportance
	return l
}

func hint(s string) *widget.Label {
	l := dim(s)
	l.Wrapping = fyne.TextWrapWord
	return l
}

func wrapLabel(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.Wrapping = fyne.TextWrapWord
	return l
}

func monoLabel(s string) *widget.Label {
	l := widget.NewLabel(s)
	l.TextStyle.Monospace = true
	l.Wrapping = fyne.TextWrapBreak
	l.Selectable = true
	return l
}

func withAlpha(c color.Color, a uint8) color.Color {
	n := color.NRGBAModel.Convert(c).(color.NRGBA)
	n.A = a
	return n
}
