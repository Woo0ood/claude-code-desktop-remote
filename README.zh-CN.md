<p align="center">
  <img src="web/public/icon.svg" width="88" height="88" alt="">
</p>

<h1 align="center">Claude Code Desktop Remote</h1>

<p align="center">
  在任何设备上继续使用 Mac 上的 Claude 桌面应用：<br>
  离开电脑时也能看会话、批准请求、发起新任务。
</p>

<p align="center"><a href="README.md">English</a> · 简体中文</p>

<p align="center">
  <img src="assets/desktop.png" alt="电脑上的客户端：左侧会话列表，右侧三个会话分屏并排" width="100%">
</p>
<p align="center">
  <img src="assets/phone-home.png" alt="手机上的客户端：需要你处理的会话，可以直接批准或回答" width="280">
  &nbsp;&nbsp;
  <img src="assets/phone-session.png" alt="手机上的会话页：请求允许执行一条命令" width="280">
</p>

---

`ccdr` 是一个跑在 Claude 桌面应用旁边的小服务。它通过 Claude 自带的主进程调试器读取和操作这个应用，并提供两个网页：

- **客户端**：在手机、平板或另一台电脑上配对使用的网页应用，可以安装成 PWA；
- **控制页**：只在这台 Mac 上打开的本地页面，用来配对设备、修改设置、查看日志。

你的会话始终留在 Mac 上的 Claude 应用里，`ccdr` 只是把你在那里看到和做的事转过来。它唯一对接的外部服务是浏览器的推送服务，用来发通知。

> Claude Code Desktop Remote 是独立项目，并非 Anthropic 出品，也不受其认可或支持。

## 为什么用 ccdr

- **吃饭和蹲坑的时候也能继续操作 Claude Code Desktop。** 在手机上批准命令、回答问题、发下一条指令，回到电脑前直接接着干。
- **用的就是你 Claude Code Desktop 里的真实对话。** 工作都在你 Mac 上的 Claude 应用里进行，项目、设置、`CLAUDE.md`、技能、MCP 服务器和权限都是原来那一套。不走 `claude -p` 或 Agent SDK 另起炉灶，所以不会脱离你给 Claude Code 做的配置。
- **不反代 Claude Code。** ccdr 只是把桌面应用里显示的内容转过来、让你在里面操作，不反向代理 Claude Code，也不共享你的账号，尽量不违反 Anthropic 的用户协议。具体适用哪些条款，请自行确认。
- **官方 Remote Control 用不了的时候也能用。** 比如公司不允许使用 Remote Control，或者不允许在自己的手机、设备上登录 Claude Code Desktop。配对的设备从不登录 Claude，只和你的 Mac 通信。获得公司许可后，可以在内网里控制。我们也提供配置外部访问地址的能力，但这条路和其中的数据安全需要你自己保证。
- **尽量还原 Claude Code Desktop 的操作。** 客户端沿用桌面应用的用法：各种消息类型、审批和提问、任务清单、下一步建议，以及电脑上的分屏。
- **你在电脑前时不跟你抢。** 只有当 Mac 的键盘和鼠标闲置一段时间后（时长可以设置），ccdr 才会往 Claude 里输入，手机上的操作不会插进你正在做的事情里。
- **不用安装专门的客户端，打开网页就能用。** 任何有浏览器的设备都可以：打开客户端地址、完成配对即可，不需要专门的应用，也不用去应用商店。想更进一步，可以把它安装成 PWA 应用，像普通应用一样从主屏幕或桌面全屏打开。
- **不经过任何云服务。** ccdr 是 Mac 上的一个小程序，网页就打包在里面。唯一涉及的外部服务是浏览器的推送服务，用来发通知。
- **谁能连进来由你决定。** 设备用一次性配对码或你设置的密码配对，每台设备都可以随时移除，控制页只能在这台 Mac 上打开。

## 最适合谁

官方的 [Remote Control](https://code.claude.com/docs/en/remote-control) 只能在 Claude Code 通过 claude.ai 登录 Claude 订阅账号时使用：不支持 API Key，也不支持 Amazon Bedrock、Microsoft Foundry，以及把 `ANTHROPIC_BASE_URL` 指向 Anthropic 官方 API 以外地址的情况。ccdr 不关心 Claude Code 用什么方式连到模型：只要你 Mac 上的 Claude Code Desktop 能在你的配置下正常工作，ccdr 就能用。所以下面这些用户尤其适合用 ccdr：

- 使用第三方 API 服务（比如 Vercel、OpenRouter、Azure）的用户；
- 使用企业自建 LLM Gateway 的用户；
- 通过兼容接口使用 DeepSeek、GLM、Kimi 等开源模型的用户；
- 使用本地部署模型的用户。

## 为什么不直接 SSH 回去用 Claude Code CLI？

你当然可以 SSH 回 Mac，在 tmux 里跑 `claude`。ccdr 适合不想这么做的情况：

- **你选 Claude Code Desktop 是有原因的。** 它有 CLI 没有的东西：可以逐行评论的改动对比视图、自带浏览器预览、聊天/改动对比/浏览器/终端并排的面板、claude.ai 连接器、PR 自动修 CI 和就绪后合并、computer use、定时任务。ccdr 配合 Claude Code Desktop 使用，让这样工作的人离开电脑后也能方便地远程接着推进同一批会话，回到电脑前一切都还在原处。
- **接管正在运行的会话，而不是另开一份。** 通过 SSH 用 `claude --resume` 可以恢复对话，但那是从保存的记录另起一个新的 Claude Code 进程：桌面应用里正在等的审批和提问，它回答不了，还在进行的那一轮，它也跟不上。ccdr 操作的就是桌面应用里那个正在运行的会话，可以直接批准、回答、停止，也能看到实时进度。
- **在手机上点按钮，而不是敲终端。** 批准、回答、停止、换模型都是按钮；Markdown、表格、图表和改动都渲染好了。手机上的终端很难按 Esc、Shift+Tab 和方向键，字也小。
- **不用开放 SSH。** 不用在手机上存 SSH 密钥，也不用开放端口或配 VPN。配对的设备只能操作 Claude 会话，拿不到 Mac 的 shell。
- **会主动提醒你。** Claude 需要你或者干完活时推送通知；终端里没人提醒。
- **一眼看全。** 所有项目的会话和状态都在一个列表里，不用在 tmux 窗口之间来回切。

## 为什么不用自己启动 Claude Code 的远程工具？

有些远程工具会自己启动 Claude Code：在终端里运行它，或者通过 `claude -p`、Agent SDK 驱动它。ccdr 不另起 Claude Code，而是直接操作你已经在用的 Claude Code Desktop：

- 会话就是桌面应用里那些会话，不是另一套；手机上做的事，回到桌面应用里都看得到，反过来也一样。
- 桌面应用提供的一切都原样保留，ccdr 还沿用了它的操作方式：审批、提问、任务清单、下一步建议和分屏。
- 不需要另外注册账号或使用中继服务，手机上也不用装 App，只要 Mac 上的一个小程序加浏览器。

## 工作原理

```
  phone / laptop                     your Mac
 ┌──────────────┐   HTTPS / LAN   ┌──────────────────────────────┐
 │   client     │ ──────────────▶ │  ccdr  :8790  client          │
 │  (browser)   │                 │        :8791  control page    │──▶ Claude desktop app
 └──────────────┘                 │               (this Mac only) │    (debugger :6665)
                                  └──────────────────────────────┘
```

- `ccdr` 只连接 `127.0.0.1` 上的 Claude 调试器，会话文件从 `~/Library/Application Support/Claude` 和 `~/.claude` 读取。
- 往 Claude 窗口里输入之前，它会等你离开键盘鼠标一段时间（默认 120 秒），不会跟你抢着操作。
- 推送通知走各家浏览器的标准 Web Push 服务。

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

*电脑上的分屏*

- 最多四个会话并排，可以分列，每列最多上下两格，每一格都是完整的会话，有自己的输入框
- 从会话列表拖到想放的位置，拖放即可分屏、交换或移动；列宽和行高可调，布局会被记住
- 用快捷键切换焦点、移动、新开和关闭分屏格（Mac 上是 ⌃⌘，其他系统是 Ctrl 加 Windows 键或 Super 键）

*其他*

- 在任意项目里发起新任务，可选模型、思考强度和权限模式，也可以从建议的任务直接开始
- 定时任务：包括 Claude 的 Code 标签页和 Cowork 里的，显示下次运行、最近的运行记录，可以暂停和恢复
- Claude 需要你或任务完成时推送通知；可以在手机和电脑上安装成应用
- 手机、平板、电脑都能用；浅色和深色；中文和英文

**控制页**（`http://127.0.0.1:8791`，只能在这台 Mac 上打开）

- 概览：Claude 连接状态、客户端地址和会话动态
- 用一次性配对码和二维码，或永久配对密码来配对设备；可以重命名、发测试通知、移除设备
- 保存后立即生效的设置：公网地址、调试端口、操作前等待空闲时间、通知、新建任务的默认值
- 最近的日志，支持筛选和搜索

## 环境要求

- macOS，并装有 Claude 桌面应用
- 只有从源码编译时才需要 Go 1.26.3 或更高版本，以及 Node.js 22

> **目前只支持 macOS。** ccdr 只在 macOS 上编译和测试过。它大部分是普通的 Go 和网页代码，但少数和操作系统打交道的部分（Claude 的数据放在哪里、键盘鼠标闲置了多久、安全地读写文件）放在 `internal/platform` 里，目前只有 macOS 的实现，所以还不能在 Windows 或 Linux 上编译。移植需要为对应系统补上这几块，并且那个系统上要能运行 Claude 桌面应用。欢迎贡献，请在自己的机器上测试。

## 快速开始

**1. 安装**

用 [Homebrew](https://brew.sh)：

```bash
brew install Woo0ood/tap/ccdr
```

或者下载最新版本，一个程序同时支持 Apple 芯片和 Intel 的 Mac：

```bash
curl -fsSL https://github.com/Woo0ood/claude-code-desktop-remote/releases/latest/download/ccdr-macos.tar.gz | tar -xz
```

程序会放在 `ccdr/ccdr`。发布的版本没有经过 Apple 公证：用 Homebrew 或 `curl` 安装不会有任何提示；如果是在浏览器里下载的压缩包，macOS 会拦住它，需要对解压出来的目录运行 `xattr -dr com.apple.quarantine ccdr` 后才能打开。

或者从源码编译：

```bash
cd web && npm ci && cd ..
```

```bash
make build
```

这一步会先构建网页，再把它们打包进同一个可执行文件 `bin/ccdr`。

**2. 打开 Claude 的调试器**

**Developer** 菜单只在开发者模式下才会出现。第一次使用时，先在 Claude 桌面应用里选择 **Help › Troubleshooting › Enable Developer Mode** 打开开发者模式。

然后选择 **Developer › Enable Main Process Debugger**，菜单项上会显示它打开的端口（默认 `localhost:6665`）。每次重启 Claude 后都要再做一次这一步。

**3. 运行**

```bash
ccdr
```

下载安装的用 `./ccdr/ccdr`，从源码编译的用 `./bin/ccdr`。可以用 `ccdr --probe` 检查连接，它会打印找到的 Claude 窗口 ID。用 Homebrew 安装的话，`brew services start ccdr` 可以让它在后台一直运行，登录后自动启动。

**4. 配对设备**

在 Mac 上打开 `http://127.0.0.1:8791`，进入 **设备与配对**，点 **生成配对码**。用新设备扫二维码，或在新设备上打开客户端地址后输入配对码。配对码只能用一次，10 分钟后失效。

## 在其他设备上使用

客户端默认监听 `127.0.0.1:8790`，只有这台 Mac 自己能打开。

- **在局域网内：** 在 `~/.ccdr/settings.json` 里把 `appAddr` 设成 Mac 的局域网地址，比如 `192.168.1.20:8790`，然后重启 `ccdr`。配对链接会随之使用这个地址。
- **在任何网络下：** 先自行让客户端端口可以从外网访问，比如通过你自己的域名、反向代理或 VPN，再把这个地址填进控制页设置里的 **公网地址**。`ccdr` 不提供外网访问，只用这个地址生成配对链接和二维码，并接受这个域名的请求。凡是离开本地网络的访问，都请使用 HTTPS。

如果 `ccdr` 前面有反向代理，把代理的地址写进 `trustedProxies`，这样限流和设备记录才会用到真实的客户端 IP。

## 配置

设置保存在 `~/.ccdr/settings.json`。大部分项可以在控制页里修改，控制页会写入这个文件，并且不用重启就生效。

| 键 | 默认值 | 含义 |
| --- | --- | --- |
| `appAddr` | `127.0.0.1:8790` | 客户端监听的地址 |
| `adminAddr` | `127.0.0.1:8791` | 控制页地址，必须在 `127.0.0.1` 上 |
| `cdpPort` | `6665` | Claude 主进程调试器的端口 |
| `idleGateSeconds` | `120` | 往 Claude 输入前需要的空闲时间，`0` 表示不等 |
| `remote.publicUrl` | 无 | 客户端的公网地址，比如 `https://ccdr.example.com` |
| `newSession` | 跟随 Claude | 新任务默认的 `model`、`effort` 和 `instructions` |
| `notifications.pushSubject` | 公网地址 | 发给推送服务的联系方式（`mailto:` 或 `https://`） |
| `trustedProxies` | 无 | 客户端前面的反向代理的 IP 或 CIDR |

环境变量会覆盖配置文件：`CCDR_HOME`（数据目录，默认 `~/.ccdr`）、`CCDR_APP_ADDR`、`CCDR_ADMIN_ADDR`、`CCDR_WEB_DIST`、`CCDR_CLAUDE_APP_DIR` 和 `CLAUDE_CONFIG_DIR`。

## 命令行

| 参数 | 作用 |
| --- | --- |
| `--client-port N` | 客户端改用端口 `N`，不用配置里的端口 |
| `--admin-port N` | 控制页改用端口 `N`（仍然只监听 `127.0.0.1`） |
| `--probe` | 检查和 Claude 的连接后退出；加上 `--cdp-port N` 可以换一个调试端口试 |
| `--version` | 打印版本号后退出 |

优先级：命令行参数 > 环境变量 > `settings.json`。

## 安全

已配对的设备能做你在 Claude 应用里能做的一切，包括在你的 Mac 上运行命令。配对一台设备，就相当于把键盘交给它。

- 控制页只接受发往它自己端口上 `127.0.0.1` 或 `localhost` 的请求，所有修改都必须是带 CSRF 令牌的同源请求。
- 客户端只接受发往已配置主机（`appAddr`、本机地址和公网地址）的请求，所有接口都要求已配对的设备。
- 配对码只能用一次，10 分钟后失效，并有频率限制。移除设备后它会立即退出。
- `ccdr` 的数据保存在 `~/.ccdr`，除了本机的 Claude 调试器和浏览器推送服务，不会对外发起任何连接。

## 排障

- **“连不上 Claude”：** 重新打开调试器（第 2 步），并确认设置里的端口和 Claude 菜单上显示的一致。
- **`address already in use`：** 8790 或 8791 被别的程序占用了。停掉它，或者换端口启动，比如 `./bin/ccdr --client-port 8794 --admin-port 8795`。
- **设备在外网连不上：** 确认公网地址在那个网络下能打开客户端，并且和设置里填的完全一致。
- **终端里看不出问题：** 控制页的 **日志** 里有最近 500 行输出。

## 开发

```
cmd/ccdr          入口和服务装配
internal/admin    控制页接口
internal/httpapi  客户端接口
internal/desktop  通过调试器读取和操作 Claude 应用
internal/auth     配对、设备和请求校验
web/src           客户端（app.tsx）和控制页（admin.tsx、admin/）
```

| 命令 | 作用 |
| --- | --- |
| `make build` | 构建网页和可执行文件 |
| `make test` | 运行 Go 测试 |
| `make web` | 只构建网页 |
| `make leak` | 扫描受版本管理的文件里有没有密钥和个人信息 |

**发布。** 在 `master` 上推一个 tag，比如 `v0.2.0`。Release 工作流会测试代码、编译一个 macOS 通用二进制、按提交信息分组生成发布说明并创建 GitHub Release，同时更新 `Woo0ood/homebrew-tap` 里的 Homebrew 安装配置（通过存成 `HOMEBREW_TAP_DEPLOY_KEY` Secret 的部署密钥）。想在本地检查打包结果，先运行 `make web`，再运行 `scripts/package-release.sh v0.0.0-local`。

## 许可证

ccdr 以 [MIT 许可证](LICENSE)发布。

## 致谢

ccdr 的灵感来自 [Relaymote](https://github.com/ashwarsadh/relaymote)（一个用手机和电脑操作 Claude 桌面应用 Code 标签页的客户端），部分 JavaScript 代码也来自这个项目，感谢 Relaymote 的贡献者们。Relaymote 以 MIT 许可证发布，它的许可证原文保存在 [`licenses/relaymote/LICENSE`](licenses/relaymote/LICENSE)。
