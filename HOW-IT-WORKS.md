# How Hostflip works

Hostflip is one Go program. The same file is the installer, the tray icon, the Configure screen's
server, the terminal command and what the desktop shortcut runs.

## Where things are stored

| What | Where | Why there |
|---|---|---|
| Is a host on or off? | the hosts file | it is the truth the OS uses, so status can never be wrong |
| Which hosts do we manage, in which groups? | `~/.hostflip/config.json` | keeps the hosts file free of markers |
| What happened? | `~/.hostflip/hostflip.log` | last 20 actions |

```mermaid
flowchart LR
    T[Tray icon] --> A
    D[Desktop shortcut] --> A
    C[Configure screen] --> A
    X[Terminal] --> A
    A[One action:<br>read, change, save] --> H[(hosts file)]
    A --> J[(config.json)]
    A --> L[(hostflip.log)]
    H -->|read every second| T
    J -->|read every second| T
```

Every way of using Hostflip ends in the same single step: read the config and the hosts file, apply one
change, write back whatever changed, add a log line.

## Installation flow

Double-clicking the downloaded file runs these steps:

```mermaid
flowchart TD
    A[Double-click the download] --> B{Am I the copy in<br>~/.hostflip ?}
    B -- yes --> T[Run the tray icon]
    B -- no --> C[Ask a running Hostflip to quit]
    C --> D[Copy myself to ~/.hostflip]
    D --> F[Draw the icon files]
    F --> G{Can I write the hosts file?}
    G -- no --> H[One admin prompt]
    H --> I
    G -- yes --> I[Import hostflip-config.json<br>if one lies next to the download]
    I --> P[Add the terminal command]
    P --> S[Create desktop shortcut and start-at-login]
    S --> K[Start the installed copy as tray]
    K --> N{Anything managed?}
    N -- no --> O[Open the Configure screen]
```

1. **Who am I?** The program compares its own path with `~/.hostflip/hostflip` (`.exe` on Windows).
   Same file: run the tray. Otherwise: install.
2. **Stop the old one** by calling its local address. This makes "double-click a newer download" an update.
3. **Copy itself** to `~/.hostflip`. On Windows a running program cannot be overwritten, so the old one
   is renamed first and removed afterwards.
4. **Draw the icons.** The green, red, orange and grey power buttons are drawn in code.
5. **Hosts permission, once.** If the hosts file is not writable, one admin prompt gives the current user
   write access to that single file:

   | OS | Prompt | Run as admin |
   |---|---|---|
   | Windows | UAC | `icacls <hosts> /grant <user>:M` |
   | macOS | password dialog | `chown <user> /etc/hosts`, link the command into `/usr/local/bin` |
   | Linux | polkit dialog, or `sudo` in a terminal | same as macOS |

   Whether setup had to do this is remembered in `config.json`, so uninstall knows to undo it.
6. **Shared config.** A `hostflip-config.json` next to the download is imported.
7. **Terminal command.**
   - Windows: `~/.hostflip/bin` is added to the user's PATH. It holds two small wrappers (for cmd/PowerShell
     and for Git Bash). They are needed because the program has no console window, so that double-clicks
     and the tray stay silent; the wrappers make a terminal wait for it and show its output.
   - macOS / Linux: a link in `~/.local/bin`, plus `/usr/local/bin` when the admin prompt was shown.
8. **Desktop shortcut** (runs `hostflip toggle`) and **start at login** (runs `hostflip tray`):

   | OS | Shortcut | Start at login |
   |---|---|---|
   | Windows | `Hostflip.lnk` on the Desktop | shortcut in the Startup folder |
   | macOS | `Hostflip.app` on the Desktop | LaunchAgent `local.hostflip.plist` |
   | Linux | `hostflip.desktop` on the Desktop | `~/.config/autostart/hostflip.desktop` |
9. **Start the tray** from the installed copy. The Configure screen opens when nothing is managed yet or
   the desktop-shortcut question has not been answered.

Two details of setup:

- **Hosts file.** Before anything else the program works out the operating system and checks that
  system's usual hosts-file locations (`%SystemRoot%\System32\drivers\etc\hosts` on Windows; `/etc/hosts`,
  then `/private/etc/hosts` on macOS; `/etc/hosts` on Linux). The first one that exists is used. If none
  exists, setup still finishes and the Configure screen asks for the path, which is kept in `config.json`.
- **Desktop shortcut.** It is not created automatically. The Configure screen asks yes or no and
  remembers the answer in `config.json`; an update keeps it.

Double-clicking the installed program while the tray is already running opens the Configure screen. The
desktop shortcut does the same while nothing is managed.

## Switching

### What a switch does to a line

```
10.0.0.5 app.example.com   # my note
        |  off
        v
# 10.0.0.5 app.example.com   # my note  # turned off by Hostflip 2026-01-15 11:40:12
        |  on
        v
10.0.0.5 app.example.com   # my note
```

- **Off** puts `# ` in front and appends the note with the time. The original text stays inside.
- **On** strips the leading `#` and that note. The result is the original line, byte for byte.
- A managed host that has no line yet gets one appended when it is first needed.
- Lines of hosts you do not manage are never changed. The file's encoding mark and line endings are kept.
- The file is rewritten in place, because the user was given rights on the file, not on its folder.
- Afterwards the OS DNS cache is flushed (`ipconfig /flushdns` on Windows, `dscacheutil -flushcache` on macOS).

### Matching config to lines

A host is identified by its IP plus its set of names. The line may be formatted any way; order of names
and spacing do not matter. A host counts as **on** when at least one matching line is active.

### Targets

| Target | Meaning |
|---|---|
| all | every managed host |
| group | every managed host in that group |
| host | one managed host |

"Toggle" means: if any host of the target is on, switch the target off; otherwise switch it on.

### Conflicts

Two managed hosts conflict when they send the same name to different addresses of the same kind (IPv4 or IPv6).
Switching one on switches the other off. When "turn all on" meets a conflict, the first one in the config wins,
so the icon then shows orange (some on).

### State colour

| Managed hosts that are on | State | Colour |
|---|---|---|
| none managed | nothing managed yet | grey |
| none | off | red |
| all | on | green |
| some | mixed | orange |

## Tray

The tray process:

- **Listens on `127.0.0.1:47812`.** This is the Configure screen's server and also guarantees a single tray
  icon: a second copy cannot take the address and exits.
- **Checks once a second:** it reads `config.json` and the hosts file. When the state, a host or a group
  changed, it sets the icon and tooltip, rebuilds the menu and refreshes the desktop shortcut icon.

Because it re-reads the files, it picks up changes made by the terminal, the desktop shortcut or a manual
edit within a second. Processes never need to talk to each other to stay in step.

## Configure screen

A single web page built into the program, served by the tray on this machine only and opened in the
default browser. This needs no UI library and looks the same on every OS.

| Request | Does |
|---|---|
| `GET /` | the page |
| `GET /api/state` | managed hosts, other hosts-file entries, groups, log |
| `POST /api/op` | one action: `set`, `save` (add/edit), `unmanage`, `delete`, `editline`, `deleteline` (entries that are not managed), `rename`, `import`, `desktop`, `hostsfile` |
| `GET /api/export` | the config for sharing |
| `GET /api/update/check` | ask GitHub for the newest version and compare |
| `POST /api/update/apply` | download that version and run it |
| `POST /api/uninstall` | remove Hostflip from this machine |
| `POST /api/quit` | stop the tray (used by a newer copy that is installing itself) |

Protection, since this server can change the hosts file:

- It listens on `127.0.0.1` only, so other machines cannot reach it.
- Requests whose `Host` is not that address are refused. This stops a web site that points its own
  name at `127.0.0.1` (DNS rebinding).
- API requests need a custom header. Browsers do not let other web sites send it, which stops cross-site requests.

## Import and export

- **Export** writes `config.json` without the machine-specific setup part.
- **Import** reads a file, or downloads an `http(s)` address (15 s timeout, 1 MB limit), checks every IP and
  name, then merges: unknown hosts are added to the config and to the hosts file **switched off**; known
  hosts only get the imported group. Nothing is removed and nothing is switched on.

## Log

Each action that changed something appends one line; only the newest 20 are kept.

```
2026-01-15 11:40:12  OFF  group Staging (2 hosts)  via tray
2026-01-15 11:42:03  ON   10.0.0.5 app.example.com  via terminal
2026-01-15 11:45:30  IMPORT 4 hosts from https://intranet.example.com/hostflip-config.json  via configure
```

"via" is one of `tray`, `shortcut`, `configure`, `terminal`, `setup`.

## Code map

| File | Contains |
|---|---|
| `main.go` | config, hosts-file parsing and switching, log, actions, terminal commands |
| `tray.go` | tray icon and menu, the local server for the Configure screen |
| `ui.html` | the Configure screen (embedded into the program at build time) |
| `platform.go` | icons, admin prompt, shortcut, start-at-login, terminal command, install, uninstall |
| `os_windows.go`, `os_other.go` | the few calls that differ per OS |

One library is used: [`fyne.io/systray`](https://github.com/fyne-io/systray) for the tray icon. Everything
else is the Go standard library plus tools every OS already has (PowerShell and `icacls`; `osascript`;
`pkexec` or `sudo`).

Windows and Linux are built from any OS with `sh build.sh`. The macOS tray code needs Apple's compiler, so
`.github/workflows/build.yml` builds the Mac app (Intel and Apple Silicon in one file) on a GitHub Mac runner.

## Updates

Hostflip only looks for updates when asked (the button, or `hostflip update`).

```mermaid
flowchart TD
    A[Check for updates] --> B[Ask GitHub which release is newest]
    B --> C{Newer than mine?}
    C -- no --> D[You have the newest version]
    C -- yes --> E{Update now?}
    E -- no --> F[Nothing changes]
    E -- yes --> G[Download the file for this system]
    G --> H[Run it: it replaces the installed copy<br>and restarts the tray]
    H --> I[The page reconnects and shows the new version]
```

- The check requests `releases/latest` on GitHub and reads the version from where it redirects. No
  account, no API key, and nothing about the machine is sent.
- The version of a build is set at build time from the release tag.
- "Run it" is the normal installation flow above, so an update and a fresh install share one code path.
  The Mac download is a zipped app; the program is taken out of the zip first.
- A download smaller than 1 MB is treated as broken and nothing is changed.

## Uninstall

From the Configure screen or `hostflip uninstall`: removes the desktop shortcut, start-at-login and the
terminal command; if setup added the hosts permission, asks for admin once more to remove it; then deletes
`~/.hostflip`. On Windows a program cannot delete its own running file, so the folder is removed by a
small delayed command a few seconds after the program has exited. The hosts file is left as it is.

## Security notes

- The only privileged action is the one-time permission change. The program never runs as admin.
- The trade-off: afterwards any program running as that user can edit the hosts file without a prompt.
- Network use happens only when you ask: importing a config from an address, checking for updates,
  and downloading an update from this project's GitHub releases. Updates are fetched over HTTPS and
  are not otherwise signed.
- Import only from sources you trust, and look at what was added before switching it on.
