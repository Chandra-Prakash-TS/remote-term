# rt — your laptop terminals on your phone

**Website:** https://chandra-prakash-ts.github.io/remote-term/

`rt` mirrors the terminals on your Mac to your phone. You can see everything
on screen, type into them, answer prompts such as Claude Code's option menus,
switch between terminals as tabs, and start new ones. It works from anywhere
(any Wi-Fi or mobile data) through [Tailscale](https://tailscale.com). It's
free, there's no server to run, and the connection is encrypted end to end.

```
                     LAPTOP                                            PHONE
┌──────────────────────────────────────────────────┐          ┌──────────────────────┐
│ iTerm tab ── rt claude ─┐                        │          │ [api ⚠] [web] [ + ]  │
│ iTerm tab ── rt ────────┼─unix socket─► rt daemon│◄═══════► │                      │
│ iTerm tab ── rt npm run dev                      │ Tailscale│  live terminal view  │
│                         ┘   (keeps history,      │ WireGuard│                      │
│                              serves phone UI,    │          │ Esc Tab ↑ ↓ ⏎ ^C Fit │
│                              opens new windows)  │          │ [ type and send… ]   │
└──────────────────────────────────────────────────┘          └──────────────────────┘
```

## Contents

- [Capabilities](#capabilities)
- [Requirements](#requirements)
- [Setup](#setup)
  - [1. Install Tailscale on the laptop and phone](#1-install-tailscale-on-the-laptop-and-phone)
  - [2. Install rt](#2-install-rt)
  - [3. Start a mirrored terminal and connect your phone](#3-start-a-mirrored-terminal-and-connect-your-phone)
  - [4. Optional extras](#4-optional-extras)
- [Permissions and access, all in one place](#permissions-and-access-all-in-one-place)
- [Using it on the phone](#using-it-on-the-phone)
- [Commands and flags](#commands-and-flags)
- [Upgrading and uninstalling](#upgrading-and-uninstalling)
- [How it works](#how-it-works)
- [Security model](#security-model)
- [Troubleshooting](#troubleshooting)
- [Limitations](#limitations)
- [Development](#development)

## Capabilities

| | |
|---|---|
| **Live terminal on your phone** | A real terminal (xterm.js) showing exactly what's on the laptop: colours, Claude Code's TUI, menus, spinners. |
| **Multiple terminals as tabs** | Every terminal started with `rt` is a tab. Switching to a tab replays its recent output (last 256 KB), so you see the history. |
| **Full input** | Type in the terminal or in the Send box. A key bar provides the keys a phone keyboard lacks: Esc, Tab, ⇧Tab, arrows, Enter, ^C. That's enough to drive Claude Code's option menus and modes. |
| **Start new terminals from the phone** | Tap **+** and pick a folder plus Claude, Shell, or any command. A new iTerm2 tab or Terminal window opens on the laptop and the phone switches to it. |
| **"Claude needs you" alerts** | With the Claude Code hook, a tab gets a ⚠ badge and a message ("Claude needs your permission to use Bash"), and Android phones vibrate. |
| **Smart tab names** | Tabs use the terminal title (Claude's task name, or your shell's title), falling back to the command and folder. |
| **Phone-sized output** | **Fit** mode resizes the terminal to the phone screen while you view it. The laptop gets its size back when you leave. Turn Fit off to see the laptop's layout and scroll sideways. |
| **Works anywhere, private** | Reachable only from your own Tailscale devices; the port isn't even open on Wi-Fi. A 128-bit token is required on top. |
| **No change to how you work** | Your laptop terminal behaves exactly as before. Optionally, make every new tab mirrored automatically. |
| **Resilient** | Sessions reconnect by themselves if the daemon restarts, and the phone reconnects when the network comes back. |
| **Installable app** | Add it to your Home Screen and it runs full screen like an app. |
| **Single binary** | One Go binary with the phone UI embedded. No Node or runtime needed to use it. |

## Requirements

| Where | What |
|---|---|
| Laptop | macOS (tested on macOS 26 / Apple Silicon). iTerm2 or Terminal.app. Go 1.21+ to install (Go fetches the required 1.26 toolchain automatically). |
| Phone | iPhone or Android with a modern browser (Safari or Chrome). |
| Both | The free [Tailscale](https://tailscale.com) app, signed in to the **same account**. |
| Optional | [Claude Code](https://claude.com/claude-code) for the Claude-specific features. |

Linux is untested. The PTY and daemon code is portable and should work, but
opening new windows from the phone is macOS-only. On Linux it falls back to
background sessions.

## Setup

### 1. Install Tailscale on the laptop and phone

Tailscale creates a private, encrypted network between your own devices. The
Personal plan is free (up to 100 devices).

**Laptop**

```bash
brew install --cask tailscale        # or install "Tailscale" from the Mac App Store
```

1. Open **Tailscale** from Applications. An icon appears in the menu bar.
2. Click **Log in** and sign in with Google, GitHub, Microsoft or another provider.
3. On the "Connect device" page, check which network ("tailnet") it says it will join, then click **Connect**.

> **Use a personal account.** If you sign in with a work account, you may join
> your company's tailnet, where coworkers' devices and company admins are on
> the same network. `rt` still needs your token, but a personal account
> (e.g. a personal Gmail) gives you a private network with only your own
> devices. On the connect page, use **"Try signing in with a different
> account"** to switch.

**Phone**

1. Install **Tailscale** from the App Store or Play Store.
2. Sign in with **the same account** you used on the laptop.
3. When asked to **add a VPN configuration**, tap **Allow** (confirm with Face ID or your passcode on iPhone).
4. Turn the switch **on**. Your laptop should appear in the device list.

### 2. Install rt

**Option A: with Go (one command)**

If you don't have Go yet (`go version` says "command not found"):

```bash
brew install go
```

Then install rt and put Go's bin folder on your `PATH`:

```bash
go install github.com/Chandra-Prakash-TS/remote-term/cmd/rt@latest
echo 'export PATH="$HOME/go/bin:$PATH"' >> ~/.zshrc && source ~/.zshrc
```

**Option B: from source** (needed if you want to change the UI)

```bash
git clone https://github.com/Chandra-Prakash-TS/remote-term.git
cd remote-term
make install          # builds the UI (needs Node 18+) and Go, installs to ~/.local/bin/rt
```

Make sure `~/.local/bin` is on your `PATH`:

```bash
echo 'export PATH="$HOME/.local/bin:$PATH"' >> ~/.zshrc && source ~/.zshrc
```

Check that it worked: `rt help` should print the usage. Note where it was
installed with `which rt`; you'll need that path for the Claude Code hook.

### 3. Start a mirrored terminal and connect your phone

```bash
rt claude        # or: rt  (your shell), rt npm run dev, rt <any command>
```

The first `rt` starts the background daemon automatically. In another tab:

```bash
rt url
```

This prints your phone link (`http://100.x.y.z:7681/#token=…`) and a QR code.

1. On the phone, with Tailscale **on**, scan the QR code with the camera and open the link.
2. Add it to the Home Screen so it opens like an app:
   - **iPhone (Safari):** Share → **Add to Home Screen**
   - **Android (Chrome):** ⋮ → **Add to Home screen**

Your Tailscale IP doesn't change, so you only scan once. The phone remembers
the token.

**macOS popup:** the first time the daemon starts, macOS may ask whether `rt`
can accept incoming network connections. Click **Allow**.

**"Not secure" in the phone's address bar** is expected. The page uses plain
HTTP, but all traffic travels inside Tailscale's encrypted WireGuard tunnel,
and only your own devices can reach it. See [Security model](#security-model).

#### Terminals that were already open

`rt` can't attach to a terminal that's already running; macOS doesn't allow
reading another program's terminal. You don't need to close the tab, though.
Restart what's running there through `rt`:

| Tab is running | Do this in that tab |
|---|---|
| Claude Code | Quit Claude (`/exit`), then `rt claude --continue` (keeps the conversation) or `rt claude --resume` (pick one). |
| A plain shell | `exec rt` (same tab, same folder, history kept; unexported variables are lost) |
| A server or long command | Ctrl+C, then run it again with `rt` in front, e.g. `rt npm run dev` |

To make every **new** tab mirrored automatically, see
[auto-mirror](#b-mirror-every-terminal-tab-automatically).

### 4. Optional extras

#### a) Claude Code alerts (⚠ badge when Claude needs you)

Add a Notification hook to `~/.claude/settings.json`. Use the full path to
`rt` from `which rt`, because hooks don't always get your shell's `PATH`.
That's usually `/Users/YOU/go/bin/rt` for `go install` or
`/Users/YOU/.local/bin/rt` for `make install`:

```json
{
  "hooks": {
    "Notification": [
      { "hooks": [{ "type": "command", "command": "/Users/YOU/.local/bin/rt notify" }] }
    ]
  }
}
```

Merge this with your existing settings; don't replace the file. Restart any
running Claude sessions so they load the hook.

When Claude asks for permission or has been waiting on you, its tab gets ⚠,
the message appears above the terminal, and Android phones vibrate. The badge
clears when you type, on the phone or the laptop. Outside `rt`, the hook does
nothing.

#### b) Mirror every terminal tab automatically

Add this to the **end** of `~/.zshrc`:

```zsh
# Mirror interactive terminal tabs to the phone (rt sets RT_SESSION, so this doesn't loop)
if [[ -o interactive && -t 0 && -z "$RT_SESSION" && "$TERM_PROGRAM" != "vscode" ]] && command -v rt >/dev/null; then
  exec rt
fi
```

Every new iTerm or Terminal tab now shows up on the phone, without typing
`rt`. Running `claude` inside a mirrored tab is mirrored too.

#### c) Allow opening new windows from the phone

See [macOS Automation](#3-macos-automation-to-open-new-terminal-windows-from-the-phone) below.
Run `rt new` once at the laptop to trigger the permission prompt.

## Permissions and access, all in one place

`rt` asks for as little as possible. Here's everything it touches and why.

### 1. Tailscale (network access between your devices)

| | |
|---|---|
| **What** | Tailscale app on the laptop and phone, same account. On the phone it runs as a VPN. |
| **Why** | It's the only way your phone can reach the laptop from another network. |
| **Grant** | Sign in on both, and tap **Allow** on the phone's "Add VPN configuration" prompt. |
| **Revoke** | Remove a device in the [Tailscale admin console](https://login.tailscale.com/admin/machines), or log out. |
| **Note** | iPhone allows **one VPN at a time**. If you use a work VPN on the phone, switch between them. |

### 2. macOS firewall: incoming connections

| | |
|---|---|
| **What** | macOS may ask *"Do you want the application rt to accept incoming network connections?"* |
| **Why** | The daemon listens on your Tailscale IP so the phone can connect. |
| **Grant** | Click **Allow**. If you denied it: System Settings → Network → Firewall → Options → set `rt` to "Allow incoming connections". |

### 3. macOS Automation: to open new terminal windows from the phone

| | |
|---|---|
| **What** | macOS's permission for one app to control another app (via AppleScript). |
| **Why** | The **+** button opens a new tab or window by asking iTerm2 or Terminal to open one and type `cd <folder> && rt <command>`. |
| **Who asks** | macOS attributes the request to the app the daemon was **launched from** (usually iTerm2 or Terminal), not to `rt` itself. |
| **Grant** | Click **OK** on *"iTerm wants access to control Terminal"* (or similar). To grant it later: System Settings → **Privacy & Security → Automation** → find your terminal app → turn on **iTerm** and/or **Terminal**. |
| **Re-prompt** | If it was denied and isn't listed, run in a normal terminal window: `osascript -e 'tell application "Terminal" to do script "echo ok"'` (or `tell application "iTerm" to activate`). Or reset all Automation decisions for an app: `tccutil reset AppleEvents com.googlecode.iterm2`. |
| **If missing** | Nothing breaks: the new terminal starts **in the background** (no laptop window), and the phone tells you why. Error code `-1743` in `~/.rt/daemon.log` means the permission is missing. |

An app controlling **itself** needs no permission. So if the daemon was started
from iTerm2 and opens iTerm2 tabs, there's no prompt at all.

### 4. Claude Code settings (optional)

Only if you add the alert hook: one entry in `~/.claude/settings.json`. Remove
it to turn alerts off.

### 5. The access token (your phone's key)

| | |
|---|---|
| **What** | A random 128-bit token in `~/.rt/token` (mode 600). It's in the link from `rt url`, and the phone stores it. |
| **Why** | Even devices on your tailnet need it to connect. |
| **Revoke all phones** | `rm ~/.rt/token`, restart the daemon (see below), then scan the new `rt url` QR code. |
| **Never share** | Anyone with the link *and* access to your tailnet can control your terminals. |

### What rt does NOT need

No Accessibility, Screen Recording or Full Disk Access permissions, no root or
`sudo`, no cloud account other than Tailscale, and no open ports on the internet.

## Using it on the phone

| Control | What it does |
|---|---|
| **Tab bar** | One tab per terminal. ⚠ dot = waiting for your input. Tap to switch. |
| **+** | New terminal: pick a folder (recent ones are listed, `~ home`, or type a path) and choose **Claude**, **Shell** or **Custom…** (e.g. `npm run dev`). |
| **Terminal area** | Tap to bring up the keyboard and type directly. |
| **Esc / Tab / ⇧Tab** | Esc cancels; ⇧Tab cycles Claude Code modes. |
| **↑ ↓ ← →** | Move through menus (e.g. Claude's permission options). |
| **⏎** | Enter: confirm the highlighted option. |
| **^C** | Ctrl+C: interrupt. |
| **Fit** | On: the terminal fits your phone. Off: keep the laptop's size and scroll. |
| **⌨** | Show the keyboard. |
| **Send box** | Type a whole message or command, tap **Send** (Enter is added). Sending it empty presses Enter. |

**Typical Claude Code flow:** you get a ⚠ on a tab → open it → read the
prompt → use ↑/↓ to pick an option → ⏎.

## Commands and flags

| Command | What it does |
|---|---|
| `rt [command...]` | Run `command` (default: your `$SHELL`) in a mirrored terminal. |
| `rt new [--dir DIR] [command...]` | Open a new mirrored iTerm2 tab or Terminal window (same as the phone's **+**). |
| `rt url` | Show the phone link and QR code. |
| `rt notify [text]` | Mark the current session as waiting (used by the Claude Code hook; reads the hook's JSON on stdin). |
| `rt daemon` | Run the daemon in the foreground (normally started automatically). |
| `rt -- <cmd>` | Run a program literally named `daemon`, `new`, `url` or `notify`. |

**`rt daemon` flags**

| Flag | Default | Meaning |
|---|---|---|
| `--port` | `7681` | Port for the phone UI. |
| `--terminal` | `auto` | Where **+** opens terminals: `auto` (iTerm2 if running, else Terminal if running, else iTerm2 if installed, else Terminal), `iterm`, `terminal`, or `background`. Also settable with `RT_TERMINAL`. |
| `--addr` | *(Tailscale only)* | Listen on a specific address instead, e.g. `:7681` for **every** network. Less safe; only use it on networks you trust. |

**Environment variables**

| Variable | Meaning |
|---|---|
| `RT_DIR` | Where state lives (default `~/.rt`). Keep it short: macOS limits socket paths to 104 bytes. |
| `RT_TERMINAL` | Default for `--terminal`. |
| `RT_SESSION` | Set by `rt` inside a mirrored session (used to avoid double-wrapping and by `rt notify`). |

**Files in `~/.rt`**

| File | Contents |
|---|---|
| `token` | Access token (keep private). |
| `url` | Current phone link(s), read by `rt url`. |
| `rt.sock` | Unix socket between sessions and the daemon. |
| `daemon.log` | Daemon log: sessions, phone connections, errors. |
| `recent.json` | Recent folders for the phone's folder picker. |
| `daemon.lock` | Ensures only one daemon runs. |

**Restart the daemon** (e.g. after upgrading): `pkill -f 'rt daemon'`. The
next `rt` command, or a running session reconnecting, starts it again.
Running sessions reconnect within a few seconds.

## Upgrading and uninstalling

**Upgrade:**

```bash
go install github.com/Chandra-Prakash-TS/remote-term/cmd/rt@latest   # or: git pull && make install
pkill -f 'rt daemon'                                                   # restart the daemon on the new version
```

Running sessions reconnect by themselves within a few seconds. Sessions
started with a version older than the reconnect feature need restarting once.
Reload the page on your phone to get the new UI.

**Uninstall:**

```bash
pkill -f 'rt daemon'
rm -f "$(which rt)"
rm -rf ~/.rt
```

Then remove the `rt notify` hook from `~/.claude/settings.json` and the
auto-mirror block from `~/.zshrc` if you added them. Optionally remove the
Automation entries in System Settings → Privacy & Security → Automation and
log out of Tailscale.

## How it works

1. **`rt <cmd>` (the wrapper)** runs your command in a pseudo-terminal (PTY).
   It copies everything between your real terminal and the PTY, so locally
   nothing changes, and streams the output to the daemon over a unix socket.
   Input from the phone is written into the same PTY. If the phone's Fit mode
   asks for a different size, the wrapper resizes the PTY.
2. **`rt daemon`** keeps a list of sessions and the last 256 KB of each one's
   output. It serves the phone UI (embedded in the binary) and a WebSocket on
   `127.0.0.1` and your Tailscale IP only. It checks the token, routes
   input and output between phones and sessions, and opens new terminal
   windows via AppleScript when you tap **+**.
3. **The phone UI** is a small web app (TypeScript + xterm.js) and can be
   installed to the Home Screen.

The Claude Code hook runs `rt notify`, which reads Claude's message and tells
the daemon to mark that session as waiting (`RT_SESSION` identifies it).

## Security model

`rt` gives remote control of your terminals, so access is locked down in layers:

1. **Network.** The daemon listens only on `127.0.0.1` and the laptop's
   Tailscale IP. On Wi-Fi or LAN the port is closed.
2. **Peer check.** Every request must come from localhost or a Tailscale
   address (`100.64.0.0/10`, `fd7a:115c:a1e0::/48`), otherwise it gets 403.
3. **Token.** A 128-bit random token, compared in constant time.
4. **Encryption.** Tailscale (WireGuard) encrypts phone↔laptop traffic end to
   end, so plain HTTP inside the tailnet is fine. Tailscale's servers only
   coordinate; they can't read your traffic.
5. **Local files.** `~/.rt` is `700`; the token and socket are `600`.

Anyone with access to the phone, or with the link *and* a device on your
tailnet, can control your terminals. Treat the link like a password. Revoke
it by deleting `~/.rt/token`.

## Troubleshooting

| Symptom | Fix |
|---|---|
| **Phone: "No terminals yet"** | No live `rt` sessions. Start one (`rt claude`) or tap **Start a terminal**. Terminals opened without `rt` aren't mirrored; see [auto-mirror](#b-mirror-every-terminal-tab-automatically). |
| **Phone page won't load** | Is Tailscale **on** on the phone and connected on the laptop? Is the laptop awake? Run `rt url` and use that link. |
| **`rt url`: "Tailscale isn't connected"** | Open Tailscale on the laptop and log in. The daemon starts phone access automatically once it connects. |
| **Phone: "Disconnected — reconnecting…"** | The laptop is asleep or offline, or Tailscale is off. It reconnects by itself. |
| **+ says "Started in the background: macOS blocked opening …"** | Grant [Automation permission](#3-macos-automation-to-open-new-terminal-windows-from-the-phone). |
| **New window opens but doesn't show on the phone** | That terminal app may have been launched with a different `RT_DIR`. Quit the app (⌘Q) and try again. |
| **No ⚠ alerts** | Check the hook in `~/.claude/settings.json` uses the full path to `rt`, then restart Claude inside `rt`. On iPhone the page can't vibrate, so you only get the badge. |
| **Laptop terminal looks narrow** | The phone is viewing that tab in Fit mode. Switch tabs or turn Fit off on the phone, or close the page. |
| **`command not found: rt`** | Add the install folder to `PATH`: `~/go/bin` for `go install`, `~/.local/bin` for `make install` (see [Install](#2-install-rt)). |
| **`command not found: go`** | `brew install go`, or use Option B (`make install`). |
| **An already-open tab isn't on the phone** | It wasn't started through `rt`. See [Terminals that were already open](#terminals-that-were-already-open). |
| **`bind: address already in use`** | Another daemon or app is on port 7681. Run `pkill -f 'rt daemon'`, or use `rt daemon --port 7682`. |
| **Anything else** | Check `~/.rt/daemon.log`. |

## Limitations

- Only terminals started through `rt` (or auto-mirrored via `.zshrc`) appear. Existing terminals can't be attached after the fact.
- The laptop must be awake and online. Use `caffeinate -i` or Amphetamine to stop it sleeping.
- Alerts appear only while the phone page is open. Lock-screen push notifications aren't implemented yet (they'd need HTTPS via `tailscale serve` plus Web Push).
- After a daemon restart, the phone shows only output produced since then. Terminals that fell back to running in the background end when the daemon restarts.
- Opening new windows is macOS-only (iTerm2 or Terminal).

## Development

```bash
make go && ./bin/rt daemon     # build and run the Go side (go vet ./... && go test ./...)
make dev-ui                    # UI with hot reload on :5173, proxies /ws to :7681
make build                     # rebuild UI into cmd/rt/webdist and the binary
```

Layout:

```
cmd/rt/          Go source (package main) + webdist/ (built UI, embedded)
  main.go        subcommands, shared types
  wrapper.go     rt <cmd>: PTY, local I/O, reconnecting uplink
  daemon.go      hub: sessions, WebSocket, Tailscale-only listener
  spawn.go       rt new / phone "+": AppleScript for iTerm2 & Terminal
  notify.go      rt notify (Claude Code hook)
ui/              phone UI source (Vite + TypeScript + xterm.js)
```

Commit the rebuilt `cmd/rt/webdist/` with UI changes so `go install` keeps working.
