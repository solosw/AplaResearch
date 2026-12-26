# AplaResearch

## 如何下载

打开 [AplaResearch 源码仓库](https://github.com/solosw/AplaResearch)，点击 **Code → Download ZIP**。解压后，按下文的源码构建步骤生成桌面应用。

如果你已经拿到了打包好的桌面应用，**按你面前的电脑选择桌面包**。即使要连接 Linux 服务器，在 Windows 电脑上也应选择 Windows 包。

| 电脑系统 | 怎样查看处理器 | 如何选包 |
| --- | --- | --- |
| Windows | 打开「设置 → 系统 → 系统信息」，查看系统类型 | x64 选 `windows-amd64`，ARM64 选 `windows-arm64` |
| macOS | 苹果菜单 → 关于本机 | Apple 芯片选 arm64，Intel 选 amd64。两种包都叫 `AplaResearch.app` |
| Linux 桌面 | 打开终端执行 `uname -m` | `x86_64` 选 `linux-amd64`，`aarch64` 选 `linux-arm64` |

## 如何运行

### 已有桌面包

完整解压后即可使用，无需安装 Go。Windows 和 Linux 请保留整个目录，主程序旁边的 `apla-core`（Windows 为 `apla-core.exe`）负责本机工作区，`cores/` 里是连接 Linux 服务器时需要的文件。macOS 已把这些文件放在应用包内。

- **Windows** 双击解压目录中的 `AplaResearch.exe`。
- **macOS** 将 `AplaResearch.app` 拖入「应用程序」，双击打开。
- **Linux** 在图形桌面中打开终端，进入解压目录，运行 `./AplaResearch`。若解压后丢失执行权限，先运行 `chmod u+x AplaResearch apla-core`。

启动后默认连接本机。打开文件夹时选择本机，再选中要使用的目录即可。只在本机工作可以跳过 SSH 设置。

### 连接 Linux 服务器

远端支持 **Linux x86-64 和 ARM64**。准备好服务器地址、SSH 端口、登录名，以及密码或本机的私钥文件。无需预装 AplaResearch、Go 或数据库服务。

1. 打开「设置 → SSH 服务器 → ＋ 添加服务器」。在「主机」填主机名或 IPv4 地址，用户名和端口分开填，默认端口为 `22`。
2. 选择「密码」或「私钥」。使用私钥时填写电脑上的私钥文件路径。点「保存」，再点该服务器的「连接」。
3. 第一次连接时，向管理员核对屏幕上的主机指纹。确认一致后点「信任此指纹」，按提示输入密码或私钥口令并连接。指纹发生变化时应用会阻止连接，请先核实原因。
4. 认证成功后，桌面端自动识别 Linux 架构，在登录用户的主目录下找到或创建 `~/AplaResearch/bin/`，上传匹配的服务端，校验后启动。下次连接会复用校验通过的版本。整个过程不需要手动传文件或修改 PATH。
5. 等到服务器显示「当前连接」，打开文件夹时选择这台服务器。进入「设置 → 插件管理」，核对当前内核的平台和插件列表。连接时同步的是远端已安装插件的名称、版本、启用状态和侧栏入口。新服务器的外部插件列表可能为空，本机安装的插件不会自动复制过去。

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

**Linux** 需要 C 编译器和 X11、Wayland、EGL 图形开发库。以 Debian 或 Ubuntu 为例，在图形桌面的终端执行以下命令。其他发行版请先安装对应开发包。

~~~sh
sudo apt install build-essential pkg-config libx11-dev libx11-xcb-dev libxcursor-dev libxfixes-dev libxkbcommon-dev libxkbcommon-x11-dev libwayland-dev libegl-dev libgles-dev fonts-noto-cjk
go run ./packaging app
"./dist/linux-$(go env GOARCH)/AplaResearch"
~~~

### 从旧版升级

先关闭旧版窗口，再打开新版。桌面偏好和 SSH 服务器资料保存在本机，工作区、插件启用状态和插件存储保存在运行该内核的电脑上。每个账户的 SQLite 文件是主目录下的 `AplaResearch/Config/state.vscdb`。首次读取时会自动导入原有的 `desktop.json`、`workspaces.json` 和 `enabled.json`，保留原文件。之后修改旧文件不会覆盖已迁移的设置。SSH 密码和私钥口令不会写入该数据库。macOS 可以选择用系统钥匙串记住登录密码，Windows 和 Linux 上的密码仅用于本次登录。

## 许可

本项目采用 [MIT 许可证](LICENSE)。
