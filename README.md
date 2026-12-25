<p align="center">
  <img src="web/public/icon.svg" width="88" height="88" alt="">
</p>

<h1 align="center">Claude Code Desktop Remote</h1>

<p align="center">
  <b>Plain Claude Code, anywhere.</b><br>
  Keep Claude Code working on a Mac, Windows or Linux machine and network you trust, and approve, answer and send from a phone or any browser<br>
  in a Claude Desktop-like interface, whatever Claude Code runs on: a subscription, an API key, a relay or a self-hosted model.
</p>

<p align="center">English · <a href="README.zh-CN.md">简体中文</a></p>

https://github.com/user-attachments/assets/7efeff84-e94f-4c61-8965-3568c4ff8f74

<p align="center">
  <img src="assets/desktop.png" alt="The client on a computer: the session list beside three sessions in split view" width="100%">
</p>
<p align="center">
  <img src="assets/phone-home.png" alt="The client on a phone: sessions that need you, with approve and answer buttons" width="280">
  &nbsp;&nbsp;
  <img src="assets/phone-session.png" alt="A session on a phone, asking to allow a command" width="280">
</p>

---

`ccdr` is a small server that runs on the machine where Claude Code works. It reaches Claude in one of two ways:

- **Desktop** (macOS / Windows): it reads and drives the Claude desktop app you already use, through Claude's own main-process
  debugger. Your sessions stay in the app; `ccdr` only relays what you see and do there.
- **CLI** (Linux, or a Mac without the desktop app): it runs Claude Code itself, one `claude` process per session,
  started with the same options the desktop app uses.

Either way it serves two web pages:

- **the client**, a web app (installable as a PWA) you pair with your phone, tablet or another computer;
- **the control page**, a local page on that machine for pairing devices, settings and logs.

All it takes is one program and a browser. `ccdr` adds nothing of its own on top of
Claude Code: no other agents, no workflow orchestration, no workbench, and no features Claude Desktop does not have.
Less is more: what you get is Claude Code, shown the way Claude Desktop shows it, wherever you are. The only outside
service `ccdr` talks to is your browser's push service, for notifications.

> Claude Code Desktop Remote is an independent project. It is not made, endorsed or supported by Anthropic.

## Why ccdr

- **The moment I leave my desk to eat, take a poop, go shopping or go on a date, Claude needs me to click Allow.** Now you tap Allow on your phone, answer its question or send the next instruction. The same goes at a wedding, before a skydive or between waves: Claude keeps working until you are back.
- **Claude Code stays where you trust it.** Run it on a machine and network you trust: the Mac at home, a dev box on the company network, your own server. Projects, secrets and the Claude sign-in stay on that machine, and a paired device can only drive Claude sessions; it never gets a shell there.
- **Any model, any way in.** A Claude subscription, an API key, a relay, a company LLM gateway, third-party or self-hosted models: if Claude Code works on that machine, ccdr works with it. It also works where the official Remote Control does not, for example when your company does not allow it or you do not sign in with a claude.ai subscription. See the [FAQ](#faq).
- **Plain Claude Code, nothing added.** Your projects, settings, `CLAUDE.md`, skills, MCP servers and permissions stay as they are, with the same models and slash commands. In Desktop mode it is the live session in the app, so approvals and questions it is waiting on can be answered directly. In CLI mode Claude Code runs the way the desktop app runs it.
- **A Desktop-like Claude Code on Linux, without SSH.** If Claude Code lives on a Linux server or dev box, you get diffs, approval cards, split view and push notifications in a browser instead of a terminal over SSH. Conversations you started in a terminal show up too, and you can carry on with them.
- **Just a web page.** No dedicated app to install, and you can add it as a PWA if you like. Nothing goes through a cloud service.
- **Stays out of your way, and keeps others out.** In Desktop mode it does not type into Claude while you are at the Mac. A device needs a pairing code or a password you set to get in, and you can remove any device at any time.

## How it works

```
  phone / laptop                    your Mac / Windows / Linux machine
 ┌──────────────┐  HTTPS / LAN   ┌──────────────────────────────┐
 │   client     │ ─────────────▶ │  ccdr  :8790  client         │──▶ Desktop: Claude desktop app
 │  (browser)   │                │        :8791  control page   │      (debugger :6665)
 └──────────────┘                │        (this machine only)   │──▶ CLI: one `claude` process
                                 └──────────────────────────────┘      per session
```

**Desktop mode**

- `ccdr` connects to Claude's debugger on `127.0.0.1` only. It reads session files from
  `~/Library/Application Support/Claude` and `~/.claude`.
- Before typing into the Claude window it waits until you have been away from the keyboard and mouse
  for a while (120 seconds by default), so it never fights you for the app.

**CLI mode**

- `ccdr` starts `claude` in the session's folder and talks to it over stream-json, as the desktop app does. A process
  that has been quiet for `cli.idleMinutes` (30 by default) is stopped; the next message resumes the conversation.
- Conversations are saved where Claude Code always saves them (`~/.claude/projects`), so `claude --resume` in a
  terminal still finds them, and conversations started in a terminal are listed in the client.
- The one thing `ccdr` hands Claude is a task-list tool, so the client's plan panel follows Claude's progress the way
  it does with Desktop.

Push notifications use the standard Web Push services of each browser.

## Desktop or CLI

Both modes use the same client and most features work the same way. Where they differ:

| | Desktop | CLI |
| --- | --- | --- |
| Runs on | macOS or Windows with the Claude desktop app | Linux or macOS with Claude Code installed |
| Sessions | The ones in the desktop app, including running ones | Started from the client, plus conversations from the terminal |
| Setup | Turn on Claude's debugger after each Claude restart | Nothing beyond Claude Code itself |
| Approvals, questions, plan, queue, stop | ✓ | ✓ |
| Rewind, undo rewind, forks | ✓ | ✓ |
| New tasks in a worktree or scratch folder | ✓ | ✓ |
| Connectors, fast mode, context and plan usage | ✓ | ✓ |
| Continue after the usage limit resets | ✓ | ✓ |
| Scheduled tasks, suggested tasks, Ultracode | ✓ | Not yet |
| Send a queued message now | Joins the running turn | Sent as soon as the running turn ends |

On a Mac you choose under **Settings → Connection** in the control page; switching restarts `ccdr`. On Linux only CLI
mode is available. Windows supports Desktop mode only.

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
- When the five-hour usage limit stops a session, Claude can carry on by itself once the limit resets, as in Claude Desktop

*Split view on a computer*

- Up to four sessions side by side, in columns with up to two rows each, every one a full session with its own composer
- Drag a session from the list into place, drop to split, swap or move cells, and resize columns and rows; the layout is remembered
- Keyboard shortcuts to focus, move, open and close cells (⌃⌘ on a Mac; Ctrl with the Windows or Super key elsewhere)

*Also*

- New tasks in any project, with model, effort and permission mode; in Desktop mode, also from a suggested task
- Scheduled tasks (Desktop mode) from Claude’s Code tab and Cowork: next run, recent runs, pause and resume
- Push notifications when Claude needs you or finishes; installs as an app on phones and computers
- Works on phone, tablet and desktop; light and dark; English and Chinese

**Control page** (`http://127.0.0.1:8791`, reachable only from the machine running `ccdr`)

- Overview of the Claude connection, the client address and session activity
- Pair devices with a one-time code and QR, or a permanent password; rename, test or remove devices
- Choose Desktop or CLI mode under **Settings → Connection**
- Settings that apply at once: public address, settings for the current mode, notifications, new-task defaults
- Recent logs, filterable and searchable

## Requirements

- **Desktop mode:** macOS or Windows with the Claude desktop app
- **CLI mode:** Linux or macOS with [Claude Code](https://code.claude.com/docs/en/setup) installed and signed in.
  However Claude Code reaches its model works, as long as `claude` works in a terminal.
- Go 1.26.3 or newer and Node.js 22, only to build from source

Releases come for macOS (one universal program for Apple silicon and Intel), Linux (x86-64 and arm64),
and Windows (x86-64 and arm64). Homebrew is for macOS only. Windows supports Desktop mode; CLI mode
remains Linux and macOS only.

## Quick start

**1. Install**

With [Homebrew](https://brew.sh) on a Mac:

```bash
brew install Woo0ood/tap/ccdr
```

Or download the latest release, a single program for both Apple silicon and Intel Macs:

```bash
curl -fsSL https://github.com/Woo0ood/claude-code-desktop-remote/releases/latest/download/ccdr-macos.tar.gz | tar -xz
```

On Linux, download the build for your architecture (x86-64 or arm64):

```bash
curl -fsSL https://github.com/Woo0ood/claude-code-desktop-remote/releases/latest/download/ccdr-linux-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz | tar -xz
```

The Linux build is a single static program, so it runs on glibc and musl distributions (such as Alpine) alike.

This puts the program at `ccdr/ccdr`. The macOS release is not notarized by Apple. Homebrew and `curl` install it without
a warning; if you download the archive in a browser instead, macOS blocks it until you run
`xattr -dr com.apple.quarantine ccdr` on the unpacked folder.

On Windows, download `ccdr-windows-amd64.zip` (Intel/AMD) or `ccdr-windows-arm64.zip` (Windows on ARM)
from [Releases](https://github.com/Woo0ood/claude-code-desktop-remote/releases/latest), extract the archive,
and open PowerShell in the extracted directory. Start with `.\ccdr\ccdr.exe` after enabling Claude's debugger
(see step 2). The executable is portable and not Authenticode-signed; verify the archive against `checksums.txt`.

Or build from source (Go 1.26.3+ and Node.js 22):

```bash
cd web && npm ci && cd ..
make build
```

On Windows, run these commands in PowerShell instead:

```powershell
cd web
npm ci
npm run build
cd ..
go build -o bin/ccdr.exe ./cmd/ccdr
```

This builds the web pages and embeds them in a single binary at `bin/ccdr` (`bin/ccdr.exe` on Windows).

**2. Get Claude ready**

*Desktop mode.* The **Developer** menu only appears in developer mode. The first time, turn it on in the Claude
desktop app with **Help › Troubleshooting › Enable Developer Mode**. Then choose
**Developer › Enable Main Process Debugger**. The menu item shows the port it opens (`localhost:6665` by default).
Repeat this each time Claude restarts.

*CLI mode.* Install Claude Code and run `claude` once in a terminal to sign in. `ccdr` uses the same sign-in and
settings. On Linux CLI mode is the default; on a Mac, start with `ccdr --backend cli` or choose it later in the
control page.

**3. Run**

```bash
ccdr
```

Use `./ccdr/ccdr` for the downloaded release and `./bin/ccdr` for a build from source (on Windows use
`.\ccdr\ccdr.exe` or `.\bin\ccdr.exe`). Check the connection with
`ccdr --probe`: it prints the Claude window ID in Desktop mode and the Claude Code version in CLI mode. With Homebrew,
`brew services start ccdr` keeps it running in the background and starts it again when you log in.

**4. Pair a device**

Open `http://127.0.0.1:8791` on the machine running `ccdr`, go to **Devices & pairing** and choose
**Make pairing code**. Scan the QR code with the new device, or open the client address there and type the code.
Codes work once and expire after 10 minutes.

The control page only answers on that machine. If it is a server you reach over the network, forward the port once
for setup, then open `http://127.0.0.1:8791` on your own computer:

```bash
ssh -L 8791:127.0.0.1:8791 user@server
```

After pairing, devices use the client address and need no SSH.

## Using it from other devices

By default the client listens on `127.0.0.1:8790`, so only the machine itself can open it.

- **On your local network:** set `appAddr` to the machine's LAN address, such as `192.168.1.20:8790`, in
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
| `backend` | `desktop` on macOS and Windows, `cli` on Linux | Connection mode. `--backend` or `CCDR_BACKEND` locks the choice in the control page. |
| `cli.command` | `claude` | CLI mode: Claude Code executable, a name on `PATH` or a full path |
| `cli.idleMinutes` | `30` | CLI mode: minutes before an idle `claude` process is stopped, from 1 to 1440 |
| `cli.importSdkSessions` | `false` | CLI mode: also list sessions from `claude -p` and the Agent SDK. By default only conversations run interactively in a terminal are listed |
| `cli.autoContinue` | `true` | CLI mode: continue by itself after the five-hour usage limit resets. `autoContinueAtUsageLimit: false` in Claude Code's settings turns it off |
| `cdpPort` | `6665` | Desktop mode: Claude's main-process debugger port |
| `idleGateSeconds` | `120` | Desktop mode: idle time required before typing into Claude; `0` disables the wait |
| `remote.publicUrl` | none | Public origin of the client, such as `https://ccdr.example.com` |
| `newSession` | Claude's own | Default `model`, `effort` and `instructions` for new tasks |
| `notifications.pushSubject` | public URL | Contact sent to push services (`mailto:` or `https://`) |
| `trustedProxies` | none | IPs or CIDRs of reverse proxies in front of the client |

Environment variables override the file: `CCDR_HOME` (data directory, default `~/.ccdr`),
`CCDR_APP_ADDR`, `CCDR_ADMIN_ADDR`, `CCDR_BACKEND`, `CCDR_CLAUDE_COMMAND`, `CCDR_WEB_DIST`, `CLAUDE_CONFIG_DIR`, and
for Desktop mode `CCDR_CLAUDE_APP_DIR`.

Desktop mode automatically picks the profile with the most recently updated session record between the official account directory
(macOS `~/Library/Application Support/Claude`, Windows `%APPDATA%\Claude`, Linux `~/.config/Claude`) and the third-party
inference profile next to it (`Claude-3p`, e.g. CC Switch uses `~/Library/Application Support/Claude-3p` on macOS and
`%LOCALAPPDATA%\Claude-3p` on Windows). Set `claudeAppDir` or `CCDR_CLAUDE_APP_DIR` to choose manually.

## Command line

| Flag | What it does |
| --- | --- |
| `--client-port N` | Serve the client on port `N` instead of the configured one |
| `--admin-port N` | Serve the control page on port `N` (still `127.0.0.1` only) |
| `--backend desktop\|cli` | Use this mode for this run |
| `--probe` | Check the connection to Claude and exit. In Desktop mode, add `--cdp-port N` to try another debugger port. |
| `--version` | Print the version and exit |

Flags win over environment variables, which win over `settings.json`.

## Security

A paired device can do anything you can do with Claude Code on that machine, including running commands. Treat
pairing like handing over your keyboard.

- The control page only accepts requests addressed to `127.0.0.1` or `localhost` on its own port, and
  every change needs a same-origin request with a CSRF token.
- The client only accepts requests for the hosts it is configured for (`appAddr`, loopback and the
  public URL), and every API call needs a paired device.
- Pairing codes are single use, expire after 10 minutes and are rate limited. Removing a device signs it
  out at once.
- `ccdr` keeps its data in `~/.ccdr`. It makes no outbound connections of its own except to Claude's local debugger
  (Desktop mode) and to browser push services. In CLI mode the `claude` processes it starts reach your model provider
  as they always do.

## Troubleshooting

- **"Can't reach Claude" in Desktop mode:** enable the debugger again (step 2) and check that the port in Settings
  matches the one in Claude's menu.
- **"Claude Code is not available" in CLI mode:** check that `claude` runs in a terminal on that machine. If it does
  but `ccdr` still cannot find it, for example when `ccdr` runs as a background service without your shell's `PATH`,
  set **Claude Code command** in Settings to the full path that `command -v claude` prints.
- **A conversation from the terminal will not take a message:** it is still open in an interactive `claude`. `ccdr`
  never drives a conversation another Claude Code process is using; quit it there first.
- **`address already in use`:** another program holds 8790 or 8791. Stop it, or start with other ports,
  for example `./bin/ccdr --client-port 8794 --admin-port 8795`.
- **A device can't connect from outside:** confirm the public address opens the client from that
  network, and that it is entered exactly in Settings.
- **Nothing useful in the terminal:** the control page's **Logs** shows the last 500 lines.

## FAQ

**Who is it for?**

People who want to keep using Claude Code as it is, from any device, without adding anything on top of it.

The official [Remote Control](https://code.claude.com/docs/en/remote-control) only works when Claude Code signs in with a Claude subscription through
claude.ai. It does not support API keys, and it is unavailable through Amazon Bedrock, Microsoft Foundry, or an
`ANTHROPIC_BASE_URL` that points anywhere other than Anthropic’s API. ccdr does not care how Claude Code reaches its
model, as long as it works on that machine, in the desktop app or in a terminal. That makes it a good fit if you use:

- an API key with Anthropic's API;
- a third-party API service or relay, such as Vercel, OpenRouter or Azure;
- your company’s own LLM gateway;
- open models through compatible APIs, such as DeepSeek, GLM or Kimi;
- models you run locally.

**What if my company does not allow Remote Control, or signing in to Claude on my own devices?**

A paired device never signs in to Claude; it only talks to the machine running `ccdr`. With your company’s
permission, you can use it on the internal network. ccdr can also be given a public address, but keeping that route
and your data safe is up to you.

**Why not SSH in and use the Claude Code CLI?**

- **A Desktop-style view instead of a terminal.** Diffs, approval cards, side pages for changes and pull requests, and several sessions side by side, in both modes.
- **The running session, not a copy (Desktop mode).** `claude --resume` can reopen a conversation, but it starts a new process from the saved transcript: it cannot answer an approval or a question the desktop app is waiting on, or follow a run that is still going. With ccdr, everything is where you left it when you are back at the desk.
- **Tap instead of type.** A terminal on a phone makes Esc, Shift+Tab and the arrow keys hard to reach, and the text is small.
- **No SSH to open up, and it tells you when it needs you.** A paired device works with Claude sessions; it does not get a shell on your machine. You get a push notification when Claude is waiting or done.

**How is it different from other remote tools for Claude Code?**

Many of them build their own layer on top: other agents to call, workflows that orchestrate agents, a workbench. ccdr
leaves all of that out on purpose. In Desktop mode it drives the app you already use, so what you do on your phone
shows up in the app and the other way round. In CLI mode it runs Claude Code with the desktop app's own options and
keeps conversations where Claude Code keeps them. There is no extra account or relay service.

**Does it break Anthropic’s terms?**

In Desktop mode ccdr only relays what the desktop app shows and lets you act in it. In CLI mode it runs Claude Code on
your own machine, under your own sign-in, the way the desktop app does. It does not reverse-proxy Claude Code or share
your account, and it is meant to stay within Anthropic’s terms as far as possible. Check what applies to you.

## Development

```
cmd/ccdr          entry point and server wiring
internal/admin    control page API
internal/httpapi  client API
internal/desktop  reading and driving the Claude app over the debugger
internal/clihost  running Claude Code processes in CLI mode
internal/auth     pairing, devices and request checks
web/src           client (app.tsx) and control page (admin.tsx, admin/)
```

| Command | What it does |
| --- | --- |
| `make build` | Build the web pages and the binary |
| `make test` | Run the Go tests |
| `make web` | Build only the web pages |
| `make leak` | Scan tracked files for secrets and personal data |

## License

ccdr is released under the [MIT License](LICENSE).

## Acknowledgments

Thank you to the [LINUX.DO](https://linux.do) and [V2EX](https://www.v2ex.com) communities for giving ccdr a place to
talk with its users.

ccdr's Desktop mode is inspired by [Relaymote](https://github.com/ashwarsadh/relaymote), a phone and desktop client
for the Claude Desktop Code tab, and some of the JavaScript Desktop mode uses comes from that project. Thank you to the Relaymote
contributors. Relaymote is released under the MIT License; its license is kept in
[`licenses/relaymote/LICENSE`](licenses/relaymote/LICENSE).
