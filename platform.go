package main

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"html"
	"image"
	"image/color"
	"image/png"
	"io"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"
	"unicode/utf16"
)

// ---------- icons (drawn in code, no image files shipped) ----------

var colors = map[string]color.NRGBA{
	"on": {0x16, 0xa3, 0x4a, 255}, "off": {0xdc, 0x26, 0x26, 255},
	"mixed": {0xf5, 0x9e, 0x0b, 255}, "none": {0x6b, 0x72, 0x80, 255},
}

// render draws the power button (coloured disc, white power symbol) at n x n pixels.
func render(st string, n int) []byte {
	c := colors[st]
	img := image.NewNRGBA(image.Rect(0, 0, n, n))
	const ss = 4 // supersampling for smooth edges
	for y := 0; y < n; y++ {
		for x := 0; x < n; x++ {
			bg, fg := 0, 0
			for sy := 0; sy < ss; sy++ {
				for sx := 0; sx < ss; sx++ {
					px := (float64(x)+(float64(sx)+.5)/ss)/float64(n)*2 - 1
					py := (float64(y)+(float64(sy)+.5)/ss)/float64(n)*2 - 1
					d := math.Hypot(px, py)
					if d > 0.97 {
						continue
					}
					bg++
					ring := d > 0.33 && d < 0.55 && !(py < 0 && math.Abs(px) < 0.62*d)
					bar := math.Abs(px) < 0.105 && py > -0.66 && py < 0.03
					if ring || bar {
						fg++
					}
				}
			}
			if bg == 0 {
				continue
			}
			mix := func(v uint8) uint8 { return uint8((int(v)*(bg-fg) + 255*fg) / bg) }
			img.SetNRGBA(x, y, color.NRGBA{mix(c.R), mix(c.G), mix(c.B), uint8(bg * 255 / (ss * ss))})
		}
	}
	var buf bytes.Buffer
	png.Encode(&buf, img)
	return buf.Bytes()
}

// ico packs PNG images of several sizes into a Windows .ico file.
func ico(st string) []byte {
	sizes := []int{16, 20, 24, 32, 48, 256}
	var head, body bytes.Buffer
	binary.Write(&head, binary.LittleEndian, []uint16{0, 1, uint16(len(sizes))})
	offset := 6 + 16*len(sizes)
	for _, n := range sizes {
		p := render(st, n)
		head.Write([]byte{byte(n), byte(n), 0, 0}) // byte(256) == 0, which means 256
		binary.Write(&head, binary.LittleEndian, []uint16{1, 32})
		binary.Write(&head, binary.LittleEndian, []uint32{uint32(len(p)), uint32(offset)})
		body.Write(p)
		offset += len(p)
	}
	return append(head.Bytes(), body.Bytes()...)
}

func trayIcon(st string) []byte {
	if goos == "windows" {
		return ico(st)
	}
	return render(st, 64)
}

func iconFile(st string) string {
	return filepath.Join(data, "icons", st+map[bool]string{true: ".ico", false: ".png"}[goos == "windows"])
}

func writeIcons() {
	os.MkdirAll(filepath.Join(data, "icons"), 0o755)
	for st := range colors {
		if goos == "windows" {
			os.WriteFile(iconFile(st), ico(st), 0o644)
		} else {
			os.WriteFile(iconFile(st), render(st, 256), 0o644)
		}
	}
}

// ---------- small helpers ----------

func exists(p string) bool { _, err := os.Stat(p); return err == nil }

func run(prog string, args ...string) (string, error) {
	c := exec.Command(prog, args...)
	hide(c)
	out, err := c.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// ps runs a PowerShell script (ships with Windows; -EncodedCommand avoids quoting trouble).
func ps(script string) (string, error) {
	out, err := psCmd(script).CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func psCmd(script string) *exec.Cmd {
	u := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(u))
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[2*i:], v)
	}
	c := exec.Command("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-EncodedCommand", base64.StdEncoding.EncodeToString(b))
	hide(c)
	return c
}

const winAppID = `HKCU:\Software\Classes\AppUserModelId\` + name // lets Windows show notifications under our name

// notify shows a desktop notification. It does not wait for it: the switch is already done.
func notify(title, body string) {
	var c *exec.Cmd
	switch goos {
	case "windows":
		x := `<toast><visual><binding template="ToastGeneric"><text>` + html.EscapeString(title) + `</text><text>` + html.EscapeString(body) + `</text></binding></visual></toast>`
		c = psCmd("$k='" + winAppID + "';if(!(Test-Path $k)){New-Item $k -Force|Out-Null;Set-ItemProperty $k DisplayName '" + name + "'};" +
			"[Windows.UI.Notifications.ToastNotificationManager,Windows.UI.Notifications,ContentType=WindowsRuntime]|Out-Null;" +
			"[Windows.Data.Xml.Dom.XmlDocument,Windows.Data.Xml.Dom.XmlDocument,ContentType=WindowsRuntime]|Out-Null;" +
			"$x=New-Object Windows.Data.Xml.Dom.XmlDocument;$x.LoadXml('" + q(x) + "');" +
			"[Windows.UI.Notifications.ToastNotificationManager]::CreateToastNotifier('" + name + "').Show((New-Object Windows.UI.Notifications.ToastNotification $x))")
	case "darwin":
		c = exec.Command("osascript", "-e", fmt.Sprintf("display notification %q with title %q subtitle %q", body, name, title))
	default:
		p, err := exec.LookPath("notify-send")
		if err != nil {
			return
		}
		c = exec.Command(p, "-a", name, name+": "+title, body)
	}
	if c.Start() == nil {
		go c.Wait()
	}
}

func q(s string) string { return strings.ReplaceAll(s, "'", "''") }

func flushDNS() {
	switch goos {
	case "windows":
		run("ipconfig", "/flushdns")
	case "darwin":
		run("dscacheutil", "-flushcache")
	}
}

func writable() bool {
	f, err := os.OpenFile(hostsPath, os.O_WRONLY|os.O_APPEND, 0)
	if err == nil {
		f.Close()
	}
	return err == nil
}

// elevate shows ONE admin prompt. grant: let this user edit the hosts file (and, on macOS and
// Linux, put the `hostflip` command in /usr/local/bin). Otherwise: take both back.
func elevate(grant bool) {
	u, err := user.Current()
	if err != nil {
		return
	}
	if goos == "windows" {
		arg := fmt.Sprintf(`"%s" /grant "%s:M"`, hostsPath, u.Username)
		if !grant {
			arg = fmt.Sprintf(`"%s" /remove:g "%s"`, hostsPath, u.Username)
		}
		ps("Start-Process icacls -ArgumentList '" + q(arg) + "' -Verb RunAs -Wait -WindowStyle Hidden")
		return
	}
	sh := fmt.Sprintf("chown root '%s'; rm -f /usr/local/bin/hostflip", hostsPath)
	if grant {
		sh = fmt.Sprintf("chown '%s' '%s'; mkdir -p /usr/local/bin; ln -sf '%s' /usr/local/bin/hostflip", u.Username, hostsPath, installed)
	}
	if goos == "darwin" {
		run("osascript", "-e", `do shell script "`+sh+`" with administrator privileges`)
	} else if _, err := exec.LookPath("pkexec"); err == nil && os.Getenv("DISPLAY")+os.Getenv("WAYLAND_DISPLAY") != "" {
		run("pkexec", "sh", "-c", sh)
	} else {
		c := exec.Command("sudo", "sh", "-c", sh)
		c.Stdin, c.Stdout, c.Stderr = os.Stdin, os.Stdout, os.Stderr
		c.Run()
	}
}

// ---------- desktop shortcut, start at login, terminal command ----------

// winFolder gives PowerShell the user's Desktop or Startup folder.
func winFolder(kind string) string {
	if d := os.Getenv("HOSTFLIP_TEST_FOLDERS"); d != "" { // for testing next to a real install
		return "'" + q(filepath.Join(d, kind)) + "'"
	}
	return "([Environment]::GetFolderPath('" + kind + "'))"
}

func winLnk(folder, args, icon, desc string, create bool) {
	cond := "(Test-Path $p)"
	if create {
		cond = "$true"
	}
	ps(fmt.Sprintf("$p=Join-Path %s '%s.lnk';if(%s){"+
		"$s=(New-Object -ComObject WScript.Shell).CreateShortcut($p);$s.TargetPath='%s';"+
		"$s.Arguments='%s';$s.IconLocation='%s';$s.Description='%s';$s.Save()}",
		winFolder(folder), name, cond, q(installed), args, q(icon), q(desc)))
}

func linuxDesktopDir() string {
	if d, err := run("xdg-user-dir", "DESKTOP"); err == nil && d != "" {
		return d
	}
	return filepath.Join(home, "Desktop")
}

func desktopEntry(path, args, icon string) {
	os.MkdirAll(filepath.Dir(path), 0o755)
	os.WriteFile(path, []byte(fmt.Sprintf("[Desktop Entry]\nType=Application\nName=%s\nExec=\"%s\" %s\nIcon=%s\nTerminal=false\n",
		name, installed, args, icon)), 0o755)
	run("gio", "set", path, "metadata::trusted", "true")
}

var (
	macApp         = filepath.Join(home, "Desktop", name+".app")
	macAgent       = filepath.Join(home, "Library", "LaunchAgents", "local.hostflip.plist")
	linuxAutostart = filepath.Join(home, ".config", "autostart", "hostflip.desktop")
	localBin       = filepath.Join(home, ".local", "bin", "hostflip")
	shownState     = "" // what the desktop shortcut shows now, as far as this process knows
)

// shortcut creates (setup) or refreshes the desktop shortcut so its icon shows the state.
func shortcut(st string, create bool) {
	if !create && st == shownState {
		return
	}
	shownState = st
	switch goos {
	case "windows":
		winLnk("Desktop", "toggle --via=shortcut", iconFile(st), "Hosts: "+stateNames[st]+" - double-click to switch", create)
		refreshIcons()
	case "darwin":
		if create {
			bin := filepath.Join(macApp, "Contents", "MacOS")
			os.MkdirAll(bin, 0o755)
			os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\nexec \""+installed+"\" toggle --via=shortcut\n"), 0o755)
			os.WriteFile(filepath.Join(macApp, "Contents", "Info.plist"), []byte(`<?xml version="1.0" encoding="UTF-8"?>`+
				`<plist version="1.0"><dict><key>CFBundleExecutable</key><string>`+name+`</string>`+
				`<key>CFBundleIdentifier</key><string>local.hostflip.toggle</string>`+
				`<key>LSUIElement</key><true/></dict></plist>`), 0o644)
		}
		if exists(macApp) { // custom Finder icon, via the scripting bridge that ships with macOS
			run("osascript", "-l", "JavaScript", "-e", fmt.Sprintf(`ObjC.import("AppKit");`+
				`$.NSWorkspace.sharedWorkspace.setIconForFileOptions($.NSImage.alloc.initWithContentsOfFile(%q), %q, 0)`,
				iconFile(st), macApp))
		}
	default:
		if f := filepath.Join(linuxDesktopDir(), "hostflip.desktop"); create || exists(f) {
			desktopEntry(f, "toggle --via=shortcut", iconFile(st))
		}
	}
}

func autostart() {
	switch goos {
	case "windows":
		winLnk("Startup", "tray", iconFile("on"), name+" tray", true)
	case "darwin":
		os.MkdirAll(filepath.Dir(macAgent), 0o755)
		os.WriteFile(macAgent, []byte(`<?xml version="1.0" encoding="UTF-8"?><plist version="1.0"><dict>`+
			`<key>Label</key><string>local.hostflip</string><key>RunAtLoad</key><true/>`+
			`<key>ProgramArguments</key><array><string>`+installed+`</string><string>tray</string></array>`+
			`</dict></plist>`), 0o644)
	default:
		desktopEntry(linuxAutostart, "tray", iconFile("on"))
	}
}

// pathSetup makes `hostflip` work in a terminal.
func pathSetup(add bool) {
	if goos != "windows" {
		os.Remove(localBin)
		if add {
			os.MkdirAll(filepath.Dir(localBin), 0o755)
			os.Symlink(installed, localBin)
		}
		return
	}
	// The program has no console window (so double-click and the tray stay silent). These two
	// wrappers pipe its output, which makes terminals wait for it and show what it prints.
	os.RemoveAll(binDir)
	if add {
		os.MkdirAll(binDir, 0o755)
		os.WriteFile(filepath.Join(binDir, "hostflip.cmd"), []byte("@echo off\r\n\"%~dp0..\\hostflip.exe\" %* 2>&1 | findstr \"^\"\r\n"), 0o644)
		os.WriteFile(filepath.Join(binDir, "hostflip"), []byte("#!/bin/sh\n\"$(dirname \"$0\")/../hostflip.exe\" \"$@\" 2>&1 | cat\n"), 0o755)
	}
	// Edit the user's PATH in the registry directly. The usual .NET call also tells every open
	// window about the change and waits for each one, which can take the best part of a minute;
	// here that announcement runs in the background instead.
	out, _ := ps(fmt.Sprintf("$k=Get-Item 'HKCU:Environment';$b='%s';$old=[string]$k.GetValue('Path','','DoNotExpandEnvironmentNames');"+
		"$p=@($old -split ';' | ?{$_ -and $_ -ne $b});if(%s){$p+=$b};$new=$p -join ';';"+
		"if($new -ne $old){Set-ItemProperty 'HKCU:Environment' Path $new -Type ExpandString;'changed'}", q(binDir), map[bool]string{true: "$true", false: "$false"}[add]))
	if strings.Contains(out, "changed") {
		c := exec.Command("powershell", "-NoProfile", "-Command", "[Environment]::SetEnvironmentVariable('HOSTFLIP_REFRESH',$null,'User')")
		detach(c)
		c.Start()
	}
}

// ---------- install / uninstall ----------

func quitRunning() {
	req, _ := http.NewRequest("POST", "http://"+addr+"/api/quit", nil)
	req.Header.Set("X-Hostflip", "1")
	if resp, err := (&http.Client{Timeout: time.Second}).Do(req); err == nil {
		resp.Body.Close()
		time.Sleep(1500 * time.Millisecond)
	}
}

func startTray() {
	c := exec.Command(installed, "tray")
	detach(c)
	c.Start()
}

func openConfig() {
	startTray() // does nothing if it is already running
	time.Sleep(700 * time.Millisecond)
	openURL("http://" + addr + "/")
}

// install copies this program to ~/.hostflip and sets everything up. Safe to run again (= update).
func install(self string, quiet bool) error {
	via = "setup"
	quitRunning()
	if err := os.MkdirAll(data, 0o755); err != nil {
		return err
	}
	os.Remove(installed + ".old")
	os.Rename(installed, installed+".old") // a running .exe can be renamed but not overwritten
	b, err := os.ReadFile(self)
	if err == nil {
		err = os.WriteFile(installed, b, 0o755)
	}
	if err != nil {
		return err
	}
	os.Remove(installed + ".old")
	writeIcons()
	if !exists(hostsPath) { // not where this system usually keeps it: finish setup, the Configure screen asks where it is
		pathSetup(true)
		autostart()
		startTray()
		time.Sleep(time.Second)
		openURL("http://" + addr + "/")
		return nil
	}
	granted := false
	if !writable() {
		elevate(true)
		granted = writable()
	}
	if !writable() {
		return fmt.Errorf("no permission to edit %s.\nAdmin approval is needed once - start %s again and accept the prompt.", hostsPath, name)
	}
	// A config placed next to the download is imported, so a team can hand out both together.
	var shared []byte
	for _, p := range []string{filepath.Join(filepath.Dir(self), "hostflip-config.json"), filepath.Join(filepath.Dir(self), "..", "Resources", "hostflip-config.json")} {
		if shared == nil {
			shared, _ = os.ReadFile(p)
		}
	}
	managed := 0
	err = act(func(c *Config, f *hostsFile) (string, error) {
		c.Granted = c.Granted || granted
		msg := "SETUP installed " + version
		if shared != nil {
			if m, err := doImport(shared, "hostflip-config.json")(c, f); err == nil {
				msg = m
			}
		}
		managed = len(c.Hosts)
		return msg, nil
	})
	if err != nil {
		return err
	}
	pathSetup(true)
	c, f := loadConfig(), (*hostsFile)(nil)
	if f, err = readHosts(); err != nil {
		return err
	}
	if c.Desktop != nil && *c.Desktop { // only if the user said yes; the Configure screen asks
		shortcut(stateOf(c, f), true)
	}
	autostart()
	startTray()
	if !quiet && (managed == 0 || c.Desktop == nil) { // first run: choose what to manage, shortcut or not
		time.Sleep(time.Second)
		openURL("http://" + addr + "/")
	}
	return nil
}

// setDesktop records the user's choice about the desktop shortcut and applies it.
func setDesktop(on bool, by string) error {
	err := actVia(by, func(c *Config, f *hostsFile) (string, error) {
		c.Desktop = &on
		return map[bool]string{true: "DESKTOP shortcut added", false: "DESKTOP shortcut removed"}[on], nil
	})
	if err != nil {
		return err
	}
	shownState = ""
	if !on {
		removeShortcut()
		return nil
	}
	f, err := readHosts()
	if err != nil {
		return err
	}
	shortcut(stateOf(loadConfig(), f), true)
	return nil
}

func removeShortcut() {
	switch goos {
	case "windows":
		ps("Remove-Item (Join-Path " + winFolder("Desktop") + " '" + name + ".lnk') -ErrorAction SilentlyContinue")
		refreshIcons()
	case "darwin":
		os.RemoveAll(macApp)
	default:
		os.Remove(filepath.Join(linuxDesktopDir(), "hostflip.desktop"))
	}
}

// uninstall removes everything Hostflip added to the machine. The hosts file is left as it is.
// inTray: called from the running tray (Configure screen), which then quits itself.
func uninstall(inTray bool) error {
	if !inTray {
		quitRunning()
	}
	removeShortcut()
	switch goos {
	case "windows":
		ps("Remove-Item (Join-Path " + winFolder("Startup") + " '" + name + ".lnk') -ErrorAction SilentlyContinue;" +
			"Remove-Item '" + winAppID + "' -Recurse -ErrorAction SilentlyContinue")
	case "darwin":
		os.Remove(macAgent)
	default:
		os.Remove(linuxAutostart)
	}
	pathSetup(false)
	if loadConfig().Granted {
		elevate(false)
	}
	if home != "" && filepath.Base(data) == ".hostflip" {
		removeDir(data) // program, config, log and icons
	}
	return nil
}

// ---------- updates (only when the user asks) ----------

// latestVersion asks GitHub which release is the newest. Nothing about this machine is sent.
func latestVersion() (string, error) {
	c := &http.Client{Timeout: 15 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	req, _ := http.NewRequest("GET", repo+"/releases/latest", nil)
	req.Header.Set("User-Agent", "hostflip")
	resp, err := c.Do(req)
	if err != nil {
		return "", fmt.Errorf("could not reach GitHub: %w", err)
	}
	resp.Body.Close()
	loc := resp.Header.Get("Location") // .../releases/tag/v1.2.3
	i := strings.LastIndex(loc, "/tag/")
	if i < 0 {
		return "", fmt.Errorf("no published version found")
	}
	return loc[i+5:], nil
}

// newer: is version a (like v1.2.3) later than b? A build without a proper version always updates.
func newer(a, b string) bool {
	parse := func(v string) (n [3]int, ok bool) {
		p := strings.Split(strings.TrimPrefix(v, "v"), ".")
		if len(p) != 3 {
			return n, false
		}
		for i, s := range p {
			x, err := strconv.Atoi(s)
			if err != nil {
				return n, false
			}
			n[i] = x
		}
		return n, true
	}
	x, okA := parse(a)
	y, okB := parse(b)
	if !okA || !okB {
		return okA
	}
	for i := range x {
		if x[i] != y[i] {
			return x[i] > y[i]
		}
	}
	return false
}

var updateFile = filepath.Join(data, "hostflip-update"+filepath.Ext(installed))

// applyUpdate downloads that version for this system and runs it. The new program then
// replaces the installed one and restarts the tray, exactly like a manual install.
func applyUpdate(tag string) error {
	asset := map[string]string{"windows": "Hostflip-windows.exe", "darwin": "Hostflip-mac.zip"}[goos]
	if asset == "" {
		asset = "hostflip-linux-" + runtime.GOARCH
	}
	resp, err := (&http.Client{Timeout: 5 * time.Minute}).Get(repo + "/releases/download/" + tag + "/" + asset)
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return fmt.Errorf("download failed: %s has no file %s", tag, asset)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 200<<20))
	if err != nil {
		return fmt.Errorf("download failed: %w", err)
	}
	if goos == "darwin" { // the Mac download is a zipped app; take the program out of it
		zr, err := zip.NewReader(bytes.NewReader(body), int64(len(body)))
		if err != nil {
			return err
		}
		body = nil
		for _, zf := range zr.File {
			if strings.HasSuffix(zf.Name, "Contents/MacOS/"+name) {
				if r, err := zf.Open(); err == nil {
					body, _ = io.ReadAll(r)
					r.Close()
				}
			}
		}
	}
	if len(body) < 1<<20 {
		return fmt.Errorf("the download looks incomplete, nothing was changed")
	}
	if err := os.WriteFile(updateFile, body, 0o755); err != nil {
		return err
	}
	c := exec.Command(updateFile, "--quiet")
	detach(c)
	return c.Start()
}
