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

## Why ccdr

- **Keep Claude Code Desktop going over lunch, or from the toilet.** Approve a command, answer a question or send the next instruction from your phone, then pick up at your desk exactly where it is.
- **It is your real Claude Code Desktop session.** The work runs in the Claude app on your Mac, with your projects, settings, `CLAUDE.md`, skills, MCP servers and permissions. Nothing is re-run through `claude -p` or the Agent SDK, so nothing drifts away from how your Claude Code is set up.
- **It does not proxy Claude Code.** ccdr only relays what the desktop app shows and lets you act in it. It does not reverse-proxy Claude Code or share your account, and it is meant to stay within Anthropic’s terms as far as possible. Check what applies to you.
- **For when the official Remote Control is not an option.** For example, your company does not allow Remote Control, or does not allow signing in to Claude Code Desktop on your own phone or devices. A paired device never signs in to Claude; it only talks to your Mac. With your company’s permission, you can use it on the internal network. You can also set a public address, but keeping that route and your data safe is up to you.
- **Close to the desktop app.** The client follows Claude Code Desktop’s own ways of working: the message types, approvals and questions, task lists, suggested next steps, and split view on a computer.
- **It does not fight you at your desk.** ccdr types into Claude only after the Mac’s keyboard and mouse have been idle for a while (you choose how long), so a tap on your phone never lands in the middle of what you are doing.
- **No app to install, just a web page.** Any device with a browser can use it: open the client’s address and pair. No dedicated app or app store is involved. To go a step further, install it as a PWA and it opens full screen from the home screen or desktop like any other app.
- **Nothing in the cloud.** ccdr is one small program on your Mac with its pages built in. The only outside service involved is your browser’s push service, for notifications.
- **You decide who gets in.** Devices pair with a one-time code or a password you set, any of them can be removed at once, and the control page opens only on the Mac itself.

## Who it suits best

The official [Remote Control](https://code.claude.com/docs/en/remote-control) only works when Claude Code signs in with a Claude subscription
through claude.ai. It does not support API keys, and it is unavailable through Amazon Bedrock, Microsoft Foundry,
or an `ANTHROPIC_BASE_URL` that points anywhere other than Anthropic’s API. ccdr does not care how Claude Code
reaches its model: if Claude Code Desktop on your Mac works with your setup, ccdr works with it too. That makes it a
good fit if you use:

- a third-party API service, such as Vercel, OpenRouter or Azure;
- your company’s own LLM gateway;
- open models through compatible APIs, such as DeepSeek, GLM or Kimi;
- models you run locally.

## Why not SSH in and use the CLI?

You could SSH into your Mac and run `claude` in tmux. ccdr is for when you would rather not:

- **You chose Claude Code Desktop for a reason.** It has things the CLI does not: a diff view you can comment on line by line, a built-in browser preview, chat, diff, browser and terminal panes side by side, your claude.ai connectors, pull requests that fix failing CI and merge when ready, computer use, scheduled tasks. ccdr works alongside it, so people who work this way can step away and keep the same sessions going, then find everything where they left it back at the desk.
- **The running session, not a copy.** Over SSH, `claude --resume` can reopen a conversation, but it starts a new Claude Code process from the saved transcript. It cannot answer an approval or a question the desktop app is waiting on, or follow a run that is still going. ccdr works on the live session in the desktop app itself, so you can approve, answer and stop it, and watch its progress.
- **Tap instead of type.** Approving, answering, stopping and switching models are buttons, and Markdown, tables, charts and changes are rendered. A terminal on a phone makes Esc, Shift+Tab and the arrow keys hard to reach, and the text is small.
- **No SSH to open up.** No SSH key on the phone, no port or VPN to set up. A paired device works with Claude sessions; it does not get a shell on your Mac.
- **It tells you when it needs you.** Push notifications when Claude is waiting or done; a terminal stays quiet.
- **Everything at a glance.** Every project’s sessions and their status in one list, instead of switching between tmux windows.

## Why not a tool that starts its own Claude Code?

Some remote tools start their own Claude Code, running it in a terminal or driving it through `claude -p` or the
Agent SDK. ccdr does not start another Claude Code. It drives the Claude Code Desktop you already use:

- The sessions are the ones in the desktop app, not a separate set. What you do on your phone shows up in the app, and the other way round.
- Everything the desktop app offers stays as it is, and ccdr follows its way of working: approvals, questions, task lists, suggested next steps and split view.
- No extra account or relay service, and no app on the phone: one small program on the Mac and a browser.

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
- Go 1.26.3 or newer and Node.js 22, only to build from source

> **Only macOS for now.** ccdr has been built and tested on macOS only. Most of it is plain Go and web code, but the few
> pieces that touch the operating system (where Claude keeps its data, how long the keyboard and mouse have been idle,
> safe file access) live in `internal/platform` and exist only for macOS, so it does not yet build for Windows or Linux.
> Porting means adding those pieces for the other system, and it needs the Claude desktop app to run there.
> Contributions are welcome; please test on your own machine.

## Quick start

**1. Install**

With [Homebrew](https://brew.sh):

```bash
brew install Woo0ood/tap/ccdr
```

Or download the latest release, a single program for both Apple silicon and Intel Macs:

```bash
curl -fsSL https://github.com/Woo0ood/claude-code-desktop-remote/releases/latest/download/ccdr-macos.tar.gz | tar -xz
```

This puts the program at `ccdr/ccdr`. The release is not notarized by Apple. Homebrew and `curl` install it without
a warning; if you download the archive in a browser instead, macOS blocks it until you run
`xattr -dr com.apple.quarantine ccdr` on the unpacked folder.

Or build it from source:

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
ccdr
```

Use `./ccdr/ccdr` for the downloaded release and `./bin/ccdr` for a build from source. Check the connection with
`ccdr --probe`, which prints the Claude window ID it found. With Homebrew, `brew services start ccdr` keeps it
running in the background and starts it again when you log in.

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

**Releasing.** Push a tag such as `v0.2.0` to `master`. The Release workflow tests the code, builds one universal
macOS binary, publishes a GitHub release with notes grouped from the commit messages, and updates the Homebrew
formula in `Woo0ood/homebrew-tap` (through a deploy key stored as the `HOMEBREW_TAP_DEPLOY_KEY` secret). To check a build locally, run
`make web` and then `scripts/package-release.sh v0.0.0-local`.

## License

ccdr is released under the [MIT License](LICENSE).

## Acknowledgments

ccdr is inspired by [Relaymote](https://github.com/ashwarsadh/relaymote), a phone and desktop client for the
Claude Desktop Code tab, and some of its JavaScript comes from that project. Thank you to the Relaymote
contributors. Relaymote is released under the MIT License; its license is kept in
[`licenses/relaymote/LICENSE`](licenses/relaymote/LICENSE).
