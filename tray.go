package main

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"strings"
	"sync"
	"time"

	"fyne.io/systray"
)

//go:embed ui.html
var uiHTML []byte

// tray shows the icon and serves the Configure screen on this machine only.
// It returns false, straight away, if a tray is already running.
var (
	isTray  bool
	changed = make(chan struct{}, 1) // something was switched: redraw now, do not wait for the next look
	desk    = make(chan string, 1)   // newest state for the desktop shortcut, which is slow to redraw
	busy    sync.Mutex
	lastDo  time.Time
)

func poke() {
	select {
	case changed <- struct{}{}:
	default:
	}
}

func wait() {
	select {
	case <-changed:
	case <-time.After(time.Second):
	}
}

func tray() bool {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return false
	}
	via, isTray = "tray", true
	go func() { time.Sleep(5 * time.Second); os.Remove(updateFile) }() // left over from an update
	go http.Serve(ln, http.HandlerFunc(serve))
	systray.Run(func() { go watch() }, func() {})
	return true
}

// do runs one tray click. A click that arrives while a switch is still running, or straight after
// one (the second half of a double-click), is dropped: otherwise it would switch back again.
func do(fn action) {
	if !busy.TryLock() {
		return
	}
	defer busy.Unlock()
	if time.Since(lastDo) < 600*time.Millisecond {
		return
	}
	err := act(fn)
	lastDo = time.Now()
	if err != nil {
		alert(err.Error())
	}
}

func onClick(item *systray.MenuItem, fn func()) {
	go func() {
		for range item.ClickedCh {
			fn()
		}
	}()
}

// watch keeps icon, tooltip, menu and desktop shortcut in step with the hosts file and config.
func watch() {
	if goos == "windows" { // left click switches all; on macOS/Linux a click opens the menu, as usual there
		systray.SetOnTapped(func() { do(doSet("all", "", nil)) })
	}
	go func() {
		for st := range desk {
			shortcut(st, false)
		}
	}()
	last := ""
	for ; ; wait() {
		c := loadConfig()
		f, err := readHosts()
		if err != nil {
			continue
		}
		st := stateOf(c, f)
		key := st
		for _, h := range c.Hosts {
			key += fmt.Sprint("|", h.key(), h.Group, f.isOn(h.key()))
		}
		if key == last {
			continue
		}
		last = key
		systray.SetIcon(trayIcon(st))
		systray.SetTooltip(name + ": " + stateNames[st])
		select { // hand the shortcut the newest state, replacing one it has not got to yet
		case <-desk:
		default:
		}
		desk <- st

		systray.ResetMenu()
		if len(c.Hosts) == 0 {
			systray.AddMenuItem("Nothing managed yet", "").Disable()
		} else {
			title := "Turn all ON"
			if st != "off" {
				title = "Turn all OFF"
			}
			onClick(systray.AddMenuItem(title, ""), func() { do(doSet("all", "", nil)) })
		}
		hostItem := func(h Host, indent string) {
			k := h.key()
			onClick(systray.AddMenuItemCheckbox(indent+h.text(), "", f.isOn(k)), func() { do(doSet("host", k, nil)) })
		}
		for _, g := range c.groups() {
			g := g
			systray.AddSeparator()
			allOn := true
			for _, h := range c.Hosts {
				allOn = allOn && (h.Group != g || f.isOn(h.key()))
			}
			onClick(systray.AddMenuItemCheckbox(g, "Switch the whole group", allOn), func() { do(doSet("group", g, nil)) })
			for _, h := range c.Hosts {
				if h.Group == g {
					hostItem(h, "      ")
				}
			}
		}
		first := true
		for _, h := range c.Hosts {
			if h.Group == "" {
				if first {
					systray.AddSeparator()
					first = false
				}
				hostItem(h, "")
			}
		}
		systray.AddSeparator()
		onClick(systray.AddMenuItem("Configure...", ""), func() { openURL("http://" + addr + "/") })
		onClick(systray.AddMenuItem("Quit", ""), systray.Quit)
	}
}

// ---------- Configure screen (local web page) ----------

type uiHost struct {
	Key     string   `json:"key"`
	IP      string   `json:"ip"`
	Names   []string `json:"names"`
	Group   string   `json:"group"`
	On      bool     `json:"on"`
	Note    string   `json:"note"`
	Missing bool     `json:"missing"`
}

type uiState struct {
	State     string   `json:"state"`
	Version   string   `json:"version"`
	Desktop   *bool    `json:"desktop"` // desktop shortcut: true, false, or null = not asked yet
	Notify    bool     `json:"notify"`
	HostsFile string   `json:"hostsFile"`
	OS        string   `json:"os"`
	Problem   string   `json:"problem"` // set when the hosts file cannot be read
	Config    string   `json:"configFile"`
	Groups    []string `json:"groups"`
	Managed   []uiHost `json:"managed"`
	Other     []uiHost `json:"other"`
	Log       []string `json:"log"`
}

func snapshot() (*uiState, error) {
	c := loadConfig()
	s := &uiState{State: "none", Version: version, Desktop: c.Desktop, Notify: c.Notify == nil || *c.Notify, HostsFile: hostsPath, OS: osNames[goos], Config: confPath,
		Groups: c.groups(), Managed: []uiHost{}, Other: []uiHost{}, Log: readLog()}
	f, err := readHosts()
	if err != nil { // the page then asks where the hosts file is
		s.Problem = "Hostflip looked for the " + s.OS + " hosts file at " + hostsPath + " and could not read it."
		return s, nil
	}
	s.State = stateOf(c, f)
	for _, h := range c.Hosts {
		u := uiHost{Key: h.key(), IP: h.IP, Names: h.Names, Group: h.Group, On: f.isOn(h.key())}
		idx := f.find(h.key())
		u.Missing = len(idx) == 0
		if !u.Missing {
			u.Note = f.lines[idx[0]].note
		}
		s.Managed = append(s.Managed, u)
	}
	seen := map[string]bool{}
	for _, l := range f.lines {
		if k := l.h.key(); l.host && c.index(k) < 0 && !seen[k] {
			seen[k] = true
			s.Other = append(s.Other, uiHost{Key: k, IP: l.h.IP, Names: l.h.Names, On: f.isOn(k), Note: l.note})
		}
	}
	return s, nil
}

type uiOp struct {
	Op     string `json:"op"`
	Target string `json:"target"` // all | group | host
	Name   string `json:"name"`   // group name or host key
	On     *bool  `json:"on"`
	Key    string `json:"key"`
	IP     string `json:"ip"`
	Names  string `json:"names"`
	Group  string `json:"group"`
	To     string `json:"to"`
	URL    string `json:"url"`
	Config string `json:"config"`
}

func serve(w http.ResponseWriter, r *http.Request) {
	// Only this machine's own page may talk to us: a web page elsewhere cannot use this Host
	// name (blocks DNS rebinding) and cannot send the custom header (blocks cross-site requests).
	api := strings.HasPrefix(r.URL.Path, "/api/")
	if (r.Host != addr && r.Host != "localhost"+addr[strings.Index(addr, ":"):]) || (api && r.Header.Get("X-Hostflip") == "") {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	fail := func(err error) { http.Error(w, err.Error(), http.StatusBadRequest) }
	switch r.URL.Path {
	case "/":
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(uiHTML)
	case "/sw.js":
		w.Header().Set("Content-Type", "application/javascript")
		w.Header().Set("Cache-Control", "no-cache")
		w.Write([]byte(swJS))
	case "/favicon.ico":
		if c, f := loadConfig(), (*hostsFile)(nil); true {
			st := "none"
			if f, _ = readHosts(); f != nil {
				st = stateOf(c, f)
			}
			w.Header().Set("Content-Type", "image/png")
			w.Write(render(st, 32))
		}
	case "/api/state":
		s, err := snapshot()
		if err != nil {
			fail(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(s)
	case "/api/export":
		w.Header().Set("Content-Type", "application/json")
		w.Write(loadConfig().encode(true))
	case "/api/update/check":
		tag, err := latestVersion()
		if err != nil {
			fail(err)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"current": version, "latest": tag, "available": newer(tag, version)})
	case "/api/update/apply":
		tag, err := latestVersion()
		if err == nil && r.Method == "POST" {
			err = applyUpdate(tag)
		}
		if err != nil {
			fail(err)
		}
	case "/api/uninstall":
		if r.Method != "POST" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		go func() {
			time.Sleep(300 * time.Millisecond) // let this answer reach the page first
			uninstall(true)
			systray.Quit()
		}()
	case "/api/quit":
		go func() { time.Sleep(200 * time.Millisecond); systray.Quit() }()
	case "/api/op":
		var o uiOp
		body, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if err := json.Unmarshal(body, &o); err != nil || r.Method != "POST" {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if o.Op == "hostsfile" {
			if err := setHostsFile(o.Name, "configure"); err != nil {
				fail(err)
			}
			return
		}
		if o.Op == "notify" && o.On != nil {
			if err := setNotify(*o.On, "configure"); err != nil {
				fail(err)
			}
			return
		}
		if o.Op == "desktop" && o.On != nil {
			if err := setDesktop(*o.On, "configure"); err != nil {
				fail(err)
			}
			return
		}
		var fn action
		switch o.Op {
		case "set":
			fn = doSet(o.Target, o.Name, o.On)
		case "save":
			fn = doSave(o.Key, o.IP, strings.Fields(o.Names), o.Group)
		case "unmanage":
			fn = doRemove("host", o.Key, false)
		case "delete":
			fn = doRemove("host", o.Key, true)
		case "editline":
			fn = doLine(o.Key, o.IP, strings.Fields(o.Names), false)
		case "deleteline":
			fn = doLine(o.Key, "", nil, true)
		case "rename":
			fn = doRename(o.Name, o.To)
		case "import":
			raw, from := []byte(o.Config), "a file"
			if o.URL != "" {
				if !strings.HasPrefix(o.URL, "http://") && !strings.HasPrefix(o.URL, "https://") {
					fail(fmt.Errorf("the address must start with http:// or https://"))
					return
				}
				var err error
				if raw, err = fetchConfig(o.URL); err != nil {
					fail(err)
					return
				}
				from = o.URL
			}
			fn = doImport(raw, from)
		default:
			http.Error(w, "unknown op", http.StatusBadRequest)
			return
		}
		if err := actVia("configure", fn); err != nil {
			fail(err)
		}
	default:
		http.NotFound(w, r)
	}
}

func openURL(url string) {
	switch goos {
	case "windows":
		exec.Command("rundll32", "url.dll,FileProtocolHandler", url).Start()
	case "darwin":
		exec.Command("open", url).Start()
	default:
		exec.Command("xdg-open", url).Start()
	}
}

// swJS keeps a copy of the Configure page in the browser. If Hostflip stops (or a security scanner
// stops it), opening or reloading the page still works and can say what happened, instead of the
// browser's own "connection refused" error.
const swJS = `const C = 'hostflip-page';
self.addEventListener('install', e => { self.skipWaiting(); e.waitUntil(caches.open(C).then(c => c.add('/'))); });
self.addEventListener('activate', e => e.waitUntil(self.clients.claim()));
self.addEventListener('fetch', e => {
  if (e.request.mode !== 'navigate') return;
  e.respondWith(fetch(e.request).then(res => {
    if (res.ok) { const copy = res.clone(); caches.open(C).then(c => c.put('/', copy)); }
    return res;
  }).catch(() => caches.match('/')));
});
`
