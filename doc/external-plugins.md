# 开发 AplaResearch 外部插件

**第一步，打开桌面应用，进入「设置 → 插件管理」，看清「当前内核」的主机和平台。** 第一次练习选「本机」。如果当前是服务器，到「设置 → SSH 服务器」找到「本机」，点「使用」或「连接」。记下类似 `darwin-arm64` 的平台名。

桌面负责显示界面，内核负责安装和运行插件。插件是一个独立程序，语言不限。下面先用 Go 写一个 `hello`，让桌面显示「你好，小林！」。已有插件包可以直接看第 4 步。想试侧栏和存储，可以直接用第 5 步的 `system`。

## 1. 准备工具和源码目录

| 运行位置 | 支持的平台名 |
| --- | --- |
| 本机 macOS | `darwin-amd64`（Intel）、`darwin-arm64`（Apple 芯片） |
| 本机 Windows | `windows-amd64`、`windows-arm64` |
| 本机 Linux | `linux-amd64`、`linux-arm64` |
| SSH 远端 | 仅 `linux-amd64`（x86_64）、`linux-arm64`（aarch64） |

- 运行预制包需要完整的桌面应用及随包内核。本文的两个 Go 示例编译后都能独立运行，安装它们的主机无需 Go。用其他语言时，也要保证内核账户能直接启动入口，并备齐它需要的运行库。
- 开发示例需要文本编辑器和 Go。按[项目要求](../go.mod)使用 Go 1.26 或更高版本。`hello` 只用标准库，不需要插件 SDK。安装前只选择可信的程序，插件有内核账户的权限，工作区目录不会限制文件访问。
- 在**本机**打开终端，进入项目根目录（有 `go.mod` 和 `packaging/` 的目录）。如果只做 `hello`，也可以选一个空的开发目录作为根目录。不要把项目放进安装目录。以下命令按系统二选一，第 1 至 3 步保留同一终端。

**macOS / Linux，使用终端里的 shell**

~~~sh
go version
mkdir -p plugins/hello && cd plugins/hello
pwd
~~~

**Windows，使用 PowerShell**

~~~powershell
go version
New-Item -ItemType Directory -Force -Path .\plugins\hello | Out-Null
Set-Location .\plugins\hello
Get-Location
~~~

应看到 Go 版本和以 `plugins/hello` 或 `plugins\hello` 结尾的路径。若找不到 `go`，先安装 Go、重新打开终端，再从根目录开始。

先分清这三处，后面安装时要选**打包输出的目录**。

| 位置 | 应有什么 | 谁来写 |
| --- | --- | --- |
| 项目中的 `plugins/<id>/` | 源码和清单，例如 `plugins/hello/main.go`、`plugins/hello/plugin.json` | 开发者。仓库的外部插件统一放在这里 |
| 可安装的包目录 | 根部有 `plugin.json`，还有清单所指的可执行文件和所需资源 | 下文用新的临时目录打包 `hello`，用 `dist/plugins/system/` 打包 `system` |
| 内核账户的 `~/AplaResearch/Plugins/<id>/` | 安装后复制到这里的包 | 内核。`~` 表示账户主目录，Windows 对应 `$HOME\AplaResearch\Plugins\<id>\` |

## 2. 写一个能问好的程序

用编辑器在刚进入的 `plugins/hello/` 新建 **`main.go`**，按 UTF-8 保存下面的完整代码。检查文件名没有多出的 `.txt`。程序从标准输入读一行请求，先告诉内核它提供 `hello`，再根据 `name` 返回问候语。每条回复独占标准输出一行。

~~~go
package main

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

func reply(line []byte) map[string]any {
	var req struct {
		JSONRPC string          `json:"jsonrpc"`
		ID      json.RawMessage `json:"id"`
		Method  string          `json:"method"`
		Params  json.RawMessage `json:"params"`
	}
	res := map[string]any{"jsonrpc": "2.0", "id": nil}
	fail := func(code int, message string) map[string]any {
		res["error"] = map[string]any{"code": code, "message": message}
		return res
	}
	if !json.Valid(line) {
		return fail(-32700, "Parse error")
	}
	if json.Unmarshal(line, &req) != nil || req.JSONRPC != "2.0" || req.ID == nil || req.Method == "" {
		return fail(-32600, "Invalid Request")
	}
	res["id"] = req.ID
	switch req.Method {
	case "plugin.initialize":
		res["result"] = map[string]any{"methods": []string{"hello"}}
	case "hello":
		var args struct {
			Name string `json:"name"`
		}
		if json.Unmarshal(req.Params, &args) != nil || strings.TrimSpace(args.Name) == "" {
			return fail(-32602, "name 必须是非空字符串")
		}
		res["result"] = map[string]string{"message": "你好，" + args.Name + "！"}
	default:
		return fail(-32601, "Method not found")
	}
	return res
}

func main() {
	in := bufio.NewScanner(os.Stdin)
	in.Buffer(nil, 1<<20)
	out := json.NewEncoder(os.Stdout)
	for in.Scan() {
		if err := out.Encode(reply(in.Bytes())); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	if err := in.Err(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
~~~

## 3. 生成清单、编译并在终端调试

仍在 **`plugins/hello/`**。下面的命令会在源码旁生成或覆盖示例的 `plugin.json`，并且每次新建一个包目录。清单里的 `id` 标识插件，`name` 显示在桌面，`entry` 指向编译出的程序，`platform` 标明适用的内核。

### macOS / Linux

~~~sh
target="$(go env GOOS)-$(go env GOARCH)"
printf '%s\n' "$target"
~~~

确认输出和第 1 步的本机内核一致。例如 Apple 芯片的原生版本应显示 `darwin-arm64`。如果不一致，请先检查终端里是否设过交叉编译用的 `GOOS` 和 `GOARCH`，以及 Go 与应用是否为同一架构。

~~~sh
printf '{"id":"hello","name":"问好","version":"1.0.0","entry":"hello","platform":"%s"}\n' "$target" > plugin.json &&
  pkg=$(mktemp -d "$PWD/hello-package.XXXXXX") &&
  go build -trimpath -o "$pkg/hello" main.go &&
  chmod +x "$pkg/hello" &&
  cp plugin.json "$pkg/" &&
  printf '%s\n' "$pkg"
~~~

记下最后打印的包目录绝对路径。接着在同一终端模拟内核，连续发送两行请求，最后一行 `JSONL` 须顶格。

~~~sh
"$pkg/hello" <<'JSONL'
{"jsonrpc":"2.0","id":1,"method":"plugin.initialize","params":{}}
{"jsonrpc":"2.0","id":2,"method":"hello","params":{"name":"小林"}}
JSONL
~~~

### Windows PowerShell

~~~powershell
$target = "$(go env GOOS)-$(go env GOARCH)"
$target
~~~

应显示与本机内核相同的 `windows-amd64` 或 `windows-arm64`。如有差异，检查 Go 架构和环境变量。下面显式使用无 BOM 的 UTF-8，避免 Windows PowerShell 把清单写成 UTF-16 或把中文请求转成问号。

~~~powershell
$utf8 = [System.Text.UTF8Encoding]::new($false)
$OutputEncoding = [Console]::OutputEncoding = $utf8
$manifest = @{ id = 'hello'; name = '问好'; version = '1.0.0'; entry = 'hello.exe'; platform = $target }
[System.IO.File]::WriteAllText((Join-Path $PWD.Path 'plugin.json'), ($manifest | ConvertTo-Json), $utf8)
$pkg = (New-Item -ItemType Directory -Path (Join-Path $PWD.Path ('hello-package.' + [guid]::NewGuid()))).FullName
go build -trimpath -o "$pkg\hello.exe" main.go
if ($LASTEXITCODE -ne 0) { throw '编译失败，请查看上面的错误' }
Copy-Item .\plugin.json -Destination $pkg -ErrorAction Stop
$pkg
~~~

记下最后打印的包目录绝对路径。继续在同一个 PowerShell 窗口发送两行请求。

~~~powershell
@(
  '{"jsonrpc":"2.0","id":1,"method":"plugin.initialize","params":{}}'
  '{"jsonrpc":"2.0","id":2,"method":"hello","params":{"name":"小林"}}'
) | & "$pkg\hello.exe"
~~~

### 两种终端的预期结果

~~~jsonl
{"id":1,"jsonrpc":"2.0","result":{"methods":["hello"]}}
{"id":2,"jsonrpc":"2.0","result":{"message":"你好，小林！"}}
~~~

看到两行后应回到命令提示符，键的顺序可以不同。若只运行了程序，它会等待输入，请使用完整的调试命令。若编译失败，先检查当前目录有 `main.go`，再按第一条报错核对代码。包目录内应只有 `plugin.json` 和 `hello`（Windows 为 `hello.exe`）。终端测试只验证程序，下一步才验证清单和安装。

## 4. 在桌面安装、启用和调用

1. 打开「设置 → 插件管理」，核对「当前内核」。点「＋ 安装插件」，在「来源」粘贴第 3 步打印的**包目录绝对路径**，或用文件夹按钮选择该目录。不要选 `main.go`、单个可执行文件或上一级目录。点「安装」。
2. 「外部插件」应出现「问好」，新装默认停用。打开卡片右侧开关，点击名称或图标进入详情，确认状态为「已启用」。若找不到，清空搜索、选「全部」，再点「重新扫描」。
3. 点「读取方法」，选 `hello`。在「请求参数」只填 `{"name":"小林"}`，点「调用方法」。在「返回结果」看到 `{"message":"你好，小林！"}` 就成功了。这里仅填写参数，桌面负责组装完整请求。
4. 改填 `{}` 再调一次，应看到 `-32602` 和「name 必须是非空字符串」。说明插件也能把参数错误传回桌面。`hello` 没有声明侧栏，工作台不会多出按钮。

修改源码后重新打包，已安装的副本不会跟着改变。打开原插件详情，点「停用」，等所有工作区中的调用结束并关闭活动流，再点「更新」，选择**新包目录**，确认后重新启用并读取方法。安装不能覆盖同 ID 插件。卸载也需要停用，只移除包，保留数据和日志。

## 5. 用仓库示例 system 体验完整流程

另开终端进入 **AplaResearch 项目根目录**。源码在 [plugins/system/main.go](../plugins/system/main.go)，清单在 [plugins/system/plugin.json](../plugins/system/plugin.json)。macOS、Linux 和 PowerShell 都可以执行同一条命令。

~~~sh
go run ./packaging example
~~~

[打包程序](../packaging/build.go)会编译六个目标，成功时可能没有输出。检查下列目录，其中每个 `bin` 子目录各有一个程序。

~~~text
dist/plugins/system/
├── plugin.json
└── bin/
    ├── darwin-amd64/system
    ├── darwin-arm64/system
    ├── linux-amd64/system
    ├── linux-arm64/system
    ├── windows-amd64/system.exe
    └── windows-arm64/system.exe
~~~

若找不到 `packaging`，确认当前目录有 `go.mod`。在根目录用 shell 执行 `(cd dist/plugins/system && pwd)`，PowerShell 执行 `(Resolve-Path .\dist\plugins\system).Path`，即可得到安装路径。按第 4 步安装或更新整个 `dist/plugins/system/`，启用「系统信息」。

- 详情页读取方法，选 `info`，以 `{}` 调用。看 `os` 和 `arch` 是否与「当前内核」相符，`go` 是编译所用的 Go 版本，`cpus` 是逻辑处理器数。
- 在工作台「打开文件夹」后，用 `{}` 调用 `hostInfo`，应看到 `workspace.path` 和 `layout`。这个方法会向宿主要两次数据，单独在终端运行时需要模拟宿主回复。
- 回到工作台，点左栏顶部「系统信息」，或展开工作区文件夹点「运行环境」，中栏应显示运行环境。下一节用同一插件验证数据存储。

## 6. 数据存储接口与重开验证

### 先在桌面试一次

准备两个不同的空文件夹 A、B，放在**同一台内核主机、同一个登录账户**下。用新目录可以避免覆盖已有的 `draft`。在工作台点「打开文件夹」，选 A。进入「设置 → 插件管理 → 系统信息」，点「读取方法」，选 **`storageDemo`**。每行只把表中的 JSON 填进「请求参数」，再点「调用方法」。切换或重开目录后，回到插件详情重新读取并选择方法。

| 操作 | 请求参数 | 预期返回结果 |
| --- | --- | --- |
| 在 A 写入一句话 | `{"scope":"workspace","key":"draft","value":"你好"}` | `{"found":true,"value":"你好"}` |
| 关闭工作区 A，再用「打开文件夹」打开同一路径，读取 | `{"scope":"workspace","key":"draft"}` | `{"found":true,"value":"你好"}` |
| 打开并切换到 B，用相同的键读取 | `{"scope":"workspace","key":"draft"}` | `{"found":false}` |
| 切回 A 再读 | `{"scope":"workspace","key":"draft"}` | `{"found":true,"value":"你好"}` |

也可以退出应用后重开同一目录再读。若 B 也有值，用 `hostInfo` 配合 `{}` 核对实际路径，确认使用了不同的新目录。若没有 `storageDemo`，请核对详情页版本是否为 `1.3.0`，检查安装的是第 5 步新打的包，旧包需停用、更新、启用后重新读取方法。

`storageDemo` 是 `system` 暴露给桌面的示例方法。传 `value` 时它先写再读，省略 `value` 时只读，所以两种操作都返回 `get` 的结果。传 `"value":null` 会真的写入空值，再读得到 `{"found":true,"value":null}`。需要在 A、B 间共享偏好时，把写入和读取的 `scope` 都改为 `global`，选一个未用过的键。

### 在自己的插件中调用存储接口

打开「设置 → 插件管理」，向下滚动到「插件存储 · 公开方法」，或在搜索框输入 `apla.storage`，可以看到四个方法的说明。

只有**已启用的 JSON-RPC 插件在处理已注册业务方法时**才能反调。反调指插件在回复桌面之前，先通过标准输出向宿主发请求，再从标准输入读回复。存储请求由内核处理。初始化、单独运行的程序和 `stream` 都无法直接使用这组接口。桌面「请求参数」框只用于调用插件提供的方法。

| 参数 | 规则 |
| --- | --- |
| `scope` | 每次必填。`global` 在该插件的各工作区间共享。`workspace` 限本次调用所属的工作区，没打开工作区会报错，先打开文件夹或明确选择 `global` |
| `key` | `get`、`set`、`delete` 必填。字符串，UTF-8 长度 1 至 256 字节，不能全为空白或包含空字符 U+0000。`keys` 只传 `scope` |
| `value` | 仅 `set` 必填。可传任意 JSON 值，包括字符串、数字、布尔值、对象、数组和 `null`。编码后的 JSON 值最多 256 KiB（262144 字节），字符串的引号也计入大小 |

下面演示一次业务调用中的五次反调。假设起初这个作用域为空。**奇数行由插件写入 stdout，偶数行由内核回到 stdin**。每发一条就读一条，核对 `id`，遇到 `error` 先处理错误。不要把整段粘到桌面或当作单向输入。

~~~jsonl
{"jsonrpc":"2.0","id":"s1","method":"apla.storage.set","params":{"scope":"workspace","key":"draft","value":"你好"}}
{"jsonrpc":"2.0","id":"s1","result":{"ok":true}}
{"jsonrpc":"2.0","id":"s2","method":"apla.storage.get","params":{"scope":"workspace","key":"draft"}}
{"jsonrpc":"2.0","id":"s2","result":{"found":true,"value":"你好"}}
{"jsonrpc":"2.0","id":"s3","method":"apla.storage.keys","params":{"scope":"workspace"}}
{"jsonrpc":"2.0","id":"s3","result":{"keys":["draft"]}}
{"jsonrpc":"2.0","id":"s4","method":"apla.storage.delete","params":{"scope":"workspace","key":"draft"}}
{"jsonrpc":"2.0","id":"s4","result":{"ok":true}}
{"jsonrpc":"2.0","id":"s5","method":"apla.storage.get","params":{"scope":"workspace","key":"draft"}}
{"jsonrpc":"2.0","id":"s5","result":{"found":false}}
~~~

`set` 会新增或覆盖，`delete` 删除不存在的键也返回 `{"ok":true}`。`keys` 返回该作用域的键名，没数据时为 `{"keys":[]}`。上述请求共占用本次业务调用的 5 次反调额度。完成后仍要用原业务请求的 `id` 返回最终结果。

内核用 SQLite 保存数据，自动绑定插件 ID 和调用时的工作区路径，参数里不要传插件 ID、路径或其他额外字段。不同插件互相隔离，同一插件的 `global` 和各个 `workspace` 也相互独立。数据写到**内核主机**的 `~/AplaResearch/Config/state.vscdb`。SSH 下属于远端登录账户，和本机分开。数据库未加密，请勿保存口令、令牌或私钥。插件只通过接口读写，不直接执行 SQL。参见[参数校验](../internal/core/storage.go)、[内核绑定](../internal/core/server.go)与[持久化实现](../internal/state/state.go)。

## 7. 为目标平台准备插件包

### 单平台包用 entry 和 platform

例如给 Linux x86-64 内核的包只需 `plugin.json` 和同级的 `hello`。清单如下。

~~~json
{"id":"hello","name":"问好","version":"1.0.0","entry":"hello","platform":"linux-amd64"}
~~~

Windows ARM64 包则要放入实际编译的 `hello.exe`，清单写成下面这样。

~~~json
{"id":"hello","name":"问好","version":"1.0.0","entry":"hello.exe","platform":"windows-arm64"}
~~~

新包请写明 `platform`，不匹配时安装就能发现。旧版单入口清单可省略该字段，内核会按自身平台选用 `entry`，不会替你转换二进制。

### 多平台包用 entries

同一个包可以包含多个平台的程序，每个键对应一份编译产物。下面的 `hello` 覆盖全部六种平台。按需保留实际提供的目标即可，不能同时再写 `entry` 或 `platform`。

~~~json
{
  "id": "hello",
  "name": "问好",
  "version": "1.0.0",
  "entries": {
    "darwin-amd64": "bin/darwin-amd64/hello",
    "darwin-arm64": "bin/darwin-arm64/hello",
    "linux-amd64": "bin/linux-amd64/hello",
    "linux-arm64": "bin/linux-arm64/hello",
    "windows-amd64": "bin/windows-amd64/hello.exe",
    "windows-arm64": "bin/windows-arm64/hello.exe"
  }
}
~~~

在包根目录保存 `plugin.json`，按清单创建子目录，在 `plugins/hello/` 用对应的 `GOOS`、`GOARCH` 编译 `main.go` 到各自路径。内核检查所有声明的路径格式，按自身平台选择入口。少了当前平台就无法安装。要直接试一个完整的多平台包，用第 5 步的 `system`。

### 清单与文件要求

| 字段 | 要求 |
| --- | --- |
| `id` | 必填，匹配 `^[a-zA-Z0-9][a-zA-Z0-9._-]*$`。不能以点结尾或使用 Windows 保留设备名（如 `CON`、`NUL`）。更新时 ID 必须完全一致 |
| `name` | 必填，去除首尾空白后不能为空 |
| `entry` 或 `entries` | 二选一。单入口填非空路径，多入口填非空的平台到路径的映射。平台名见第 1 步 |
| `platform` | 单入口包建议填写目标平台，如 `linux-arm64`。多入口包通过 `entries` 的键声明平台，不能再填这个字段 |
| `version`、`description` | 可选字符串，供桌面展示。更新不比较版本号 |
| `protocol` | 省略或空字符串默认 `jsonrpc`，也可明确填 `jsonrpc` 或 `stream` |
| `sidebar` | 可选，仅限 `jsonrpc`。至少提供一个按钮或设置 `folders: true` |

- 系统保留 `apla.layout`、`apla.settings`、`apla.plugins`、`apla.workspace`、`apla.connection`、`apla.notification` 和 `apla.storage` 七个 ID，校验不区分大小写。
- 入口必须是包内普通文件。路径相对于 `plugin.json`，所有平台都用 `/`。不要用绝对路径、反斜杠、冒号、空路径段、`.` 或 `..`。Windows 入口必须以 `.exe` 结尾，文件名应符合 Windows 规则。macOS 和 Linux 的入口要有执行权限，例如在包目录运行 `chmod +x bin/linux-arm64/hello`。
- 安装会复制整个目录，拒绝符号链接和特殊文件。包目录与内核 `Plugins` 目录不能相同或互相包含。方法在初始化时注册。可查阅[清单校验](../internal/store/store.go)和[入口选择与安装](../internal/store/packages.go)。

## 8. 通过 SSH 部署到远端 Linux

### 连接并确认平台

1. 在桌面「设置 → SSH 服务器」点「＋ 添加服务器」，填主机、端口、用户并选择认证方式，保存后点「连接」。首次连接先和管理员核对主机指纹，确认一致后再信任。
2. 桌面检测远端系统与架构，校验并按需上传随包的 `apla-core` 到远端账户的 `~/AplaResearch/bin/`，启动内核后同步**这台机器已安装的插件信息**。远端无需事先安装内核。看到「已同步 0 个远端插件的信息」也可能是正常的，表示该账户还没有可列出的插件。
3. 进入「插件管理」核对「当前内核」中的主机和平台。各台主机独立安装、启用、保存数据。连接不会自动复制本机的插件二进制，也不会沿用本机的启用状态。

例如，Apple 芯片 Mac 本机使用 `darwin-arm64`。连接 Linux x86-64 时要用 **`linux-amd64`**，连接 Linux ARM 服务器时要用 **`linux-arm64`**。已有包含对应入口的 `system` 多平台包可直接进入下面的安装步骤。

### 在桌面电脑上为 Linux 构建 hello

进入源码目录 `plugins/hello/`，选择对应终端的命令。下例面向 `linux-amd64`，目标是 `linux-arm64` 时把第一行的 `amd64` 改成 `arm64`。命令会单独生成远端清单，保留本机包。

**macOS 或 Linux 终端**

~~~sh
arch=amd64
remote_pkg=$(mktemp -d "$PWD/hello-linux.XXXXXX") &&
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -o "$remote_pkg/hello" main.go &&
  chmod +x "$remote_pkg/hello" &&
  printf '{"id":"hello","name":"问好","version":"1.0.0","entry":"hello","platform":"linux-%s"}\n' "$arch" > "$remote_pkg/plugin.json" &&
  printf '%s\n' "$remote_pkg"
~~~

**Windows PowerShell**

~~~powershell
$arch = 'amd64'
$remotePkg = (New-Item -ItemType Directory -Path (Join-Path $PWD.Path ('hello-linux.' + [guid]::NewGuid()))).FullName
$oldOS, $oldArch, $oldCgo = $env:GOOS, $env:GOARCH, $env:CGO_ENABLED
try {
    $env:GOOS = 'linux'
    $env:GOARCH = $arch
    $env:CGO_ENABLED = '0'
    go build -trimpath -o "$remotePkg\hello" main.go
    if ($LASTEXITCODE -ne 0) { throw '编译失败，请查看上面的错误' }
} finally {
    $env:GOOS, $env:GOARCH, $env:CGO_ENABLED = $oldOS, $oldArch, $oldCgo
}
$manifest = @{ id = 'hello'; name = '问好'; version = '1.0.0'; entry = 'hello'; platform = "linux-$arch" }
[System.IO.File]::WriteAllText((Join-Path $remotePkg 'plugin.json'), ($manifest | ConvertTo-Json), [System.Text.UTF8Encoding]::new($false))
$remotePkg
~~~

记下最后的目录路径。包里应有 `plugin.json` 和 Linux 版 `hello`。即使在 Windows 上编译，给 Linux 用的文件也叫 `hello`。下一步到服务器上验证。

### 选择一种安装来源

**方式一，远端目录。** 用你平时的文件传输工具把整个包目录传到服务器。例如把包里的两个文件放入远端登录账户的 `~/hello-package/`，确保没有多套一层目录。在**远端 Linux 终端**执行以下命令。

~~~sh
cd ~/hello-package && chmod +x hello && ls -l plugin.json hello && pwd
~~~

应看到两个文件，`hello` 的权限有 `x`，末行是服务器上的绝对路径。在桌面确认当前内核仍是这台服务器，点「＋ 安装插件」，「来源」填这个**远端路径**或 `~/hello-package`，也可以浏览远端文件夹点「选择此目录」。若上传的是 `system`，选含 `plugin.json` 和 `bin/` 的目录，检查对应的 `bin/linux-amd64/system` 或 `bin/linux-arm64/system` 有执行权限。

**方式二，Git。** 确认远端内核的 `PATH` 能找到 `git`，服务器可匿名访问目标仓库。在「来源」粘贴该仓库实际的 HTTPS 克隆地址。内核会取默认分支最新提交，根目录须直接包含 `plugin.json`、已编译的入口和资源。Unix 入口要把执行位提交到 Git。内核不会编译源码，也不能指定仓库中的子目录。

Git 地址不能含用户信息、查询或片段，不支持 SSH 地址、交互认证或 HTTP 重定向。拒绝子模块、符号链接和特殊文件。展开后目录及文件总计最多 4096 项，文件总大小最多 256 MiB。参见[仓库读取](../internal/repository/fetch.go)和[导出限制](../internal/repository/export.go)。

**确认成功。** 点「安装」，在远端插件列表启用插件，按第 4 步调用 `hello`。若用 `system`，以 `{}` 调用 `info`，应返回 `"os":"linux"` 及目标 `arch`。再在远端打开文件夹，调用 `hostInfo`，核对 `workspace.path` 是远端目录。若连接阶段就失败，先检查桌面包中是否带有两种 Linux 内核、远端主目录的归属和写入权限、磁盘空间以及 `/bin/sh`、`uname`、`stat`、`sha256sum` 等命令。详见 [SSH 自动部署](../internal/transport/ssh_deploy.go)。

## JSON-RPC 请求与错误

每次「读取方法」或「调用方法」都会启动一个新进程。用 UTF-8 编码，每行一条 JSON-RPC 2.0 消息，每行小于 1 MiB。从标准输入（stdin）读请求，向标准输出（stdout）写单行 JSON 并立即刷新。日志只写标准错误（stderr），否则内核会把日志当成回复解析。

1. 内核发送 `plugin.initialize`，参数为 `{}`。返回 `{"methods":["hello"]}` 作为 `result`。`methods` 必须是字符串数组，可返回空数组，不能为 `null` 或含空方法名。只读取方法时，内核随后关闭 stdin。
2. 执行调用时，内核会在同一进程中再请求一个已注册方法。控制台接受 JSON 对象或数组，具体结构由插件约定。处理期间可以反调宿主。
3. 用原请求的 `id` 回复，保留其值和类型。响应只含 `result`、`error` 之一，省略 `method` 和 `params`。收到 stdin EOF 后正常退出。

`error` 需包含整数 `code` 和字符串 `message`。例如 `hello` 收到空参数时返回以下内容。

~~~json
{"jsonrpc":"2.0","id":2,"error":{"code":-32602,"message":"name 必须是非空字符串"}}
~~~

常用错误码有 `-32700`（JSON 解析失败）、`-32600`（请求无效）、`-32601`（找不到方法）、`-32602`（参数无效）。`system` 用 `-32000` 报告宿主调用失败。内核默认给整个 RPC 进程 **10 秒**，包含初始化、反调和退出。桌面与内核的普通请求读写时限为 **15 秒**。详见[内核 RPC 实现](../internal/rpc/call.go)。

## 反调宿主

只有已启用的 JSON-RPC 插件在处理注册方法时能反调宿主。初始化阶段和 `stream` 均不支持。每次外层调用最多反调 **16 次**，桌面方法和第 6 步的存储方法合并计数。

插件向 stdout 发一行请求，用自己的字符串或数字 `id`。从 stdin 读取同 ID 的响应，核对 `result` 或 `error`，最后再用外层请求的 ID 返回结果。下面展示 `system` 插件处理 `hostInfo` 时的完整对话。奇数行是插件接收的消息，偶数行是插件发出的消息，路径和布局仅为示例。

~~~jsonl
{"jsonrpc":"2.0","id":1,"method":"plugin.initialize","params":{}}
{"jsonrpc":"2.0","id":1,"result":{"methods":["info","sidebar.items","sidebar.activate","hostInfo","storageDemo"]}}
{"jsonrpc":"2.0","id":2,"method":"hostInfo","params":{}}
{"jsonrpc":"2.0","id":"ws-1","method":"apla.workspace.current","params":{}}
{"jsonrpc":"2.0","id":"ws-1","result":{"path":"/work/project"}}
{"jsonrpc":"2.0","id":"layout-1","method":"apla.layout.get","params":{}}
{"jsonrpc":"2.0","id":"layout-1","result":{"leftVisible":true,"centerVisible":true,"rightVisible":true,"leftWidth":240,"rightWidth":300,"pairRatio":0.5}}
{"jsonrpc":"2.0","id":2,"result":{"workspace":{"path":"/work/project"},"layout":{"leftVisible":true,"centerVisible":true,"rightVisible":true,"leftWidth":240,"rightWidth":300,"pairRatio":0.5}}}
~~~

除第 6 步的四个存储方法外，「插件管理 → 系统内置 · 公开方法」还列出以下六个由桌面处理的接口。前五个方法无参数，用 `{}` 即可。切换工作区后，`apla.workspace.current` 仍返回发起调用时的目录。连接状态和外部插件列表来自原连接，布局和设置来自本机桌面。详见[桌面方法实现](../pages/host.go)。

| 方法 | `params` | `result` 示例 |
| --- | --- | --- |
| `apla.workspace.current` | `{}` | `{"path":"/work/project"}`，无目录时为 `{"path":""}` |
| `apla.layout.get` | `{}` | `{"leftVisible":true,"centerVisible":true,"rightVisible":true,"leftWidth":240,"rightWidth":300,"pairRatio":0.5}` |
| `apla.settings.get` | `{}` | `{"mute":false,"startOnDesktop":false}` |
| `apla.plugins.list` | `{}` | `{"plugins":[{"id":"apla.workspace","name":"工作区","version":"","enabled":true,"methods":["apla.workspace.current"]},{"id":"hello","name":"问好","version":"1.0.0","enabled":true}]}`（节选） |
| `apla.connection.status` | `{}` | `{"connected":true,"remote":true}`，`remote` 表示使用 SSH 内核 |
| `apla.notification.show` | `{"message":"处理完成"}` | `{"ok":true}` |

- 布局宽度以 dp 为单位，`pairRatio` 表示隐藏中栏时左栏所占的比例。宽度和比例为零时使用默认值。
- 系统插件的 `version` 为空字符串，`enabled` 为 `true`，`methods` 给出完整公开方法名。外部插件条目省略 `methods`。
- 通知只接受一个 `message` 字段，长度 1–500 个字符，不能全为空白，参数编码后不超过 8192 字节。通知中心会标明来源插件 ID。

## 侧栏按钮与文件夹子项

在 `plugin.json` 顶层加入 `sidebar`。这是 [system 清单](../plugins/system/plugin.json)中对应的部分，可以只提供按钮、只提供文件夹子项或同时提供两者。

~~~json
{
  "sidebar": {
    "buttons": [{"id":"info","title":"系统信息"}],
    "folders": true
  }
}
~~~

启用插件后才显示入口。插件在 `methods` 中注册 `sidebar.activate`，启用 `folders` 时还要注册 `sidebar.items`。

每个插件最多有 16 个顶部按钮。按钮 `id` 在插件内唯一，匹配 `^[a-zA-Z0-9][a-zA-Z0-9._-]*$`，最多 64 字节。`title` 去除首尾空白后为 1–64 个字符，不能含控制字符、U+2028 或 U+2029。

| 操作 | 方法 | `params` | `result` 示例（文本节选） |
| --- | --- | --- | --- |
| 展开文件夹 | `sidebar.items` | `{"folder":"/work/project"}` | `{"items":[{"id":"environment","title":"运行环境"}]}` |
| 点击顶部按钮 | `sidebar.activate` | `{"kind":"button","id":"info","folder":""}` | `{"title":"系统信息","text":"系统  linux"}` |
| 点击子项 | `sidebar.activate` | `{"kind":"item","id":"environment","folder":"/work/project"}` | `{"title":"运行环境","text":"系统  linux\n工作区  /work/project"}` |

顶部按钮的 `folder` 为当前工作区绝对路径，无目录时为空字符串。子项按请求中的 `folder` 定位所属文件夹，即使该目录尚未获得焦点。同一插件在同一文件夹下的子项 ID 应唯一。桌面跳过 ID 或标题为空白的子项和重复 ID，无子项时返回 `{"items":[]}`。

[桌面侧栏](../pages/sidebar_events.go)按需查询并缓存子项。同一工作区同时只执行一个 `sidebar.activate`，运行中重复点击不会重发。「返回工作区」只隐藏内容，再点原入口会恢复显示。执行完后可点「工作区」标题旁的刷新按钮，清除当前工作区的结果并重新查询子项。

## 双向字节流

**流由 Go 宿主发起，普通插件控制台不能直接调用流。** 只有宿主已有配套调用方时，才适合选择 `stream` 做长连接或自定义二进制通信。插件管理支持安装和启停，流插件不注册方法或侧栏。

~~~json
{"id":"reader","name":"数据读取器","entry":"reader","platform":"linux-amd64","protocol":"stream"}
~~~

每次打开流都会启动独立进程。插件直接读取 stdin、写 stdout，双方约定消息边界、编码和超时。字节流支持零字节、换行和非 UTF-8 数据，不提供数据报边界或半关闭。诊断仍写 stderr。插件无需处理桌面与内核之间的握手或 Yamux 帧。

以下仅展示[宿主 Go 页面](../pages/desktop.go)如何发起调用。`Desktop.OpenStream` 不属于插件可反调的公开方法。

~~~go
conn, err := desktop.OpenStream(ctx, "reader")
if err != nil {
    return err
}
defer conn.Close()
// conn 实现 net.Conn。Write 发往插件 stdin，Read 接收插件 stdout。
~~~

握手成功后会清除握手时限。调用方自行设置读写时限，并在整个流使用期间保持 `ctx` 有效。取消或到期、关闭连接或内核退出都会结束流。

## 工作区、并发与日志

RPC 和流绑定提交时的内核和工作区。插件进程不继承宿主环境变量。用 `os.LookupEnv("APLA_WORKSPACE")` 读取本次调用的绝对路径，未选目录时该变量未设置。不要依赖 `HOME` 或 `PATH`。切换目录或主机不改变已有任务的路径。指定目录已关闭或不可用时，内核会拒绝新请求。

以下路径相对于**内核账户**的 `~/AplaResearch/`。

| 路径 | 用途 |
| --- | --- |
| `Plugins/<id>/` | 安装后的清单、入口和资源。可用 `os.Executable()` 定位入口旁的资源 |
| `Data/<id>/` | 插件进程的当前工作目录，使用相对路径读写的数据落在这里 |
| `Logs/<id>.log` | 追加记录 stderr。排查失败时查看此文件，避免写入敏感信息 |
| `Config/state.vscdb` | 内核维护的启用状态、工作区记录和插件的键值数据 |

同一插件可能在多个工作区并发运行，进程各自独立，却共享数据目录和日志。按工作区区分缓存，对共享写入加锁。关闭一个工作区只中断该工作区的任务。断开或成功重连会结束原连接上的所有调用和流。重启可恢复目录，无法恢复运行中的进程。

## 常见问题

先核对「当前内核」，再在**这台机器**查看日志。以 `hello` 为例，在 macOS / Linux 终端执行 `tail -n 40 ~/AplaResearch/Logs/hello.log`，Windows PowerShell 执行 `Get-Content "$HOME\AplaResearch\Logs\hello.log" -Tail 40`。插件运行正常且未向 stderr 写内容时，日志可以为空。若连安装都未成功，优先看桌面提示。

| 现象 | 优先检查 |
| --- | --- |
| 安装失败或入口无法启动 | 选择的目录根部是否有 `plugin.json`，`entry` 或 `entries` 选中的文件路径、执行位和目标架构是否匹配 |
| 连接后找不到本机插件 | 在远端单独安装、启用。确认主机和登录用户，点「重新扫描」 |
| 存储失败或读不到上次的值 | 检查 `scope`、`key`、值大小、当前插件与主机。用 `hostInfo` 核对工作区，区分 `found:false` 和 `value:null` |
| 读取方法失败、EOF 或超时 | 查看内核主机日志。确认 stdout 只有单行协议消息，响应后及时刷新，收到 EOF 后退出 |
| 方法未注册或侧栏没有更新 | 检查 `methods` 拼写，确认新包已更新并启用，再读取方法或刷新侧栏 |
| 反调失败或一直等待 | 检查调用阶段、方法名、回包 ID 和 16 次上限。直接运行 `hostInfo` 时需提供两条宿主响应 |
| 提示插件仍在运行 | 检查其他工作区或窗口是否仍有调用或流占用同一安装包 |
