# Hostflip

Switch hosts-file entries on and off with one click, for example to point a domain at a staging
server and back. One small program per OS. Nothing else to install.

- **Tray icon** with live status: green = all on, red = all off, orange = some on, grey = nothing managed yet
- **Desktop shortcut** that switches everything and shows the same colour
- **Configure screen** to pick which entries to manage, add or edit hosts, and organise them in groups
- **Groups**: switch a whole group, or a single host
- **Terminal** command for everything
- **Share** a setup with a file or a web address: a new teammate needs one line
- **Updates and uninstall** from the Configure screen, when you ask for them

![The Hostflip Configure screen: a power button showing the overall state, and groups of hosts with a switch each](docs/screenshot.png)

## Install

Pick your computer. Each way ends the same: one admin prompt, then the tray icon appears and the
Configure screen opens.

### Windows

Open PowerShell and paste:

```powershell
irm https://github.com/mihirbhadak/Hostflip/releases/latest/download/Hostflip-windows.exe -OutFile $env:TEMP\Hostflip.exe; & $env:TEMP\Hostflip.exe
```

Or download [Hostflip-windows.exe](https://github.com/mihirbhadak/Hostflip/releases/latest/download/Hostflip-windows.exe)
and double-click it. Windows may say "Windows protected your PC": choose *More info*, then *Run anyway*.

### Mac

Open Terminal and paste:

```sh
curl -L https://github.com/mihirbhadak/Hostflip/releases/latest/download/Hostflip-mac.zip -o /tmp/Hostflip.zip && unzip -oq /tmp/Hostflip.zip -d /tmp && open /tmp/Hostflip.app
```

Or download [Hostflip-mac.zip](https://github.com/mihirbhadak/Hostflip/releases/latest/download/Hostflip-mac.zip),
unzip it and open `Hostflip.app`. If macOS says it "cannot be opened", go to System Settings ->
Privacy & Security and choose *Open Anyway*. Works on Apple Silicon and Intel.

### Linux

```sh
curl -L https://github.com/mihirbhadak/Hostflip/releases/latest/download/hostflip-linux-amd64 -o /tmp/hostflip && chmod +x /tmp/hostflip && /tmp/hostflip
```

On ARM machines use `hostflip-linux-arm64` in that line. Direct downloads:
[amd64](https://github.com/mihirbhadak/Hostflip/releases/latest/download/hostflip-linux-amd64),
[arm64](https://github.com/mihirbhadak/Hostflip/releases/latest/download/hostflip-linux-arm64).

All versions are on the [releases page](https://github.com/mihirbhadak/Hostflip/releases).

### What setup does

1. Works out which system it is on (Windows, macOS or Linux) and looks for the hosts file in that
   system's usual place. If the file is there, it is used. If not, the Configure screen asks where it is.
2. Copies itself to `~/.hostflip`. The downloaded file can be deleted afterwards.
3. Asks for admin **once**, to let your account edit the hosts file.
4. Adds the tray icon, the `hostflip` terminal command and start-at-login.
5. Opens the Configure screen, which asks one question: **add a shortcut to your desktop, yes or no?**
   You can change the answer later with the *Desktop shortcut* switch.

The warnings mentioned above appear because the program is not code-signed. The paste-in-a-terminal
lines avoid them.

Windows 11 puts new tray icons in the `^` overflow. Drag the icon onto the taskbar once.

Double-clicking Hostflip when it is already running opens the Configure screen. So does the desktop
shortcut while nothing is managed yet.

## Using it

| Where | What it does |
|---|---|
| Tray icon | Windows: left click switches everything, right click opens the menu. Mac/Linux: click opens the menu. |
| Tray menu | "Turn all on/off", each group, each host, and *Configure...* |
| Desktop shortcut | double-click switches everything |
| Configure screen | everything else (tray menu -> *Configure...*, or `hostflip config`) |

### Configure screen

- **The big power button** mirrors the tray icon and switches everything.
- **Managed hosts**, by group, with a switch per group and per host. A coloured bar shows each group's
  state. *Rename* a group in place; hover a host and press *Edit* to change names, address or group,
  to *Stop managing* it (the line stays in the hosts file) or to *Delete line*.
- **Add a host**: names, address, optional group. Typing a new group name creates the group.
- **Not managed**: every other entry in your hosts file. Press *Manage* to take one over, or *Edit* to
  change its address or names, or to delete the line.
- **Share setup**: export, import a file (or drop it in), or import from a web address. It also shows
  the one line a teammate can run instead.
- **Filter** by name, address or group (press `/`).
- **Recent activity**: the latest actions in plain words. `hostflip log` shows all 20.
- **Desktop shortcut** and **Notify me on every switch** switches, **Check for updates** and
  **Uninstall Hostflip**, in the side column.

Switches respond at once and the page follows changes made from the tray or the terminal by itself.

### Terminal

```
hostflip status                          show managed hosts and their state
hostflip on|off|toggle [group|host]      switch everything, one group or one host
hostflip add <ip> <name...> [--group G]  manage a host (added switched off if new)
hostflip remove <name>                   stop managing a host (its line stays)
hostflip import <file|url>               add the hosts from a shared config
hostflip export [file]                   write the config for sharing
hostflip log                             last 20 actions
hostflip config                          open the Configure screen
hostflip desktop on|off                  add or remove the desktop shortcut
hostflip notify on|off                   show a notification on every switch, or not
hostflip update                          install the newest version, if there is one
hostflip hosts-file [path]               show the hosts file in use, or set it if yours is elsewhere
hostflip version                         show the installed version
hostflip uninstall                       remove Hostflip (your hosts file stays as it is)
```

Open a new terminal after setup so it picks up the command.

## Sharing a setup with the team

1. On a machine that is set up: *Export config* in the Configure screen, or `hostflip export team.json`.
2. Put the file anywhere teammates can reach: a shared drive, a repo, an internal web address.
3. A new teammate installs Hostflip and runs one line:

   ```
   hostflip import https://intranet.example.com/hostflip-config.json
   ```

   (or a file path, or *Import* in the Configure screen).

Imported hosts are added **switched off** and nothing already on the machine is removed. Only import from
a source you trust: once switched on, these entries decide where those names lead.

To hand out the program and the setup together, put the file next to the download with the name
`hostflip-config.json`. It is imported during setup.

## What it does to your hosts file

Only lines you manage are touched, and they are never deleted by a switch:

```
10.0.0.5 app.example.com                                                     <- on
# 10.0.0.5 app.example.com  # turned off by Hostflip 2026-01-15 11:40:12     <- off
```

Switching on removes the `#` and the note again, giving back the original line exactly.

If two managed hosts send the same name to different addresses (say a "Staging" and a "Testing" group),
switching one on switches the other off.

## Files

Everything is in `~/.hostflip`:

| File | Holds |
|---|---|
| `config.json` | which hosts are managed, and their groups |
| `hostflip.log` | the last 20 actions, with time and where they came from |
| `hostflip` / `hostflip.exe`, `icons/`, `bin/` | the program, its icon images, the terminal command (Windows) |

Whether a host is on or off is not stored anywhere else: it is read from the hosts file.

```json
{
  "groups": [
    { "name": "Staging", "hosts": [ { "ip": "10.0.0.5", "names": ["app.example.com", "api.example.com"] } ] }
  ],
  "ungrouped": [ { "ip": "10.0.0.9", "names": ["tools.example.com"] } ]
}
```

## Things to know

- **Admin once is unavoidable.** Every OS protects the hosts file. Someone without admin rights needs
  IT to approve that one prompt.
- **Hosts permission.** After setup, any program running as you can edit the hosts file without a prompt.
  `hostflip uninstall` takes the permission back.
- **Antivirus.** The programs are not code-signed, and Hostflip edits the hosts file, which some antivirus
  products treat as suspicious. McAfee has been seen to quarantine it shortly after setup: the tray icon
  disappears and the Configure screen says Hostflip is not running and that a security scanner is the likely cause. If that happens, restore it in your
  antivirus and allow it there, or ask your IT team to.
- **Browsers keep old connections.** After a switch, a tab that was already open can keep talking to the old
  server for a while, and so can a new tab. Restart the browser, or in Chrome or Edge open
  `chrome://net-internals/#sockets` and press *Flush socket pools*.
- **Linux tray.** GNOME needs the "AppIndicator" extension to show tray icons; KDE, XFCE and others work as is.
- **Test status.** Windows 11: tested. Linux: terminal commands tested; tray icon, Configure screen and
  desktop shortcut not yet seen on a real Linux desktop. Mac: builds, but has not been run on a Mac yet.
  Reports are welcome in the [issues](https://github.com/mihirbhadak/Hostflip/issues).

## Building

```
sh build.sh          # Windows + Linux programs into dist/  (needs Go; works from any OS)
```

The Mac app can only be compiled on a Mac. `.github/workflows/build.yml` builds all three on GitHub
(run it from the Actions tab, or push a tag like `v1.0` to get a release with the files).

How it works inside: [HOW-IT-WORKS.md](HOW-IT-WORKS.md).

## Updating

Press **Check for updates** in the Configure screen. If a newer version exists it asks whether to update;
on *Update now* it downloads the new version, swaps itself and restarts, keeping your hosts, groups and
settings. From a terminal: `hostflip update`.

Hostflip never checks by itself. The check asks GitHub for the newest release and sends nothing about you.

## Uninstall

Press **Uninstall Hostflip** in the Configure screen and confirm, or run `hostflip uninstall`.

It removes the tray icon, the desktop shortcut, start-at-login, the terminal command, the hosts permission
if setup added it, and the `~/.hostflip` folder with your list of managed hosts. Your hosts file is left
exactly as it is: hosts that are on stay on.
