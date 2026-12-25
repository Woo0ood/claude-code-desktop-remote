<p align="center">
  <img src="web/public/icon.svg" width="88" height="88" alt="">
</p>

<h1 align="center">Claude Code Desktop Remote</h1>

<p align="center">
  <b>纯粹的 Claude Code，随时随地。</b><br>
  让 Claude Code 在你信任的 Mac、Windows 或 Linux 机器和网络里干活，你在手机或任何一台电脑的浏览器里，<br>
  用接近 Claude Desktop 的界面审批、回答、发消息。不管用的是订阅、API Key、中转站还是自部署模型。
</p>

<p align="center"><a href="README.md">English</a> · 简体中文</p>

https://github.com/user-attachments/assets/9ac77140-02e1-48b0-8652-ffd21d167a8a

<p align="center">
  <img src="assets/desktop.png" alt="电脑上的客户端：左侧会话列表，右侧三个会话分屏并排" width="100%">
</p>
<p align="center">
  <img src="assets/phone-home.png" alt="手机上的客户端：需要你处理的会话，可以直接批准或回答" width="280">
  &nbsp;&nbsp;
  <img src="assets/phone-session.png" alt="手机上的会话页：请求允许执行一条命令" width="280">
</p>

---

`ccdr` 是一个跑在 Claude Code 所在机器上的小服务。它有两种方式连接 Claude：

- **Desktop**（macOS / Windows）：通过 Claude 自带的主进程调试器，读取和操作你正在用的 Claude 桌面应用。会话始终留在桌面应用里，`ccdr` 只是把你在那里看到和做的事转过来。
- **CLI**（Linux，或者没装桌面应用的 Mac）：由 `ccdr` 自己运行 Claude Code，每个会话一个 `claude` 进程，启动参数和桌面应用用的一样。

两种方式下，它都提供两个网页：

- **客户端**：在手机、平板或另一台电脑上配对使用的网页应用，可以安装成 PWA；
- **控制页**：只能在这台机器上打开的本地页面，用来配对设备、修改设置、查看日志。

只需要一个可执行文件和一个浏览器。`ccdr` 不在 Claude Code 上面加任何自己的东西：不调用别的 agent，不编排工作流，不做工作台，也不加 Claude Desktop 没有的功能。少即是多，你用到的就是 Claude Code 本身，只是在哪儿都能用 Claude Desktop 那样的界面打开。它唯一对接的外部服务是浏览器的推送服务，用来发通知。

> Claude Code Desktop Remote 是独立项目，并非 Anthropic 出品，也不受其认可或支持。

## 为什么用 ccdr

- **我前脚刚离开电脑去吃饭、蹲坑、逛街、约会，Claude 后脚就弹出来等我点「允许」。** 现在掏出手机点一下就行，回答问题、发下一条指令也都可以。在婚礼上、跳伞前、冲浪的间隙也一样，Claude 会一直干到你回来。
- **Claude Code 留在你信任的地方。** 让它跑在你信任的机器和网络里，比如家里的 Mac、公司内网的开发机、你自己的服务器。项目、密钥和 Claude 的登录都留在那台机器上，配对的设备只能操作 Claude 会话，拿不到那台机器的 shell。
- **不挑模型，也不挑接入方式。** Claude 订阅、API Key、中转站、企业 LLM 网关、第三方或自部署的模型，只要 Claude Code 在那台机器上能用，ccdr 就能用。官方 Remote Control 用不了的时候（比如公司不允许，或者没用 claude.ai 订阅登录），ccdr 照样可以。详见[常见问题](#常见问题)。
- **原汁原味的 Claude Code，什么都不加。** 项目、设置、`CLAUDE.md`、技能、MCP 和权限都是原来那一套，模型和斜杠命令也一样。Desktop 模式下用的就是桌面应用里正在运行的会话，正在等的审批和提问可以直接处理；CLI 模式下，Claude Code 按桌面应用的方式运行。
- **在 Linux 上也有接近 Desktop 的体验，不用 SSH。** Claude Code 跑在 Linux 服务器或开发机上时，改动对比、审批卡片、分屏和推送通知都在浏览器里，不用开着 SSH 对着终端。在终端里开过的对话也会出现在列表里，可以接着聊。
- **打开网页就能用。** 不用装专门的客户端，想要的话可以安装成 PWA 应用；不经过任何云服务。
- **不打扰，也不乱放人进来。** Desktop 模式下，你在 Mac 前时它不会往 Claude 里输入。设备要用配对码或你设置的密码才能连进来，随时可以移除。

## 工作原理

```
  phone / laptop                    your Mac / Windows / Linux machine
 ┌──────────────┐  HTTPS / LAN   ┌──────────────────────────────┐
 │   client     │ ─────────────▶ │  ccdr  :8790  client         │──▶ Desktop: Claude desktop app
 │  (browser)   │                │        :8791  control page   │      (debugger :6665)
 └──────────────┘                │        (this machine only)   │──▶ CLI: one `claude` process
                                 └──────────────────────────────┘      per session
```

**Desktop 模式**

- `ccdr` 只连接 `127.0.0.1` 上的 Claude 调试器，会话文件从 `~/Library/Application Support/Claude` 和 `~/.claude` 读取。
- 往 Claude 窗口里输入之前，它会等你离开键盘鼠标一段时间（默认 120 秒），不会跟你抢着操作。

**CLI 模式**

- `ccdr` 在会话所在的目录里启动 `claude`，用 stream-json 和它通信，和桌面应用的做法一样。进程空闲超过 `cli.idleMinutes`（默认 30 分钟）就会被停掉，下一条消息会接着原来的对话继续。
- 对话保存在 Claude Code 一直保存的位置（`~/.claude/projects`），所以在终端里用 `claude --resume` 照样能找到；在终端里开的对话也会显示在客户端里。
- `ccdr` 只额外给 Claude 一个任务清单工具，让客户端的计划面板能像在 Desktop 里一样跟上 Claude 的进度。

推送通知走各家浏览器的标准 Web Push 服务。

## Desktop 还是 CLI

两种模式用的是同一个客户端，大部分功能都一样，区别如下：

| | Desktop | CLI |
| --- | --- | --- |
| 运行环境 | 装有 Claude 桌面应用的 macOS 或 Windows | 装好 Claude Code 的 Linux 或 macOS |
| 会话从哪来 | 桌面应用里的会话，正在运行的也能接管 | 从客户端发起的会话，以及终端里开过的对话 |
| 准备工作 | 每次重启 Claude 后打开调试器 | 装好 Claude Code 就行 |
| 审批、提问、计划、排队、停止 | ✓ | ✓ |
| 回退、撤销回退、分支会话 | ✓ | ✓ |
| 在 worktree 或临时目录里发起新任务 | ✓ | ✓ |
| 连接器、快速模式、上下文和套餐用量 | ✓ | ✓ |
| 额度用完后自动继续 | ✓ | ✓ |
| 定时任务、建议的任务、Ultracode | ✓ | 暂不支持 |
| 立即发送排队的消息 | 插进正在进行的这一轮 | 等这一轮结束后马上发出 |

在 Mac 上可以在控制页的 **设置 → 连接方式** 里选择，切换会重启 `ccdr`。Linux 上只有 CLI 模式，Windows 上只有 Desktop 模式。

## 功能

**客户端**

*会话*

- 按项目分组的会话列表，实时显示状态：运行中（以及正在做哪一步）、等你处理、已完成、未读
- 不用点进会话，直接在列表里批准、回答或停止
- 收藏、重命名、归档，按标题或对话内容搜索；分支出来的会话显示在原会话下面

*会话内*

- 完整的对话：Markdown、代码、表格、可折叠的工具步骤、图表，以及 Claude 发来的文件
- 命令、修改和访问的审批卡：允许一次、始终允许，或拒绝并告诉它该怎么做
- 回答 Claude 的提问，跟着它的任务清单看进度，用它给的下一步建议一键回复
- Claude 工作时也能继续输入：消息排队到这一轮结束再发，也可以立即发送；可以附加照片和文件、使用斜杠命令
- 切换模型、思考强度、快速模式和权限模式；回到之前的某条消息，或从那里分支出新会话
- 侧边页面：带差异对比的文件改动、项目文件、Pull Request（检查、评审、合并）、后台任务
- 上下文和套餐用量、连接器、朗读回复
- 5 小时额度用完时，可以在额度重置后自动让 Claude 接着做，和 Claude Desktop 的做法一样

*电脑上的分屏*

- 最多四个会话并排，可以分列，每列最多上下两格，每一格都是完整的会话，有自己的输入框
- 从会话列表拖到想放的位置，拖放即可分屏、交换或移动；列宽和行高可调，布局会被记住
- 用快捷键切换焦点、移动、新开和关闭分屏格（Mac 上是 ⌃⌘，其他系统是 Ctrl 加 Windows 键或 Super 键）

*其他*

- 在任意项目里发起新任务，可选模型、思考强度和权限模式；Desktop 模式下也可以从建议的任务直接开始
- 定时任务（Desktop 模式）：包括 Claude 的 Code 标签页和 Cowork 里的，显示下次运行、最近的运行记录，可以暂停和恢复
- Claude 需要你或任务完成时推送通知；可以在手机和电脑上安装成应用
- 手机、平板、电脑都能用；浅色和深色；中文和英文

**控制页**（`http://127.0.0.1:8791`，只能在运行 `ccdr` 的机器上打开）

- 概览：Claude 连接状态、客户端地址和会话动态
- 用一次性配对码和二维码，或永久配对密码来配对设备；可以重命名、发测试通知、移除设备
- 在 **设置 → 连接方式** 里选择 Desktop 或 CLI 模式
- 保存后立即生效的设置：公网地址、当前模式的相关设置、通知、新建任务的默认值
- 最近的日志，支持筛选和搜索

## 环境要求

- **Desktop 模式：** macOS 或 Windows，并装有 Claude 桌面应用
- **CLI 模式：** Linux 或 macOS，装好并登录了 [Claude Code](https://code.claude.com/docs/en/setup)。Claude Code 用什么方式连模型都可以，只要在终端里 `claude` 能正常用
- 只有从源码编译时才需要 Go 1.26.3 或更高版本，以及 Node.js 22

发布的安装包有 macOS（Apple 芯片和 Intel 通用）、Linux（x86-64 和 arm64）以及 Windows（x86-64 和 arm64）版本。Homebrew 只支持 macOS。Windows 只支持 Desktop 模式，CLI 模式仍只在 Linux 和 macOS 上受支持。

## 快速开始

**1. 安装**

在 Mac 上用 [Homebrew](https://brew.sh)：

```bash
brew install Woo0ood/tap/ccdr
```

或者下载最新版本，一个程序同时支持 Apple 芯片和 Intel 的 Mac：

```bash
curl -fsSL https://github.com/Woo0ood/claude-code-desktop-remote/releases/latest/download/ccdr-macos.tar.gz | tar -xz
```

在 Linux 上下载对应架构的版本（x86-64 或 arm64）：

```bash
curl -fsSL https://github.com/Woo0ood/claude-code-desktop-remote/releases/latest/download/ccdr-linux-$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz | tar -xz
```

Linux 版是静态链接的单个程序，glibc 和 musl（比如 Alpine）的发行版都能直接运行。

程序会放在 `ccdr/ccdr`。macOS 的发布版本没有经过 Apple 公证：用 Homebrew 或 `curl` 安装不会有任何提示；如果是在浏览器里下载的压缩包，macOS 会拦住它，需要对解压出来的目录运行 `xattr -dr com.apple.quarantine ccdr` 后才能打开。

在 Windows 上，从 [Releases](https://github.com/Woo0ood/claude-code-desktop-remote/releases/latest) 下载 `ccdr-windows-amd64.zip`（Intel/AMD 处理器）或 `ccdr-windows-arm64.zip`（ARM 处理器），解压后在 PowerShell 中进入解压目录，准备好 Claude 调试器（见第 2 步），执行 `.\ccdr\ccdr.exe`。Windows 可执行文件是免安装版，未进行 Authenticode 签名；可用 `checksums.txt` 校验压缩包。

或者从源码编译（需要 Go 1.26.3+ 和 Node.js 22）：

```bash
cd web && npm ci && cd ..
make build
```

Windows 上请在 PowerShell 中执行：

```powershell
cd web
npm ci
npm run build
cd ..
go build -o bin/ccdr.exe ./cmd/ccdr
```

这一步会先构建网页，再把它们打包进同一个可执行文件 `bin/ccdr`（Windows 为 `bin/ccdr.exe`）。

**2. 准备好 Claude**

*Desktop 模式。* **Developer** 菜单只在开发者模式下才会出现。第一次使用时，先在 Claude 桌面应用里选择 **Help › Troubleshooting › Enable Developer Mode** 打开开发者模式。然后选择 **Developer › Enable Main Process Debugger**，菜单项上会显示它打开的端口（默认 `localhost:6665`）。每次重启 Claude 后都要再做一次这一步。

*CLI 模式。* 装好 Claude Code，在终端里运行一次 `claude` 完成登录，`ccdr` 会用同样的登录和设置。Linux 上默认就是 CLI 模式；在 Mac 上可以用 `ccdr --backend cli` 启动，或者之后在控制页里切换。

**3. 运行**

```bash
ccdr
```

下载安装的用 `./ccdr/ccdr`，从源码编译的用 `./bin/ccdr`（Windows 分别为 `.\ccdr\ccdr.exe` 和 `.\bin\ccdr.exe`）。可以用 `ccdr --probe` 检查连接：Desktop 模式下它会打印找到的 Claude 窗口 ID，CLI 模式下打印 Claude Code 的版本号。用 Homebrew 安装的话，`brew services start ccdr` 可以让它在后台一直运行，登录后自动启动。

**4. 配对设备**

在运行 `ccdr` 的机器上打开 `http://127.0.0.1:8791`，进入 **设备与配对**，点 **生成配对码**。用新设备扫二维码，或在新设备上打开客户端地址后输入配对码。配对码只能用一次，10 分钟后失效。

控制页只能在那台机器上打开。如果它是一台要通过网络连接的服务器，配置时转发一次端口，再在你自己的电脑上打开 `http://127.0.0.1:8791`：

```bash
ssh -L 8791:127.0.0.1:8791 user@server
```

配对完成后，设备直接用客户端地址连接，不再需要 SSH。

## 在其他设备上使用

客户端默认监听 `127.0.0.1:8790`，只有这台机器自己能打开。

- **在局域网内：** 在 `~/.ccdr/settings.json` 里把 `appAddr` 设成这台机器的局域网地址，比如 `192.168.1.20:8790`，然后重启 `ccdr`。配对链接会随之使用这个地址。
- **在任何网络下：** 先自行让客户端端口可以从外网访问，比如通过你自己的域名、反向代理或 VPN，再把这个地址填进控制页设置里的 **公网地址**。`ccdr` 不提供外网访问，只用这个地址生成配对链接和二维码，并接受这个域名的请求。凡是离开本地网络的访问，都请使用 HTTPS。

如果 `ccdr` 前面有反向代理，把代理的地址写进 `trustedProxies`，这样限流和设备记录才会用到真实的客户端 IP。

## 配置

设置保存在 `~/.ccdr/settings.json`。大部分项可以在控制页里修改，控制页会写入这个文件，并且不用重启就生效。

| 键 | 默认值 | 含义 |
| --- | --- | --- |
| `appAddr` | `127.0.0.1:8790` | 客户端监听的地址 |
| `adminAddr` | `127.0.0.1:8791` | 控制页地址，必须在 `127.0.0.1` 上 |
| `backend` | macOS / Windows 为 `desktop`，Linux 为 `cli` | 连接方式。通过 `--backend` 或 `CCDR_BACKEND` 指定后，控制页会锁定选项。 |
| `cli.command` | `claude` | CLI 模式：Claude Code 可执行文件，可以是 `PATH` 里的名称，也可以是完整路径 |
| `cli.idleMinutes` | `30` | CLI 模式：`claude` 进程空闲多少分钟后停掉，可设为 1 至 1440 |
| `cli.importSdkSessions` | `false` | CLI 模式：会话列表里是否也显示 `claude -p` 和 Agent SDK 产生的会话。默认只显示在终端里交互式运行的对话 |
| `cli.autoContinue` | `true` | CLI 模式：5 小时额度用完后，是否在额度重置后自动继续。Claude Code 设置里的 `autoContinueAtUsageLimit: false` 会关闭它 |
| `cdpPort` | `6665` | Desktop 模式：Claude 主进程调试器的端口 |
| `idleGateSeconds` | `120` | Desktop 模式：往 Claude 输入前需要的空闲时间，`0` 表示不等 |
| `remote.publicUrl` | 无 | 客户端的公网地址，比如 `https://ccdr.example.com` |
| `newSession` | 跟随 Claude | 新任务默认的 `model`、`effort` 和 `instructions` |
| `notifications.pushSubject` | 公网地址 | 发给推送服务的联系方式（`mailto:` 或 `https://`） |
| `trustedProxies` | 无 | 客户端前面的反向代理的 IP 或 CIDR |

环境变量会覆盖配置文件：`CCDR_HOME`（数据目录，默认 `~/.ccdr`）、`CCDR_APP_ADDR`、`CCDR_ADMIN_ADDR`、`CCDR_BACKEND`、`CCDR_CLAUDE_COMMAND`、`CCDR_WEB_DIST`、`CLAUDE_CONFIG_DIR`，以及 Desktop 模式用的 `CCDR_CLAUDE_APP_DIR`。

Desktop 模式会自动在官方账号数据目录（macOS `~/Library/Application Support/Claude`、Windows `%APPDATA%\Claude`、Linux `~/.config/Claude`）和第三方推理模式数据目录（同级的 `Claude-3p`，如 CC Switch 在 macOS 使用的 `~/Library/Application Support/Claude-3p`、Windows 使用的 `%LOCALAPPDATA%\Claude-3p`）之间选择会话记录最近更新的一个。也可以用 `claudeAppDir` 配置项或 `CCDR_CLAUDE_APP_DIR` 环境变量手动指定。

## 命令行

| 参数 | 作用 |
| --- | --- |
| `--client-port N` | 客户端改用端口 `N`，不用配置里的端口 |
| `--admin-port N` | 控制页改用端口 `N`（仍然只监听 `127.0.0.1`） |
| `--backend desktop\|cli` | 这次运行使用指定的模式 |
| `--probe` | 检查和 Claude 的连接后退出。Desktop 模式下可以加上 `--cdp-port N` 换一个调试端口试 |
| `--version` | 打印版本号后退出 |

优先级：命令行参数 > 环境变量 > `settings.json`。

## 安全

已配对的设备能做你在那台机器上用 Claude Code 能做的一切，包括运行命令。配对一台设备，就相当于把键盘交给它。

- 控制页只接受发往它自己端口上 `127.0.0.1` 或 `localhost` 的请求，所有修改都必须是带 CSRF 令牌的同源请求。
- 客户端只接受发往已配置主机（`appAddr`、本机地址和公网地址）的请求，所有接口都要求已配对的设备。
- 配对码只能用一次，10 分钟后失效，并有频率限制。移除设备后它会立即退出。
- `ccdr` 的数据保存在 `~/.ccdr`。除了本机的 Claude 调试器（Desktop 模式）和浏览器推送服务，它自己不会对外发起任何连接。CLI 模式下，它启动的 `claude` 进程会照常连接你的模型服务。

## 排障

- **Desktop 模式下“连不上 Claude”：** 重新打开调试器（第 2 步），并确认设置里的端口和 Claude 菜单上显示的一致。
- **CLI 模式下“Claude Code 当前不可用”：** 先确认那台机器的终端里能运行 `claude`。如果终端里能用，`ccdr` 还是找不到（比如 `ccdr` 作为后台服务运行，拿不到你 shell 里的 `PATH`），就在设置里把 **Claude Code 命令** 填成 `command -v claude` 打印出的完整路径。
- **终端里的对话发不了消息：** 它还开在一个交互式的 `claude` 里。另一个 Claude Code 进程正在用的对话，`ccdr` 不会去操作，先在那边退出。
- **`address already in use`：** 8790 或 8791 被别的程序占用了。停掉它，或者换端口启动，比如 `./bin/ccdr --client-port 8794 --admin-port 8795`。
- **设备在外网连不上：** 确认公网地址在那个网络下能打开客户端，并且和设置里填的完全一致。
- **终端里看不出问题：** 控制页的 **日志** 里有最近 500 行输出。

## 常见问题

**适合哪些人？**

想在任何设备上安安静静地用 Claude Code，不想在它上面再叠一层东西的人。

官方的 [Remote Control](https://code.claude.com/docs/en/remote-control) 只能在 Claude Code 通过 claude.ai 登录 Claude 订阅账号时使用：不支持 API Key，也不支持 Amazon Bedrock、Microsoft Foundry，以及把 `ANTHROPIC_BASE_URL` 指向 Anthropic 官方 API 以外地址的情况。ccdr 不关心 Claude Code 用什么方式连到模型，只要它在那台机器上能正常工作就行，不管是在桌面应用里还是在终端里。所以下面这些用户尤其适合：

- 用 API Key 直接调用 Anthropic API 的用户；
- 使用第三方 API 服务或中转站（比如 Vercel、OpenRouter、Azure）的用户；
- 使用企业自建 LLM Gateway 的用户；
- 通过兼容接口使用 DeepSeek、GLM、Kimi 等开源模型的用户；
- 使用本地部署模型的用户。

**公司不允许用 Remote Control，或者不允许在自己的设备上登录 Claude，能用吗？**

配对的设备从不登录 Claude，只和运行 `ccdr` 的机器通信。获得公司许可后，可以在内网里使用。ccdr 也能配置外部访问地址，但这条路和其中的数据安全需要你自己保证。

**为什么不直接 SSH 上去用 Claude Code CLI？**

- **看到的是 Desktop 那样的界面，而不是终端。** 改动对比、审批卡片、文件改动和 PR 的侧边页面、多个会话并排，两种模式下都有。
- **接管正在运行的会话，而不是另开一份（Desktop 模式）。** 用 `claude --resume` 可以恢复对话，但那是从保存的记录另起一个新进程：桌面应用里正在等的审批和提问，它回答不了，还在进行的那一轮，它也跟不上。用 ccdr 的话，回到电脑前一切都还在原处。
- **在手机上点按钮，而不是敲终端。** 手机上的终端很难按 Esc、Shift+Tab 和方向键，字也小。
- **不用开放 SSH，还会主动提醒你。** 配对的设备只能操作 Claude 会话，拿不到那台机器的 shell；Claude 需要你或干完活时会推送通知。

**和其他 Claude Code 远程工具有什么不同？**

很多这类工具会在上面再搭一层：调用别的 agent、编排 agent 工作流、做一个工作台。ccdr 有意不做这些。Desktop 模式下它直接操作你已经在用的桌面应用，手机上做的事回到桌面应用里都看得到，反过来也一样。CLI 模式下它用桌面应用自己的参数运行 Claude Code，对话也保存在 Claude Code 原本的位置。不需要另外的账号或中继服务。

**会违反 Anthropic 的用户协议吗？**

Desktop 模式下，ccdr 只是把桌面应用里显示的内容转过来、让你在里面操作。CLI 模式下，它在你自己的机器上、用你自己的登录运行 Claude Code，方式和桌面应用一样。它不反向代理 Claude Code，也不共享你的账号，尽量不违反 Anthropic 的用户协议。具体适用哪些条款，请自行确认。

## 开发

```
cmd/ccdr          入口和服务装配
internal/admin    控制页接口
internal/httpapi  客户端接口
internal/desktop  通过调试器读取和操作 Claude 应用
internal/clihost  CLI 模式下运行 Claude Code 进程
internal/auth     配对、设备和请求校验
web/src           客户端（app.tsx）和控制页（admin.tsx、admin/）
```

| 命令 | 作用 |
| --- | --- |
| `make build` | 构建网页和可执行文件 |
| `make test` | 运行 Go 测试 |
| `make web` | 只构建网页 |
| `make leak` | 扫描受版本管理的文件里有没有密钥和个人信息 |

## 许可证

ccdr 以 [MIT 许可证](LICENSE)发布。

## 致谢

感谢 [LINUX.DO](https://linux.do) 和 [V2EX](https://www.v2ex.com) 社区为 ccdr 提供了交流的空间。

ccdr 的 Desktop 模式受 [Relaymote](https://github.com/ashwarsadh/relaymote)（一个用手机和电脑操作 Claude 桌面应用 Code 标签页的客户端）启发，Desktop 模式的部分 JavaScript 代码也来自这个项目，感谢 Relaymote 的贡献者们。Relaymote 以 MIT 许可证发布，它的许可证原文保存在 [`licenses/relaymote/LICENSE`](licenses/relaymote/LICENSE)。
