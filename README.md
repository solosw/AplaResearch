# AplaResearch

## 如何下载

打开 [solosw/AplaResearch 的 GitHub Releases](https://github.com/solosw/AplaResearch/releases)，展开最新正式版的 **Assets**，按**运行桌面的电脑**选择一个 ZIP。即使要连接 Linux 服务器，在 Windows 电脑上也应选择 Windows 包。

| 电脑系统 | 怎样查看处理器 | 如何选包 |
| --- | --- | --- |
| Windows | 打开「设置 → 系统 → 系统信息」，查看系统类型 | x64 选 `AplaResearch-windows-amd64.zip`，ARM64 选 `AplaResearch-windows-arm64.zip` |
| macOS | 苹果菜单 → 关于本机 | Apple 芯片选 `AplaResearch-darwin-arm64.zip`，Intel 选 `AplaResearch-darwin-amd64.zip` |

桌面包已带本机内核和两种 Linux SSH 内核，普通用户无需另下 `apla-core-*.zip`。`files.zip`（文件）和 `acp.zip`（AI 对话）是可选插件，留到应用启动后安装。

**尚未正式发版或缺少对应包时**，可使用已有的本地桌面包，或打开 [源码仓库](https://github.com/solosw/AplaResearch)，点 **Code → Download ZIP**，解压后按[从源码构建](#从源码构建)运行。源码 ZIP 不能作为桌面应用或插件直接安装。

## 如何运行

### 已有桌面包

桌面端支持 **Windows 和 macOS**。Linux 用作 SSH 远程服务器。完整解压后即可使用，无需安装 Go。Windows 请保留整个目录，`apla-core.exe` 负责本机工作区，`cores/` 里是连接 Linux 服务器时需要的文件。macOS 已将这些文件放在应用包内。

- **Windows** 双击解压目录中的 `AplaResearch.exe`。AI 对话等网页面板使用 Microsoft Edge WebView2。若面板提示缺少运行时，请安装或更新 [WebView2 Evergreen Runtime](https://developer.microsoft.com/microsoft-edge/webview2/)，重启应用。也可暂时点「在浏览器中打开」。
- **macOS** 将 `AplaResearch.app` 拖入「应用程序」，双击打开。

启动后默认连接本机。打开文件夹时选择本机，再选中要使用的目录即可。只在本机工作可以跳过 SSH 设置。

### 安装和更新插件

1. 打开「设置 → 插件管理」，核对「当前内核」的主机和平台。要在服务器上使用同一套插件，可先在本机安装，再按下文开启 SSH 插件同步。也可以连接后单独在远端安装。
2. 点「＋ 安装插件 → 官方插件」。桌面默认读取 `solosw/AplaResearch` 最新 Release 的 `plugins.json`。选「文件」或「AI 对话」，点「安装」，再打开插件卡片右侧的开关。打开工作区文件夹后，「文件」页自动显示该目录。右键工作区或点目录旁的「…」，选择「新建对话」可在右侧打开独立对话。[AI 对话还需配置 Agent](plugins/acp/README.md#第一次使用)。
3. 正式发版前若列表或包缺失，切到「本机 ZIP」，浏览选择桌面电脑上的插件 ZIP，无需解压。也可用「远程 ZIP」粘贴公开 HTTPS 直链，或用「目录 / Git」选择内核主机上的预制包目录或填写公开 HTTPS Git 地址。**连接 SSH 时，三种 ZIP 都由桌面读取或下载后上传到远端内核。**
4. 点击卡片进入插件自己的「设置」，切换到「使用指南」查看操作步骤。返回列表点「检查更新」可比较官方版本。保存工作、结束调用并在详情页停用插件，再点「更新」，确认来源和版本，成功后重新启用。卸载也要先停用，卸载后保留数据和日志。详见[安装来源、更新与卸载](doc/external-plugins.md#第一次安装插件)。

### 连接 Linux 服务器

远端支持 **Linux x86-64 和 ARM64**。准备好服务器地址、SSH 端口、登录名，以及密码或本机的私钥文件。无需预装 AplaResearch、Go 或数据库服务。

1. 打开「设置 → SSH 服务器 → ＋ 添加服务器」。在「主机」填主机名或 IPv4 地址，用户名和端口分开填，默认端口为 `22`。
2. 选择「密码」或「私钥」。使用私钥时可在这里预填私钥文件路径，也可等连接时再填写。需要自动安装和更新插件时，勾选「连接时自动同步本机插件」。此选项按服务器保存，默认关闭，已有服务器可点「编辑」开启。点「保存」，再连接或重新连接。
3. 第一次连接时，向管理员核对屏幕上的主机指纹。确认一致后点「信任此指纹」，按提示输入密码或私钥口令并连接。指纹发生变化时应用会阻止连接，请先核实原因。要记住凭据，勾选「加密保存登录密码」或「加密保存私钥和口令」。首次保存请设置并确认应用主密码。
4. 认证成功后，桌面端自动识别 Linux 架构，在登录用户的主目录下找到或创建 `~/AplaResearch/bin/`，上传匹配的服务端，校验后启动。下次连接会复用校验通过的版本。整个过程不需要手动传文件或修改 PATH。
5. 等到服务器显示「当前连接」，打开文件夹时选择这台服务器。进入「设置 → 插件管理」，核对当前内核的平台和插件列表。开启同步后，每次建立连接都会补装兼容的本机插件、升级远端旧版。新装沿用本机启用状态，升级保留远端开关。运行中的插件会跳过，下次重连再试。不会降级或移除远端插件。Agent 程序、配置、登录凭据和聊天记录都留在原机。[了解同步范围和限制](doc/external-plugins.md#连接并确认平台)。

SSH 认证和远端内核初始化成功后，应用才会加密保存凭据。私钥导入后，重连无需原始文件。支持不超过 1 MiB 的普通私钥文件，请填写实际路径，不能使用符号链接。在同一个窗口只需解锁一次，关闭窗口后重新锁定。可在连接时选择「更换凭据」或「忘记凭据」。**请妥善保管主密码，遗忘后无法恢复已存凭据。**

若卡在校验或上传，请确认 SSH 允许执行命令，远端具备 `/bin/sh` 和 GNU coreutils（包括 `sha256sum`、`stat`、`mktemp`、`mv`）。主目录及部署目录应归登录用户所有，不能是符号链接或允许其他用户写入。还要确认有可用磁盘空间，且允许在主目录运行程序。若提示缺少随包内核，重新解压完整桌面包。

### 从源码构建

在准备运行应用的电脑上安装 **Go 1.26 或更高版本**。用 `go version` 确认安装成功。首次构建需能下载 Go 模块。以下命令从源码中包含 `go.mod` 的目录执行。

**Windows** 打开 PowerShell，依次执行以下命令。第二行自动选择编译生成的目录。

~~~powershell
go run ./packaging app
& ".\dist\windows-$(go env GOARCH)\AplaResearch.exe"
~~~

**macOS** 需要 Xcode 命令行工具。尚未安装时执行 `xcode-select --install` 并等待安装完成，再执行以下命令。

~~~sh
go run ./packaging app
open dist/AplaResearch.app
~~~

### 从旧版升级

先关闭旧版窗口，再打开新版。桌面偏好和 SSH 服务器资料保存在本机，工作区、插件启用状态和插件存储保存在运行该内核的电脑上。每个账户的 SQLite 文件是主目录下的 `AplaResearch/Config/state.vscdb`。首次读取时会自动导入原有的 `desktop.json`、`workspaces.json` 和 `enabled.json`，保留原文件。之后修改旧文件不会覆盖已迁移的设置。

Windows 和 macOS 都可将 SSH 密码、私钥及口令加密存入桌面端的 `state.vscdb`。应用通过 Argon2id 从主密码派生密钥，再用 AES-256-GCM 保护数据密钥和凭据。主密码不会写入数据库。SSH 插件同步不会上传该数据库。旧版 macOS 用户可在连接时点「从旧钥匙串导入」，也可以手动输入密码后勾选加密保存。原钥匙串条目和私钥文件均保留。

## 许可

本项目采用 [MIT 许可证](LICENSE)。
