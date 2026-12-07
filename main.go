// Hostflip - switch hosts-file entries on and off from a tray icon, a desktop
// shortcut, a Configure screen or the terminal.
//
// Where things live:
//   - on/off state : the hosts file itself (a managed line is active or commented out)
//   - what we manage: ~/.hostflip/config.json (hosts and their groups)
//   - history       : ~/.hostflip/hostflip.log (last 20 actions)
package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	name    = "Hostflip"
	repo    = "https://github.com/mihirbhadak/Hostflip" // where updates come from
	logKeep = 20
	stamp   = "2006-01-02 15:04:05"
	usage   = `Hostflip - switch hosts-file entries on and off

  hostflip status                         show managed hosts and their state
  hostflip on|off|toggle [group|host]     switch everything, one group or one host
  hostflip add <ip> <name...> [--group G] manage a host (added switched off if new)
  hostflip remove <name>                  stop managing a host (its line stays)
  hostflip import <file|url>              add the hosts from a shared config
  hostflip export [file]                  write the config for sharing (default: screen)
  hostflip log                            last 20 actions
  hostflip config                         open the Configure screen
  hostflip desktop on|off                 add or remove the desktop shortcut
  hostflip notify on|off                  show a notification on every switch, or not
  hostflip update                         install the newest version, if there is one
  hostflip hosts-file [path]              show the hosts file in use, or set it if yours is elsewhere
  hostflip version                        show the installed version
  hostflip uninstall                      remove Hostflip (your hosts file stays as it is)`
)

var (
	goos      = runtime.GOOS
	home, _   = os.UserHomeDir()
	data      = filepath.Join(home, ".hostflip")
	confPath  = filepath.Join(data, "config.json")
	logPath   = filepath.Join(data, "hostflip.log")
	binDir    = filepath.Join(data, "bin")
	installed = filepath.Join(data, "hostflip"+map[bool]string{true: ".exe"}[goos == "windows"])
	hostsPath = "" // set by findHosts when the program starts
	osNames   = map[string]string{"windows": "Windows", "darwin": "macOS", "linux": "Linux"}
	version   = "dev"           // set at build time: -ldflags "-X main.version=v1.2.3"
	addr      = func() string { // tray local server: Configure screen + single-instance lock
		if a := os.Getenv("HOSTFLIP_ADDR"); a != "" { // for testing next to a real install
			return a
		}
		return "127.0.0.1:47812"
	}()
	via = "terminal" // who did it, for the log: terminal | tray | shortcut | configure | setup
	mu  sync.Mutex
)

// ---------- config.json ----------

type Host struct {
	IP    string   `json:"ip"`
	Names []string `json:"names"`
	Group string   `json:"-"`
}

type Config struct {
	Hosts     []Host
	Granted   bool   // setup gave this user write access to the hosts file (so uninstall takes it back)
	Desktop   *bool  // desktop shortcut wanted? nil = not asked yet
	HostsFile string // only set when the hosts file is not in the system's usual place
	Notify    *bool  // desktop notification on every switch? nil = yes
}

type fileGroup struct {
	Name  string `json:"name"`
	Hosts []Host `json:"hosts"`
}

type fileConfig struct {
	Groups    []fileGroup `json:"groups"`
	Ungrouped []Host      `json:"ungrouped"`
	Setup     *fileSetup  `json:"setup,omitempty"`
}

type fileSetup struct {
	GrantedHostsAccess bool   `json:"grantedHostsAccess"`
	DesktopShortcut    *bool  `json:"desktopShortcut,omitempty"`
	HostsFile          string `json:"hostsFile,omitempty"`
	Notifications      *bool  `json:"notifications,omitempty"`
}

var nameRe = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)

// key identifies a host entry: its IP plus its names, in any order.
func (h Host) key() string {
	n := append([]string{}, h.Names...)
	sort.Strings(n)
	return h.IP + " " + strings.Join(n, " ")
}

func (h Host) text() string { return h.IP + " " + strings.Join(h.Names, " ") }

func newHost(ip string, names []string, group string) (Host, error) {
	h := Host{IP: strings.TrimSpace(ip), Group: cleanGroup(group)}
	if net.ParseIP(h.IP) == nil {
		return h, fmt.Errorf("%q is not a valid IP address", ip)
	}
	for _, n := range names {
		if !nameRe.MatchString(n) {
			return h, fmt.Errorf("%q is not a valid host name", n)
		}
		h.Names = append(h.Names, strings.ToLower(n))
	}
	if len(h.Names) == 0 {
		return h, fmt.Errorf("at least one host name is needed")
	}
	return h, nil
}

func cleanGroup(g string) string {
	return strings.TrimSpace(strings.Map(func(r rune) rune {
		if r < 32 {
			return -1
		}
		return r
	}, g))
}

func (c *Config) index(key string) int {
	for i, h := range c.Hosts {
		if h.key() == key {
			return i
		}
	}
	return -1
}

func (c *Config) groups() []string {
	out := []string{} // never nil: the Configure screen receives it as a list even when empty
	seen := map[string]bool{}
	for _, h := range c.Hosts {
		if h.Group != "" && !seen[h.Group] {
			seen[h.Group] = true
			out = append(out, h.Group)
		}
	}
	return out
}

func decodeConfig(b []byte) (*Config, error) {
	var fc fileConfig
	c := &Config{}
	if len(strings.TrimSpace(string(b))) == 0 {
		return c, nil
	}
	if err := json.Unmarshal(b, &fc); err != nil {
		return c, fmt.Errorf("not a valid Hostflip config: %w", err)
	}
	add := func(hs []Host, group string) error {
		for _, h := range hs {
			n, err := newHost(h.IP, h.Names, group)
			if err != nil {
				return err
			}
			if c.index(n.key()) < 0 {
				c.Hosts = append(c.Hosts, n)
			}
		}
		return nil
	}
	for _, g := range fc.Groups {
		if err := add(g.Hosts, g.Name); err != nil {
			return c, err
		}
	}
	if err := add(fc.Ungrouped, ""); err != nil {
		return c, err
	}
	if fc.Setup != nil {
		c.Granted, c.Desktop, c.HostsFile = fc.Setup.GrantedHostsAccess, fc.Setup.DesktopShortcut, fc.Setup.HostsFile
		c.Notify = fc.Setup.Notifications
	}
	return c, nil
}

// encode writes the config as JSON. share=true leaves out the machine-specific part.
func (c *Config) encode(share bool) []byte {
	fc := fileConfig{Groups: []fileGroup{}, Ungrouped: []Host{}}
	for _, g := range c.groups() {
		fg := fileGroup{Name: g}
		for _, h := range c.Hosts {
			if h.Group == g {
				fg.Hosts = append(fg.Hosts, h)
			}
		}
		fc.Groups = append(fc.Groups, fg)
	}
	for _, h := range c.Hosts {
		if h.Group == "" {
			fc.Ungrouped = append(fc.Ungrouped, h)
		}
	}
	if (c.Granted || c.Desktop != nil || c.HostsFile != "" || c.Notify != nil) && !share {
		fc.Setup = &fileSetup{c.Granted, c.Desktop, c.HostsFile, c.Notify}
	}
	b, _ := json.MarshalIndent(fc, "", "  ")
	return append(b, '\n')
}

func loadConfig() *Config {
	b, _ := os.ReadFile(confPath)
	c, err := decodeConfig(b)
	if err != nil {
		fmt.Fprintln(os.Stderr, confPath+":", err)
	}
	return c
}

// ---------- hosts file ----------

// defaultHosts lists where this operating system keeps its hosts file, most usual place first.
func defaultHosts() []string {
	switch goos {
	case "windows":
		var out []string
		for _, root := range []string{os.Getenv("SystemRoot"), os.Getenv("windir"), `C:\Windows`} {
			if root != "" {
				out = append(out, filepath.Join(root, "System32", "drivers", "etc", "hosts"))
			}
		}
		return out
	case "darwin":
		return []string{"/etc/hosts", "/private/etc/hosts"}
	}
	return []string{"/etc/hosts"}
}

// findHosts picks the hosts file: the system's usual place if the file is there, otherwise
// the place the user gave. If neither exists it returns the usual place, and the Configure
// screen asks where the file is.
func findHosts() string {
	if p := os.Getenv("HOSTFLIP_HOSTS"); p != "" { // for testing
		return p
	}
	isFile := func(p string) bool { fi, err := os.Stat(p); return err == nil && !fi.IsDir() }
	for _, p := range defaultHosts() {
		if isFile(p) {
			return p
		}
	}
	if p := loadConfig().HostsFile; p != "" && isFile(p) {
		return p
	}
	return defaultHosts()[0]
}

// setHostsFile remembers where the hosts file is, for the rare machine where it is not in the usual place.
func setHostsFile(path, by string) error {
	path = strings.Trim(strings.TrimSpace(path), `"`)
	if fi, err := os.Stat(path); err != nil || fi.IsDir() {
		return fmt.Errorf("there is no file at %s", path)
	}
	mu.Lock()
	defer mu.Unlock()
	c := loadConfig()
	c.HostsFile = path
	os.MkdirAll(data, 0o755)
	if err := os.WriteFile(confPath, c.encode(false), 0o644); err != nil {
		return err
	}
	hostsPath = path
	logAdd("HOSTSFILE set to "+path, by)
	return nil
}

type line struct {
	raw  string
	host bool // an "IP name..." entry, active or commented out
	on   bool
	h    Host
	note string
}

// The comment Hostflip appends when it switches a line off.
var offRe = regexp.MustCompile(`\s*#\s*turned off by Hostflip[^#]*$`)

func parseLine(raw string) line {
	l := line{raw: raw, on: true}
	s := strings.TrimSpace(raw)
	if strings.HasPrefix(s, "#") {
		l.on = false
		s = strings.TrimLeft(s, "# \t")
	}
	s = offRe.ReplaceAllString(s, "")
	main, note, _ := strings.Cut(s, "#")
	f := strings.Fields(main)
	if len(f) < 2 {
		return l
	}
	h, err := newHost(f[0], f[1:], "")
	if err != nil {
		return l
	}
	l.host, l.h, l.note = true, h, strings.TrimSpace(note)
	return l
}

type hostsFile struct {
	lines []line
	bom   bool
	nl    string
}

var bom = []byte{0xEF, 0xBB, 0xBF}

func readHosts() (*hostsFile, error) {
	raw, err := os.ReadFile(hostsPath)
	if err != nil {
		return nil, err
	}
	f := &hostsFile{nl: "\n", bom: strings.HasPrefix(string(raw), string(bom))}
	if strings.Contains(string(raw), "\r\n") {
		f.nl = "\r\n"
	}
	text := strings.ReplaceAll(strings.TrimPrefix(string(raw), string(bom)), "\r\n", "\n")
	for _, l := range strings.Split(strings.TrimRight(text, "\n"), "\n") {
		f.lines = append(f.lines, parseLine(l))
	}
	return f, nil
}

func (f *hostsFile) text() string {
	raws := make([]string, len(f.lines))
	for i, l := range f.lines {
		raws[i] = l.raw
	}
	s := strings.Join(raws, f.nl) + f.nl
	if f.bom {
		s = string(bom) + s
	}
	return s
}

func (f *hostsFile) write() error {
	body := []byte(f.text())
	put := func() error { // in place: we only hold rights on the file, not its folder
		w, err := os.OpenFile(hostsPath, os.O_WRONLY|os.O_TRUNC, 0)
		if err != nil {
			return err
		}
		defer w.Close()
		_, err = w.Write(body)
		return err
	}
	err := put()
	if err != nil && os.IsPermission(err) {
		elevate(true) // permission was lost: ask for admin once more
		err = put()
	}
	if err != nil {
		return fmt.Errorf("cannot write %s: %w", hostsPath, err)
	}
	flushDNS()
	return nil
}

func (f *hostsFile) find(key string) (idx []int) {
	for i, l := range f.lines {
		if l.host && l.h.key() == key {
			idx = append(idx, i)
		}
	}
	return
}

func (f *hostsFile) isOn(key string) bool {
	for _, i := range f.find(key) {
		if f.lines[i].on {
			return true
		}
	}
	return false
}

func now() string { return time.Now().Format(stamp) }

// off comments a line out and says who did it and when. The original text is kept inside.
func (f *hostsFile) off(i int) {
	f.lines[i] = parseLine("# " + f.lines[i].raw + "  # turned off by Hostflip " + now())
}

// on removes the comment mark and our note, giving back the original line.
func (f *hostsFile) on(i int) {
	f.lines[i] = parseLine(strings.TrimLeft(offRe.ReplaceAllString(f.lines[i].raw, ""), "# \t"))
}

// set switches one host entry; it reports whether anything changed.
func (f *hostsFile) set(h Host, on bool) (changed bool) {
	idx := f.find(h.key())
	if !on {
		for _, i := range idx {
			if f.lines[i].on {
				f.off(i)
				changed = true
			}
		}
		return
	}
	if f.isOn(h.key()) {
		return false
	}
	if len(idx) == 0 {
		f.lines = append(f.lines, parseLine(h.text()))
	} else {
		f.on(idx[0])
	}
	return true
}

// ensure makes sure the entry has a line; a new one is added switched off.
func (f *hostsFile) ensure(h Host) {
	if len(f.find(h.key())) == 0 {
		f.lines = append(f.lines, parseLine(h.text()))
		f.off(len(f.lines) - 1)
	}
}

// rewrite changes an entry's address or names where it stands, keeping its on/off state and note.
func (f *hostsFile) rewrite(oldKey string, h Host) {
	for _, i := range f.find(oldKey) {
		old, note := f.lines[i], ""
		if old.note != "" {
			note = "  # " + old.note
		}
		f.lines[i] = parseLine(h.text() + note)
		if !old.on && offRe.MatchString(old.raw) {
			f.off(i) // we switched it off, so keep saying so
		} else if !old.on {
			f.lines[i] = parseLine("# " + h.text() + note) // commented out by hand: stays a plain comment
		}
	}
}

func (f *hostsFile) remove(key string) {
	var keep []line
	for _, l := range f.lines {
		if !(l.host && l.h.key() == key) {
			keep = append(keep, l)
		}
	}
	f.lines = keep
}

// conflict: the two entries send the same name to different addresses of the same kind.
func conflict(a, b Host) bool {
	ia, ib := net.ParseIP(a.IP), net.ParseIP(b.IP)
	if a.IP == b.IP || (ia.To4() == nil) != (ib.To4() == nil) {
		return false
	}
	for _, x := range a.Names {
		for _, y := range b.Names {
			if x == y {
				return true
			}
		}
	}
	return false
}

// switchHosts turns the targets on or off. Turning a host on turns off any managed host
// that conflicts with it, so a name never points to two places.
func switchHosts(c *Config, f *hostsFile, targets []Host, on bool) (n int) {
	done := map[string]bool{}
	for _, t := range targets {
		if on {
			skip := false
			var losers []Host
			for _, g := range c.Hosts {
				if g.key() != t.key() && conflict(t, g) && f.isOn(g.key()) {
					skip = skip || done[g.key()] // switched on a moment ago in this same action: it wins
					losers = append(losers, g)
				}
			}
			if skip {
				continue
			}
			for _, g := range losers {
				f.set(g, false)
			}
		}
		if f.set(t, on) {
			n++
		}
		done[t.key()] = true
	}
	return
}

func stateOf(c *Config, f *hostsFile) string {
	on := 0
	for _, h := range c.Hosts {
		if f.isOn(h.key()) {
			on++
		}
	}
	switch {
	case len(c.Hosts) == 0:
		return "none"
	case on == 0:
		return "off"
	case on == len(c.Hosts):
		return "on"
	}
	return "mixed"
}

var stateNames = map[string]string{"on": "ON", "off": "OFF", "mixed": "MIXED", "none": "nothing managed yet"}

// ---------- log ----------

func readLog() []string {
	b, _ := os.ReadFile(logPath)
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(string(b), "\r", ""), "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}

func logAdd(msg, by string) {
	l := append(readLog(), now()+"  "+msg+"  via "+by)
	if len(l) > logKeep {
		l = l[len(l)-logKeep:]
	}
	os.WriteFile(logPath, []byte(strings.Join(l, "\n")+"\n"), 0o644)
}

// ---------- actions ----------

type action func(c *Config, f *hostsFile) (logMsg string, err error)

// act runs one action against the config and the hosts file and saves whatever changed.
func act(fn action) error { return actVia(via, fn) }

func actVia(by string, fn action) error {
	mu.Lock()
	defer mu.Unlock()
	c := loadConfig()
	f, err := readHosts()
	if err != nil {
		return err
	}
	conf0, hosts0 := string(c.encode(false)), f.text()
	msg, err := fn(c, f)
	if err != nil {
		return err
	}
	if f.text() != hosts0 {
		if err := f.write(); err != nil {
			return err
		}
	}
	os.MkdirAll(data, 0o755)
	if conf := c.encode(false); string(conf) != conf0 {
		if err := os.WriteFile(confPath, conf, 0o644); err != nil {
			return err
		}
	}
	if msg != "" {
		logAdd(msg, by)
	}
	if on := strings.HasPrefix(msg, "ON "); (on || strings.HasPrefix(msg, "OFF ")) && (c.Notify == nil || *c.Notify) {
		what := strings.TrimSpace(msg[4:])
		if strings.HasPrefix(what, "all (") {
			what = "Everything" + what[3:]
		}
		notify(map[bool]string{true: "Switched ON", false: "Switched OFF"}[on], what+". Restart the browser if a site still shows the old server.")
	}
	if isTray {
		poke() // the tray redraws its icon, menu and the desktop shortcut right away
	} else {
		shortcut(stateOf(c, f), false)
	}
	return nil
}

func setNotify(on bool, by string) error {
	return actVia(by, func(c *Config, f *hostsFile) (string, error) {
		c.Notify = &on
		return map[bool]string{true: "NOTIFY on", false: "NOTIFY off"}[on], nil
	})
}

func plural(n int) string {
	if n == 1 {
		return "1 host"
	}
	return fmt.Sprint(n, " hosts")
}

// pick finds what to switch. kind: "all", "group", "host" (name = key) or "" (guess from name).
func pick(c *Config, kind, name string) (hosts []Host, label string, err error) {
	if kind == "all" || (kind == "" && (name == "" || name == "all")) {
		return c.Hosts, "all (" + plural(len(c.Hosts)) + ")", nil
	}
	if kind == "host" || kind == "" {
		for _, h := range c.Hosts {
			match := h.key() == name
			for _, n := range h.Names {
				match = match || (kind == "" && strings.EqualFold(n, name))
			}
			if match {
				hosts = append(hosts, h)
			}
		}
	}
	if len(hosts) == 0 && kind != "host" {
		for _, h := range c.Hosts {
			if strings.EqualFold(h.Group, name) {
				hosts = append(hosts, h)
			}
		}
		if len(hosts) > 0 {
			if hosts[0].Group == "" {
				return hosts, "hosts without a group (" + plural(len(hosts)) + ")", nil
			}
			return hosts, "group " + hosts[0].Group + " (" + plural(len(hosts)) + ")", nil
		}
	}
	if len(hosts) == 0 {
		return nil, "", fmt.Errorf("no managed group or host called %q", name)
	}
	var names []string
	for _, h := range hosts {
		names = append(names, h.text())
	}
	return hosts, strings.Join(names, ", "), nil
}

// doSet switches a target. on == nil means toggle: off if any of it is on, otherwise on.
func doSet(kind, name string, on *bool) action {
	return func(c *Config, f *hostsFile) (string, error) {
		hosts, label, err := pick(c, kind, name)
		if err != nil {
			return "", err
		}
		if len(c.Hosts) == 0 {
			return "", fmt.Errorf("nothing is managed yet - open Configure (or run: hostflip config)")
		}
		want := true
		if on != nil {
			want = *on
		} else {
			for _, h := range hosts {
				want = want && !f.isOn(h.key())
			}
		}
		if switchHosts(c, f, hosts, want) == 0 {
			return "", nil
		}
		return map[bool]string{true: "ON   ", false: "OFF  "}[want] + label, nil
	}
}

// doSave adds a managed host, or edits one when oldKey is given.
func doSave(oldKey, ip string, names []string, group string) action {
	return func(c *Config, f *hostsFile) (string, error) {
		h, err := newHost(ip, names, group)
		if err != nil {
			return "", err
		}
		if i := c.index(h.key()); i >= 0 && h.key() != oldKey { // already managed: just regroup
			c.Hosts[i].Group = h.Group
			if oldKey == "" {
				return "GROUP " + h.text() + " -> " + groupLabel(h.Group), nil
			}
			return "", fmt.Errorf("%s is already managed", h.text())
		}
		if i := c.index(oldKey); oldKey != "" && i >= 0 {
			if h.key() != oldKey {
				f.rewrite(oldKey, h)
				f.ensure(h)
			}
			c.Hosts[i] = h
			return "EDIT  " + h.text() + " (" + groupLabel(h.Group) + ")", nil
		}
		c.Hosts = append(c.Hosts, h)
		f.ensure(h)
		return "ADD   " + h.text() + " (" + groupLabel(h.Group) + ")", nil
	}
}

func groupLabel(g string) string {
	if g == "" {
		return "no group"
	}
	return "group " + g
}

// doRemove stops managing a host. deleteLine also removes its line from the hosts file.
func doRemove(kind, name string, deleteLine bool) action {
	return func(c *Config, f *hostsFile) (string, error) {
		hosts, label, err := pick(c, kind, name)
		if err != nil {
			return "", err
		}
		for _, h := range hosts {
			c.Hosts = append(c.Hosts[:c.index(h.key())], c.Hosts[c.index(h.key())+1:]...)
			if deleteLine {
				f.remove(h.key())
			}
		}
		return map[bool]string{true: "DELETE ", false: "UNMANAGE "}[deleteLine] + label, nil
	}
}

// doLine edits or deletes a hosts-file entry that Hostflip does not manage.
func doLine(key, ip string, names []string, del bool) action {
	return func(c *Config, f *hostsFile) (string, error) {
		idx := f.find(key)
		if len(idx) == 0 {
			return "", fmt.Errorf("that entry is no longer in the hosts file")
		}
		if c.index(key) >= 0 {
			return "", fmt.Errorf("that entry is managed: change it in the managed list")
		}
		if del {
			label := f.lines[idx[0]].h.text()
			f.remove(key)
			return "DELETE " + label, nil
		}
		h, err := newHost(ip, names, "")
		if err != nil {
			return "", err
		}
		if h.key() == key {
			return "", nil
		}
		if len(f.find(h.key())) > 0 {
			return "", fmt.Errorf("%s is already in the hosts file", h.text())
		}
		f.rewrite(key, h)
		return "EDIT  " + h.text() + " (not managed)", nil
	}
}

func doRename(from, to string) action {
	return func(c *Config, f *hostsFile) (string, error) {
		to = cleanGroup(to)
		for i := range c.Hosts {
			if c.Hosts[i].Group == from {
				c.Hosts[i].Group = to
			}
		}
		return "RENAME group " + from + " -> " + groupLabel(to), nil
	}
}

// fetchConfig reads a shared config from a file path or an http(s) URL.
func fetchConfig(src string) ([]byte, error) {
	if !strings.HasPrefix(src, "http://") && !strings.HasPrefix(src, "https://") {
		return os.ReadFile(src)
	}
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Get(src)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("%s answered %s", src, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

// doImport merges a shared config: new hosts are added switched off, known ones are regrouped.
func doImport(raw []byte, from string) action {
	return func(c *Config, f *hostsFile) (string, error) {
		in, err := decodeConfig(raw)
		if err != nil {
			return "", err
		}
		if len(in.Hosts) == 0 {
			return "", fmt.Errorf("no hosts found in %s", from)
		}
		for _, h := range in.Hosts {
			if i := c.index(h.key()); i >= 0 {
				c.Hosts[i].Group = h.Group
			} else {
				c.Hosts = append(c.Hosts, h)
			}
			f.ensure(h)
		}
		return "IMPORT " + plural(len(in.Hosts)) + " from " + from, nil
	}
}

// ---------- terminal ----------

func printStatus() error {
	c := loadConfig()
	f, err := readHosts()
	if err != nil {
		return err
	}
	show := func(title, group string) {
		first := true
		for _, h := range c.Hosts {
			if h.Group != group {
				continue
			}
			if first {
				fmt.Println(title)
				first = false
			}
			fmt.Printf("  [%s] %s\n", map[bool]string{true: "on ", false: "off"}[f.isOn(h.key())], h.text())
		}
	}
	for _, g := range c.groups() {
		show(g, g)
	}
	show("(no group)", "")
	fmt.Println("State:", stateNames[stateOf(c, f)])
	return nil
}

func main() {
	attachConsole()
	hostsPath = findHosts()
	var args []string
	group, quiet := "", false
	for i := 1; i < len(os.Args); i++ {
		a := os.Args[i]
		switch {
		case a == "--quiet":
			quiet = true
		case strings.HasPrefix(a, "--via="):
			via = a[6:]
		case strings.HasPrefix(a, "--group="):
			group = a[8:]
		case a == "--group" && i+1 < len(os.Args):
			i++
			group = os.Args[i]
		default:
			args = append(args, a)
		}
	}
	cmd, rest := "", args
	if len(args) > 0 {
		cmd, rest = args[0], args[1:]
	}
	arg := strings.Join(rest, " ")
	t, fa := true, false
	var err error
	switch cmd {
	case "": // double-click: install or update, unless this already is the installed copy
		self, _ := os.Executable()
		self, _ = filepath.EvalSymlinks(self)
		a, _ := os.Stat(self)
		if b, e := os.Stat(installed); e == nil && os.SameFile(a, b) {
			if !tray() { // already in the tray: a double-click opens the dashboard
				openURL("http://" + addr + "/")
			}
		} else {
			err = install(self, quiet)
		}
	case "tray":
		tray()
	case "status", "list":
		err = printStatus()
	case "toggle":
		if via == "shortcut" && len(loadConfig().Hosts) == 0 {
			openConfig()
		} else {
			err = act(doSet("", arg, nil))
		}
	case "on":
		err = act(doSet("", arg, &t))
	case "off":
		err = act(doSet("", arg, &fa))
	case "add":
		if len(rest) < 2 {
			err = fmt.Errorf("usage: hostflip add <ip> <name...> [--group G]")
		} else if err = act(doSave("", rest[0], rest[1:], group)); err == nil {
			fmt.Println("Managed. Switch it with: hostflip on " + rest[1])
		}
	case "remove":
		err = act(doRemove("", arg, false))
	case "import":
		var raw []byte
		if raw, err = fetchConfig(arg); err == nil {
			if err = act(doImport(raw, arg)); err == nil {
				err = printStatus()
			}
		}
	case "export":
		out := loadConfig().encode(true)
		if arg == "" {
			fmt.Print(string(out))
		} else {
			err = os.WriteFile(arg, out, 0o644)
		}
	case "log":
		fmt.Println(strings.Join(readLog(), "\n"))
	case "config":
		openConfig()
	case "desktop":
		if arg != "on" && arg != "off" {
			err = fmt.Errorf("usage: hostflip desktop on|off")
		} else {
			err = setDesktop(arg == "on", via)
		}
	case "notify":
		if arg != "on" && arg != "off" {
			err = fmt.Errorf("usage: hostflip notify on|off")
		} else {
			err = setNotify(arg == "on", via)
		}
	case "hosts-file":
		if arg != "" {
			err = setHostsFile(arg, via)
		}
		if err == nil {
			fmt.Println(osNames[goos]+" hosts file:", hostsPath)
		}
	case "version":
		fmt.Println(name, version)
	case "update":
		var tag string
		if tag, err = latestVersion(); err == nil {
			if !newer(tag, version) {
				fmt.Println(name, version, "is the newest version.")
			} else {
				fmt.Println("Updating", version, "to", tag, "...")
				if err = applyUpdate(tag); err == nil {
					fmt.Println("Done. Hostflip restarts by itself.")
				}
			}
		}
	case "uninstall":
		if err = uninstall(false); err == nil {
			fmt.Println("Hostflip is removed. Your hosts file was left as it is.")
		}
	default:
		fmt.Println(usage)
	}
	if err != nil {
		alert(err.Error())
		os.Exit(1)
	}
}
