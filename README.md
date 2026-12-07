<p align="center">
  <img src="web/public/icon.svg" width="88" height="88" alt="">
</p>

<h1 align="center">Claude Code Desktop Remote</h1>

<p align="center">
  Keep using the Claude desktop app on your Mac from any other device:<br>
  read sessions, answer approvals and start new tasks while you are away from your desk.
</p>

<p align="center">English · <a href="README.zh-CN.md">简体中文</a></p>

<p align="center">
  <img src="assets/desktop.png" alt="The client on a computer: the session list beside three sessions in split view" width="100%">
</p>
<p align="center">
  <img src="assets/phone-home.png" alt="The client on a phone: sessions that need you, with approve and answer buttons" width="280">
  &nbsp;&nbsp;
  <img src="assets/phone-session.png" alt="A session on a phone, asking to allow a command" width="280">
</p>

---

`ccdr` is a small server that runs next to the Claude desktop app. It reads and drives the app through
Claude's own main-process debugger, and serves two web pages:

- **the client**, a web app (installable as a PWA) you pair with your phone, tablet or another computer;
- **the control page**, a local page on the Mac for pairing devices, settings and logs.

Your sessions stay in the Claude app on your Mac; `ccdr` only relays what you see and do there. The
only outside service it talks to is your browser's push service, for notifications.

> Claude Code Desktop Remote is an independent project. It is not made, endorsed or supported by Anthropic.

## How it works

```
  phone / laptop                     your Mac
 ┌──────────────┐   HTTPS / LAN   ┌──────────────────────────────┐
 │   client     │ ──────────────▶ │  ccdr  :8790  client          │
 │  (browser)   │                 │        :8791  control page    │──▶ Claude desktop app
 └──────────────┘                 │               (this Mac only) │    (debugger :6665)
                                  └──────────────────────────────┘
```

- `ccdr` connects to Claude's debugger on `127.0.0.1` only. It reads session files from
  `~/Library/Application Support/Claude` and `~/.claude`.
- Before typing into the Claude window it waits until you have been away from the keyboard and mouse
  for a while (120 seconds by default), so it never fights you for the app.
- Push notifications use the standard Web Push services of each browser.

## Features

**Client**

*Sessions*

- Session list grouped by project, with live status: running (and the step it is on), waiting for you, done, unread
- Approve, answer or stop straight from the list, without opening the session
- Star, rename, archive, and search titles or the text of conversations; forks sit under the session they came from

*In a session*

- The full conversation: markdown, code, tables, collapsible tool steps, charts and files Claude shares
- Approval cards for commands, edits and access: allow once, always allow, or deny and say what to do instead
- Answer Claude’s questions, follow its task list as it works, and reply with one tap from its next-step suggestions
- Keep typing while Claude works: messages queue until the turn ends, or go now; attach photos and files; slash commands
- Switch model, effort, fast mode and permission mode; go back to an earlier message or branch off from it
- Side pages for file changes with diffs, project files, the pull request (checks, reviews, merge) and background tasks
- Context and plan usage, connectors, read aloud

*Split view on a computer*

- Up to four sessions side by side, in columns with up to two rows each, every one a full session with its own composer
- Drag a session from the list into place, drop to split, swap or move cells, and resize columns and rows; the layout is remembered
- Keyboard shortcuts to focus, move, open and close cells (⌃⌘ on a Mac; Ctrl with the Windows or Super key elsewhere)

*Also*

- New tasks in any project, with model, effort and permission mode, or started from a suggested task
- Scheduled tasks from Claude’s Code tab and Cowork: next run, recent runs, pause and resume
- Push notifications when Claude needs you or finishes; installs as an app on phones and computers
- Works on phone, tablet and desktop; light and dark; English and Chinese

**Control page** (`http://127.0.0.1:8791`, reachable only from the Mac itself)

- Overview of the Claude connection, the client address and session activity
- Pair devices with a one-time code and QR, or a permanent password; rename, test or remove devices
- Settings that apply at once: public address, debugger port, idle wait, notifications, new-task defaults
- Recent logs, filterable and searchable

## Requirements

- macOS with the Claude desktop app
- Go 1.26.3 or newer and Node.js 22 to build from source

## Quick start

**1. Build**

```bash
cd web && npm ci && cd ..
```

```bash
make build
```

This builds the web pages and embeds them in a single binary at `bin/ccdr`.

**2. Turn on Claude's debugger**

The **Developer** menu only appears in developer mode. The first time, turn it on in the Claude desktop
app with **Help › Troubleshooting › Enable Developer Mode**.

Then choose **Developer › Enable Main Process Debugger**. The menu item shows the port it opens
(`localhost:6665` by default). Repeat this each time Claude restarts.

**3. Run**

```bash
./bin/ccdr
```

Check the connection with `./bin/ccdr --probe`, which prints the Claude window ID it found.

**4. Pair a device**

Open `http://127.0.0.1:8791` on the Mac, go to **Devices & pairing** and choose **Make pairing code**.
Scan the QR code with the new device, or open the client address there and type the code. Codes work
once and expire after 10 minutes.

## Using it from other devices

By default the client listens on `127.0.0.1:8790`, so only the Mac itself can open it.

- **On your local network:** set `appAddr` to your Mac's LAN address, such as `192.168.1.20:8790`, in
  `~/.ccdr/settings.json` and restart `ccdr`. Pairing links then use that address.
- **From anywhere:** make the client port reachable yourself, for example through your own domain,
  reverse proxy or VPN, then enter that address as the **Public address** in the control page's
  settings. `ccdr` does not provide outside access; it only uses the address for pairing links and QR
  codes, and accepts requests for that host. Use HTTPS for anything that leaves your network.

If a reverse proxy sits in front of `ccdr`, list its address in `trustedProxies` so the real client IP
is used for rate limiting and device records.

## Configuration

Settings live in `~/.ccdr/settings.json`. Most of them can be changed from the control page, which
writes this file and applies the change without a restart.

| Key | Default | Meaning |
| --- | --- | --- |
| `appAddr` | `127.0.0.1:8790` | Address the client listens on |
| `adminAddr` | `127.0.0.1:8791` | Control page address; must stay on `127.0.0.1` |
| `cdpPort` | `6665` | Claude's main-process debugger port |
| `idleGateSeconds` | `120` | Idle time required before typing into Claude; `0` disables the wait |
| `remote.publicUrl` | none | Public origin of the client, such as `https://ccdr.example.com` |
| `newSession` | Claude's own | Default `model`, `effort` and `instructions` for new tasks |
| `notifications.pushSubject` | public URL | Contact sent to push services (`mailto:` or `https://`) |
| `trustedProxies` | none | IPs or CIDRs of reverse proxies in front of the client |

Environment variables override the file: `CCDR_HOME` (data directory, default `~/.ccdr`),
`CCDR_APP_ADDR`, `CCDR_ADMIN_ADDR`, `CCDR_WEB_DIST`, `CCDR_CLAUDE_APP_DIR` and `CLAUDE_CONFIG_DIR`.

## Command line

| Flag | What it does |
| --- | --- |
| `--client-port N` | Serve the client on port `N` instead of the configured one |
| `--admin-port N` | Serve the control page on port `N` (still `127.0.0.1` only) |
| `--probe` | Check the connection to Claude and exit; add `--cdp-port N` to try another debugger port |
| `--version` | Print the version and exit |

Flags win over environment variables, which win over `settings.json`.

## Security

A paired device can do anything you can do in the Claude app, including running commands on your Mac.
Treat pairing like handing over your keyboard.

- The control page only accepts requests addressed to `127.0.0.1` or `localhost` on its own port, and
  every change needs a same-origin request with a CSRF token.
- The client only accepts requests for the hosts it is configured for (`appAddr`, loopback and the
  public URL), and every API call needs a paired device.
- Pairing codes are single use, expire after 10 minutes and are rate limited. Removing a device signs it
  out at once.
- `ccdr` keeps its data in `~/.ccdr` and makes no outbound connections except to Claude's local debugger
  and to browser push services.

## Troubleshooting

- **"Can't reach Claude":** enable the debugger again (step 2) and check that the port in Settings
  matches the one in Claude's menu.
- **`address already in use`:** another program holds 8790 or 8791. Stop it, or start with other ports,
  for example `./bin/ccdr --client-port 8794 --admin-port 8795`.
- **A device can't connect from outside:** confirm the public address opens the client from that
  network, and that it is entered exactly in Settings.
- **Nothing useful in the terminal:** the control page's **Logs** shows the last 500 lines.

## Development

```
cmd/ccdr          entry point and server wiring
internal/admin    control page API
internal/httpapi  client API
internal/desktop  reading and driving the Claude app over the debugger
internal/auth     pairing, devices and request checks
web/src           client (app.tsx) and control page (admin.tsx, admin/)
```

| Command | What it does |
| --- | --- |
| `make build` | Build the web pages and the binary |
| `make test` | Run the Go tests |
| `make web` | Build only the web pages |
| `make leak` | Scan tracked files for secrets and personal data |

Commit messages follow [Conventional Commits](https://www.conventionalcommits.org/) in a single English
line, for example `feat(admin): add log filters`. Run `node scripts/leak-check.js --staged` before each
commit; this repository is public.
