package main

import (
	"bytes"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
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
	u := utf16.Encode([]rune(script))
	b := make([]byte, 2*len(u))
	for i, v := range u {
		binary.LittleEndian.PutUint16(b[2*i:], v)
	}
	return run("powershell", "-NoProfile", "-ExecutionPolicy", "Bypass", "-EncodedCommand", base64.StdEncoding.EncodeToString(b))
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

func winLnk(folder, args, icon, desc string, create bool) {
	cond := "(Test-Path $p)"
	if create {
		cond = "$true"
	}
	ps(fmt.Sprintf("$p=Join-Path ([Environment]::GetFolderPath('%s')) '%s.lnk';if(%s){"+
		"$s=(New-Object -ComObject WScript.Shell).CreateShortcut($p);$s.TargetPath='%s';"+
		"$s.Arguments='%s';$s.IconLocation='%s';$s.Description='%s';$s.Save()}",
		folder, name, cond, q(installed), args, q(icon), q(desc)))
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
func install(self string) error {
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
		msg := "SETUP installed"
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
	shortcut(stateOf(c, f), true)
	autostart()
	startTray()
	if managed == 0 { // first run: let the user choose what to manage
		time.Sleep(time.Second)
		openURL("http://" + addr + "/")
	}
	return nil
}

func uninstall() error {
	quitRunning()
	switch goos {
	case "windows":
		ps("'Desktop','Startup'|%{Remove-Item (Join-Path ([Environment]::GetFolderPath($_)) '" + name + ".lnk') -ErrorAction SilentlyContinue}")
	case "darwin":
		os.RemoveAll(macApp)
		os.Remove(macAgent)
	default:
		os.Remove(filepath.Join(linuxDesktopDir(), "hostflip.desktop"))
		os.Remove(linuxAutostart)
	}
	pathSetup(false)
	c := loadConfig()
	if c.Granted {
		elevate(false)
		c.Granted = false
		os.WriteFile(confPath, c.encode(false), 0o644)
	}
	fmt.Println("Removed shortcut, autostart and terminal command. Your hosts file was left as it is.\nDelete " + data + " to remove the rest.")
	return nil
}
