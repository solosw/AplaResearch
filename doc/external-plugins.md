# 安装、更新和开发 AplaResearch 外部插件

| 想做什么 | 从这里开始 |
| --- | --- |
| 安装、升级或移除插件 | [第一次安装插件](#第一次安装插件)、[选择安装来源](#选择安装来源)、[检查更新和卸载](#检查更新和卸载) |
| 准备插件、桌面和服务端安装包 | [本地打包](#5-从源码打包仓库插件)和[GitHub Actions 自动发布](#用-github-actions-打包和发布) |
| 更换工作台颜色，或自己做一套配色 | [导入 VS Code 颜色主题](#导入-vs-code-颜色主题)、[自定义颜色](#自定义颜色)或[安装原生主题](#安装原生主题) |
| 给工作目录添加操作，管理可展开的子项 | [目录操作与多级子项](#目录操作与多级子项) |
| 浏览、搜索和编辑本机或 SSH 工作区的文件 | [第一次使用文件插件](#第一次使用文件插件) |
| 试用带 Vue 页面的插件 | [让文件编辑器和 AI 对话并排显示](#让文件编辑器和-ai-对话并排显示) |
| 第一次写能运行的插件 | 从[最小 Go 问好示例](#开发和安装需要哪些文件)开始，编译后在桌面调用 |
| 获取桌面信息、发送通知、存取数据，或添加标签页和控件 | [反调宿主](#反调宿主)和[界面注册指南](internal-plugins.md) |

## 第一次安装插件

先[下载并启动桌面应用](../README.md#如何下载)。**桌面**是你操作的窗口，**内核**负责安装和运行插件。启动时默认用本机内核。要在服务器上编辑文件或运行 Agent，请先[连接 SSH](../README.md#连接-linux-服务器)，打开远端工作目录。插件以内核账户的权限运行，请只安装可信的包。

1. 进入「设置 → 插件管理」，看顶部「当前内核」的主机、系统和架构。列表只显示这台主机当前账户已安装的外部插件，第一次打开可能为空。
2. 点「＋ 安装插件 → 官方插件」。选「文件」（`files`）或「AI 对话」（`acp`），核对 ID 和版本，点「安装」。一次装一个。
3. **已有本地 ZIP 时**，直接将 `files.zip`、`acp.zip`、`gitforge.zip`、`terminal.zip` 或 `ports.zip` 中的一个拖到「插件管理」页面，无需解压。检查预览中的名称、ID、版本和目标内核，确认无误后点「安装」。没有现成包可[自己打包](#5-从源码打包仓库插件)或[下载手动构建产物](#用-github-actions-打包和发布)。
4. 手动新装默认停用。打开卡片右侧的开关，也可点卡片进入详情，在右上角启用。打开工作区文件夹，查看自动出现的[文件树](#第一次使用文件插件)或点击左侧的[AI 对话](../plugins/acp/README.md#第一次使用)。找不到卡片时清空搜索、切到「全部」，再点「重新扫描」。

### 配置和使用插件

点击插件卡片，详情默认显示「设置」。打开工作区后，可在「AI 对话」中新建或编辑 Agent，在「文件」中设置自动折行和行号。主题插件提供预览和应用按钮。切换到「使用指南」可以查看插件作者提供的步骤，停用时也能阅读。JSON-RPC 的「读取方法」和「调用方法」放在「高级」中。

插件作者可在 `plugin.json` 中填写 `usage` 和 `usageEn`，分别提供中文和英文纯文本指南，每种最多 4096 字节。用换行分隔步骤，桌面自动编号。只提供一种语言时两种界面都显示该版本。需要自定义交互时，参见[提供插件设置页](internal-plugins.md#提供插件设置页)。

### 选择安装来源

安装和更新弹窗只提供「官方插件」和「远程 ZIP」。本地插件 ZIP 直接拖到「插件管理」页面，待预览显示后确认安装或更新。**桌面读取或下载 ZIP，再上传给当前内核解压和校验**。连接 SSH 时无需手动复制 ZIP，服务器也无需访问下载站点。从 Windows 桌面传给 Linux 的插件仍须包含匹配远端架构的 Linux 入口。

| 弹窗选项 | 怎样选择 | 谁读取文件 |
| --- | --- | --- |
| 官方插件 | 选择列表中的插件，可点「刷新」或「重试」重新加载 | 桌面读取官方索引并下载 `<id>.zip` |
| 远程 ZIP | 粘贴无需登录的 HTTPS 文件直链，例如 Release 的 Assets 中某个插件 ZIP 的下载链接。不要粘贴发布页、用户名、密码、令牌或 `#` 片段。跳转也须使用 HTTPS | 桌面下载 |

官方源默认指向 [solosw/AplaResearch 的最新 Release](https://github.com/solosw/AplaResearch/releases/latest)，列表地址为 [plugins.json](https://github.com/solosw/AplaResearch/releases/latest/download/plugins.json)。桌面根据索引校验官方 ZIP 的 SHA-256，内核再核对清单 ID 和版本。若校验失败，刷新列表后重新选择，仍失败请停止安装并核实发布文件。填写远程 ZIP 链接或拖入本地 ZIP 时没有这项官方索引校验，请自行对照发布者提供的摘要。

### ZIP 包要求

- 每个 ZIP 只装一个插件。`plugin.json` 必须唯一，放在压缩包根部或唯一一层外目录内。若是 `files/plugin.json`，其余文件也必须都在 `files/` 内。不要选源码 ZIP、桌面包、服务端包或包含多个 ZIP 的 Actions 下载包。
- 清单必须有有效版本。原生主题至少需要清单。若声明了图标，请一并放入对应的 PNG。可执行插件还要带[匹配内核的原生入口](#清单与文件要求)和运行资源。在 Windows 上创建的 ZIP 可能丢失执行权限。macOS 和 Linux 内核校验原生格式与架构后，会给当前平台的入口补上执行权限。安装不会编译源码。
- [上传](../internal/link/archive.go)要求 ZIP 非空且不超过 128 MiB。[解压](../internal/store/archive.go)限制为最多 4096 个条目、解压总量 512 MiB、清单 1 MiB。不能加密，不能含符号链接、特殊文件、越界路径或仅大小写不同的重复路径。

### 声明插件依赖

仓库中现有的插件均可独立安装。文件跳转等可选协作、端口映射的两端版本要求以及外部程序要求见[插件依赖与安装选择](../plugins/README.md)。

如果你的插件必须同时使用文件和终端插件，在 `plugin.json` 顶层加入 `"dependencies": ["files", "terminal"]`。这里只填写必需的插件 ID，大小写与目标清单一致。没有依赖时省略此字段或写空数组。当前按 ID 解析，不支持版本范围、下载链接和可选依赖。声明依赖不会授予访问其他插件数据的权限。

- 发布时运行 `make plugins`。每个依赖都要在同一批次中有清单、完整的平台入口和独立的 ZIP。缺少目标、ID 重复、自引用和循环依赖都会使打包失败。将生成的 `plugins.json` 和全部 ZIP 一起发布到最新 Release。
- 从官方列表、HTTPS 直链或本地 ZIP 安装带依赖的插件时，桌面会核对官方索引，包括已安装依赖的 ID。需要联网读取索引。已有依赖按实际安装版本继续解析，不自动换版。缺少的依赖只从官方列表下载，共享依赖只装一次。桌面在上传前校验下载包的 SHA-256、ID、版本、依赖清单和目标入口。
- 缺少下载项或下载校验失败时，本次安装不会写入插件。内核按包逐个安装。若上传中断或内核拒绝后续安装，已装成功的依赖会保留，重试时可复用。
- 在插件详情查看依赖和使用它的插件。启用时确认后一起启用所需的依赖。停用主插件不会自动停用依赖。停用依赖前，先停用使用它的插件。卸载依赖前，先卸载使用它的所有插件，包括已停用的插件。
- 点击启用时，桌面保存主插件及全部直接和间接依赖的 ID、版本和启用状态。新版桌面通过 `enable.confirmed` 发送这份列表。内核在写入前重新核对，其他窗口的更新或开关变化会使旧确认失效。请重新扫描、核对后再启用。旧内核无法处理新请求，需同步升级。新版内核只允许旧式无确认请求启用没有依赖的插件。
- 已启用的插件若因依赖缺失或损坏无法运行，管理页显示「依赖异常 · 停用」。可恢复依赖，或先点该按钮清除启用状态，再卸载插件。若它还被其他插件使用，先处理依赖它的插件。
- 更新已启用的插件时，如果新版本需要额外启用依赖，可先停用主插件再更新，或先安装并启用相应依赖。通过 SSH 手动安装时桌面把 ZIP 发给当前内核。连接时自动同步只按依赖顺序复制已有本机插件，保留远端开关，依赖失败会跳过相关插件。旧内核需升级后才能安装有依赖的包。

### 检查更新和卸载

1. 在「插件管理」列表点「检查更新」。桌面按 ID 比较已装版本和官方索引，有新版时卡片显示「已装版本 → 官方版本」。检查不会自动替换插件。「重新扫描」只刷新当前内核的安装情况。
2. 官方检查只查询官方索引。即使从其他来源安装，同 ID 也可能显示官方新版。要继续用原作者的包，可在更新弹窗填写新版 ZIP 的 HTTPS 直链，或将新版 ZIP 直接拖到插件管理页，核对预览后确认更新。
3. 保存工作，结束相关调用、活动流、后台任务和独立窗口，在插件详情直接点「更新」。插件可以保持启用。若已查到同 ID 的官方新版，弹窗会优先选中它。核对来源、ID 和版本，再点「更新」。更新成功后保留原来的启用状态。相同版本不能覆盖，不能降级，详见[版本比较规则](#按版本安装和更新)。
4. 要移除插件，先停用，点「卸载」，核对内核和插件 ID 后再点「卸载」确认。只移除当前内核账户的 `~/AplaResearch/Plugins/<id>/`，保留[插件数据、存储和日志](#工作区并发与日志)。其他主机的安装不受影响。

## 安装和制作工作台主题

在设置里搜索「字体」，可调整界面字体、字号和字体风格。本地和 SSH 工作区的内嵌 AI 对话、Agent 设置、终端和 Markdown 预览会随当前窗口更新。选择普通字体时，代码块和终端仍使用等宽字体。选择 Go Mono、Menlo 或 Consolas 时，它们会使用所选字体。

### 导入 VS Code 颜色主题

以下步骤适用于有「外观 → 导入主题」入口的桌面版本。如果设置里只有「工作台主题」，可先[试用原生主题](#安装原生主题)。

1. 打开「设置 → 外观 → 导入主题」，点「浏览」。选含 `package.json` 的本机主题目录并点「选择此目录」，或选中该清单、本机 `.vsix` 或独立主题文件（`.json`、`.jsonc`），点「选择文件」。
2. 回到导入页，点「导入」。搜索导入的主题名称，点击预览。点「应用」保留配色，点「取消」回到预览前的配色。
3. 想换回内置配色，在「外观」点「恢复默认」预览默认主题和清空后的自定义颜色，再点「应用」。点「移除包」并确认会立即移除整包配色，保留本机源文件。

也可以跳过「浏览」，填入公开主题仓库的 HTTPS Git 克隆地址，再点「导入」。本机需安装 Git。仅支持可匿名访问、默认分支根目录含主题 `package.json` 的仓库，不支持指定子目录。

即使在 SSH 工作区，浏览和导入也在本机完成。解析后的主题包和桌面偏好保存在本机 SQLite 数据库 `~/AplaResearch/Config/state.vscdb`。修改源文件后重新导入即可替换同 ID 的整包配色，无需升版。包 ID 取小写的 `publisher.name`（省略 `publisher` 时取 `name`），独立文件的 ID 由绝对路径生成。

### 自定义颜色

在「外观 → 自定义颜色」中直接编辑 JSONC 对象。若从 VS Code 设置复制，只取 `workbench.colorCustomizations` 里面的键值，去掉外层字段，也不要包一层 `colors`。

~~~jsonc
{
  // 主按钮的底色和文字
  "button.background": "#17599C",
  "button.foreground": "#FFF",
}
~~~

有效的修改会实时预览。点「应用」后，覆盖项对本机所有工作区和主题生效。切换主题后按钮颜色没变时，删除相应键或将值设为 `null`。要清空全部覆盖，填入 `{}` 并应用。

### 制作 VS Code 颜色主题包

先新建 `my-coast/themes/coast.json`，按 UTF-8 保存下面的内容。可先单独导入这个文件试色。

~~~json
{
  "name": "海岸",
  "type": "light",
  "colors": {
    "editor.background": "#FBFCFD",
    "editor.foreground": "#183348",
    "sideBar.background": "#EBF3F6",
    "sideBar.foreground": "#28485B"
  }
}
~~~

接着创建 `my-coast/package.json`，列出要分发的配色。把整个 `my-coast/` 目录交给对方导入即可。

~~~json
{
  "name": "my-coast",
  "publisher": "example",
  "version": "1.0.0",
  "engines": { "vscode": "^1.75.0" },
  "contributes": {
    "themes": [
      { "id": "coast", "label": "海岸", "uiTheme": "vs", "path": "./themes/coast.json" }
    ]
  }
}
~~~

- `contributes.themes` 每项对应一套配色。`id` 在包内保持唯一，`label` 是显示名，`path` 相对包根目录。`uiTheme` 优先于主题文件的 `type`，可用 `vs`（浅色）、`vs-dark`（深色）、`hc-black` 或 `hc-light`（深色或浅色高对比度）。打包为 VSIX 时，确认包内有 `extension/package.json` 和 `extension/themes/coast.json`。
- 多套配色可共用基础文件。可以用 `"include": "./base.json"` 引入同目录的公共颜色，再用各自的 `colors` 覆盖，值为 `null` 时移除继承项。`include` 相对当前文件，不能越出包根目录（独立文件以所在目录为界），不能循环，含自身最多 16 层。
- 主题文件和自定义颜色都支持 JSONC 注释、尾逗号和 `#RGB`、`#RGBA`、`#RRGGBB`、`#RRGGBBAA` 色值，透明度写在末尾。

| 工作台区域 | 常用颜色键 |
| --- | --- |
| 中间内容区 | `editor.background`、`editor.foreground` |
| 侧栏和选中行 | `sideBar.background`、`sideBar.foreground`、`tree.indentGuidesStroke`、`list.activeSelectionBackground`、`list.activeSelectionForeground` |
| 主按钮和输入框 | `button.background`、`button.foreground`、`input.background`、`input.foreground`、`focusBorder` |
| 活动标签、面板和状态栏 | `tab.activeBackground`、`panel.background`、`statusBar.background` |

工作台只使用对应控件支持的颜色键。[Vue 页面也能跟随配色](internal-plugins.md#让-vue-页面跟随主题)。导入器只读取主题数据，不执行扩展脚本，不应用 `tokenColors` 或 `semanticTokenColors` 语法高亮规则。

只从可信来源导入。[导入器](../internal/vstheme/)拒绝越界路径、符号链接和特殊文件。每包最多 64 套配色，每套合并后须有 1 至 4096 个颜色键。单个 JSON/JSONC 文件最多 2 MiB，累计读取最多 32 MiB。VSIX 最多 32 MiB，展开后最多 128 MiB、4096 项。

### 安装原生主题

原生主题的 ZIP 只需包含一份 `plugin.json`。可以先按[下方海蓝示例](#自己改一种颜色)打包。

1. 打开「设置 → 插件管理」，确认「当前内核」显示「本机」。
2. 把主题 ZIP 拖到「插件管理」页面，核对预览中的 ID 和版本，点「安装」。
3. 打开主题右侧的开关，点名称进入详情，再点「应用主题」。也可以启用后在「外观」选择并应用。
4. 看左侧目录列表、选中行、设置页和按钮是否一起换色。在插件详情点「恢复默认主题」即可恢复，无需卸载。

主题列表也包含所有已连接主机上已启用的原生主题。桌面在本机记住你选的来源主机和插件 ID，切换工作目录不影响配色。停用主题、卸载或断开提供主题的主机后，会暂时使用默认配色。只要没有改选其他主题，原来的主题再次可用时就会恢复。希望离线也能用时，请在本机安装并选择本机的主题。

### 自己改一种颜色

在仓库外新建 `ocean/`，在里面用 UTF-8 保存下方的 `plugin.json`。在 `ocean/` 内执行 `zip ../ocean.zip plugin.json`，Windows PowerShell 可执行 `Compress-Archive -LiteralPath .\plugin.json -DestinationPath ..\ocean.zip`。按上面的步骤拖入 `ocean.zip` 并选择「海蓝」。这个例子只改强调色和强调色上的文字，其余颜色沿用内置默认值。

~~~json
{
  "id": "ocean",
  "name": "海蓝",
  "version": "1.0.0",
  "protocol": "theme",
  "colors": {
    "accent": "#17599C",
    "onAccent": "#FFFFFF"
  }
}
~~~

同一份主题可直接安装到 Windows、macOS 或 Linux。无需编译，也不启动插件进程。清单只需要 `id`、`name`、`version`、`protocol` 和 `colors`，可选填 `description` 和[图标路径 `icon`](#清单与文件要求)。声明了图标时，ZIP 中还要包含相应的 PNG。不要写 `entry`、`entries`、`platform` 或 `sidebar`。

`colors` 至少写一项。只能用下表中的键，区分大小写。值是带 `#` 和六位十六进制数字的字符串，例如 `"#2C4351"`。缩写、透明度和颜色名称均无效。

| 键 | 用途 |
| --- | --- |
| `background` | 窗口底色 |
| `surface` | 内容区、弹窗和输入框底色 |
| `panel` | 面板和卡片底色 |
| `text` | 正文和标题 |
| `muted` | 说明文字、提示和次要图标 |
| `accent` | 主按钮、选中标识与焦点边框 |
| `onAccent` | 主按钮上方的文字与图标 |
| `selection` | 选中行的底色 |
| `border` | 边框和分隔线 |
| `danger` | 错误提示与危险操作提醒 |

做深色主题时建议参照上表设置十种颜色，换一个 ID 和名称，再调整背景和文字。检查正文、选中行和按钮上方的字是否清楚。安装会复制清单。要让后续修改生效，请把版本升到 `1.0.1` 并重新打包为新的 ZIP，按[版本更新步骤](#按版本安装和更新)直接更新。

## 第一次使用文件插件

「文件」在工作台中间打开一个带文件树的编辑器。请使用支持 `kind: "editor"` 的桌面版本。

1. 按[首次安装步骤](#第一次安装插件)选「官方插件 → 文件」。若要自己构建，在项目根目录运行 `make files` 或 `go run ./packaging files`，再把 `dist/plugins/files.zip` 拖到插件管理页，核对预览。
2. 点「安装」，再打开「文件」右侧的启用开关。
3. 在工作台点「打开文件夹」，选一个可写的练习目录。启用插件后，中间固定的「文件」页会自动显示整个工作区的文件树，无需先打开文件。点目录展开或收起，点文件进入编辑器。关闭最后一个文件会回到完整文件树。没有打开右侧插件时，文件页会使用全部剩余宽度。
4. **右键单击文件树的空白处或顶部工作区名称**，选「新建文件夹」，输入 `src`，按回车。右键单击 `src`，选「新建文件」，输入 `demo.go`，按回车。新文件会自动打开。输入 `package demo`，停止输入 0.6 秒后新版桌面自动保存。按 Ctrl+S（macOS 用 Cmd+S）可立即保存。
5. 右键单击 `demo.go`，选「复制相对路径」，粘贴到文本框里会得到 `src/demo.go`。「复制路径」则包含工作区的完整路径。选「重命名」时会选中扩展名前的部分，按 Esc 可取消。新建和重命名只填一个名称。
6. 右键选「搜索工作区文本」，输入 `demo` 并按回车，点结果跳到匹配位置，点「返回」回到文件树。搜索读取已保存的文件。其他程序改动了目录时，右键选「刷新文件树」。

使用配套桌面与 Files 1.9.0 时，文件树标记新增和未跟踪（A）、修改（M）、重命名（R）、冲突（U）与忽略（!）。目录汇总子项状态。已删除文件（D）可在树顶「文件变更」里查看。右键有标记且未忽略的文件，选「查看变更」直达差异。页面按已暂存和未暂存分别比较 HEAD、索引和磁盘。未跟踪文件以新增内容显示。此页只读，对话快照的接受和撤销仍在 AI 对话中完成。关闭折行后，长行底部显示可拖动的水平滚动条。Markdown 代码块、宽表格和差异页也可横向滚动。

在文件预览中点击 Markdown 链接或聚焦后按 Enter。相对路径以当前文件所在目录为起点，只能打开当前工作区内的文件。例如 `[下载](../README.md#如何下载)` 会打开上一级目录中的 README 并定位到「如何下载」。点击页内章节链接可在当前预览中跳转。AI 对话 1.22.0 可在本条回复内跳转到章节，点工作区文件定位到编辑器，点文件夹展开文件树。支持 `@` 引用目录和直接预览工作区图片。

两处的 HTTP 和 HTTPS 链接都会先显示系统确认框，允许后由桌面所在电脑的默认浏览器打开。外部图片不会自动下载。先升级桌面，再更新对应内核上的插件。旧桌面不能处理内嵌对话的网页跳转，文件预览的跳转也需要新版桌面。

Git 需安装在内核所在主机的常见系统路径。未安装、非仓库、`.git` 指向外置目录或仓库配置了 `clean`、`process` 外部过滤器时，仍能正常浏览文件。状态缓存 2 秒，右键「刷新文件树」可立即重读。只读页面最多列出 4096 项，每个文件最多显示 128 KiB 差异，截断时会提示。

**上传文件**需要新版桌面和工作区所在主机的 Files 1.11.0。右键目标目录或文件树空白处选「上传文件…」，一次最多选 64 个本机普通文件，核对目标和文件名后确认。也可将工作区外的文件从系统文件管理器拖到树中。拖到空白处上传到根目录。工作区内的本机文件从系统拖入时仍按打开处理。上传支持二进制文件，不接收目录和符号链接。遇到同名项或传输失败时停止，已完成的文件保留。

**拖动移动**可在树中把已保存的文件或文件夹拖到高亮的目标文件夹，或拖到空白处移回根目录。不能将文件夹移入自身或其子目录。

**系统打开**可右键本机文件或目录选「在系统文件夹中显示」。右键受支持的文档选「使用系统应用打开」，或直接点击无法作为文本编辑的图片、PDF 等文件，在系统弹窗中确认。SSH 工作区只下载不超过 640 KiB 的临时副本，修改不会同步回服务器。可执行文件、符号链接和未允许的类型不会自动打开。

**复制或移动**需要在同一个工作区内操作。先保存文件，右键文件或目录选「复制」或「剪切」，再右键目标文件夹选「粘贴」。要粘贴到根目录，可右键空白处。选择「剪切」后，原件会留在原处，直到粘贴成功。已打开的标签会跟随新路径。在原目录粘贴副本时，`demo.go` 会复制为 `demo copy.go`。粘贴到其他目录遇到同名项会停止，不覆盖原文件。

复制需要新版桌面和 `files` 1.1.0 或更高版本。一次最多复制 128 MiB、4096 项（包括所选项），子目录和文件深度不超过 32 层，处理预算为 6 秒。含链接或特殊文件的目录不支持复制。移动要求源和目标在同一文件系统。

**删除前请核对路径**。右键文件或空目录选「删除」，在确认框中再次点「删除」会直接删除该项。非空目录不会被递归删除。

使用 SSH 时，可在本机安装并启用「文件」，开启插件同步后[连接服务器](#连接并确认平台)。也可以在连接后将 `files.zip` 拖到插件管理页，核对目标内核和版本再确认安装。安装并启用后，打开远端工作目录。桌面仍在本机绘制，同一套 JSON-RPC 请求由远端插件处理，保存和删除会直接改动服务器上的文件。

### 切换文件和处理未保存的修改

每打开一个文件，编辑区上方就会多一个标签。点击标签切换，底栏显示行列、语言、换行格式和相对路径。同名文件可通过路径区分。点文件树或编辑区右上角的「…」打开相应操作菜单。窄窗口可从菜单切换到另一侧，也可用原有快捷键。

- 标签名前的圆点表示有修改，各标签独立自动保存。点「保存」立即写入当前文件。点击标签上的 × 时先保存，成功后关闭。若保存失败，感叹号提示有未保存的内容，可继续编辑或确认放弃修改。右键编辑区可剪切、复制、粘贴、全选、查找、替换和切换折行。Go 和 JSON 文件还可以选「格式化文档」。切换工作目录会保留原目录的编辑内容，回到原目录再点「文件」即可继续。
- 提示「文件已被修改」时，磁盘上的版本和编辑区里的草稿都会保留。先把草稿复制到安全位置，再关闭这个文件，确认放弃编辑区里的旧副本。重新打开文件，核对两版差异，合并后保存。刷新文件树只刷新目录列表。
- 关闭工作目录、停用插件、删除或重命名正在编辑的文件前，请先处理未保存的修改。草稿只在内存中，退出整个应用或远程连接意外断开前没有自动备份。退出应用时最多等待 3 秒完成保存。请先确认重要文件已写入，尤其是 SSH 工作区。

### 快捷键与使用范围

先点进编辑区。下表的 Ctrl/Cmd 在 Windows 上用 Ctrl，在 macOS 上用 Cmd。手动补全在各平台都用 Ctrl。

| 快捷键 | 操作 |
| --- | --- |
| `Ctrl/Cmd+S` | 立即保存当前文件。遇到版本冲突，先复制未保存内容，再重新读取并合并修改 |
| `Ctrl/Cmd+Z`、`Ctrl/Cmd+Shift+Z` | 撤销、重做 |
| `Ctrl/Cmd+/` | 给当前行或选中的多行添加或取消行注释。适用于 Go、Python、JavaScript、SQL 等支持行注释的语言 |
| `Alt+↑/↓`、`Alt+Shift+↑/↓` | 向上或向下移动、复制行。macOS 用 Option 代替 Alt |
| `Alt+Z` | 切换自动折行，不修改文件内容 |
| `Alt+Shift+F` | 格式化 Go 或缩进 JSON，修改会自动保存 |
| `Ctrl/Cmd+F` | 在当前文本中查找。回车找下一处，`Aa` 切换大小写匹配，`.*` 切换正则表达式 |
| `Ctrl/Cmd+H` | 替换当前匹配或点「全部」替换当前文件中的匹配。修改会自动保存 |
| `Ctrl/Cmd+G` | 跳到行号或「行:列」，例如 `12:3`。行列都从 1 开始 |
| `Ctrl/Cmd+Shift+F` | 搜索工作区。输入文本后按回车，按字面匹配，区分大小写 |
| `Ctrl+Space` | 手动补全，按 Tab 接受候选。候选来自内置关键词和当前文档中的单词，不提供跨文件语义分析 |

- **文本**支持不含 NUL 的 UTF-8 普通文件，正文最多 512 KiB。读取时去掉 UTF-8 BOM，保存时保留原有 BOM。JSON 转义后的整行回复还须小于 1 MiB，因此部分特殊字符密集的文件会更早达到限制。插件拒绝越出工作区的路径、符号链接和特殊文件。
- **高亮和补全**由桌面处理。[Chroma 按文件名识别语法](../pages/code_syntax.go)，超过 256 KiB 或无法识别时跳过语法高亮。文档超过 65,536 个字符时，补全跳过文档取词。无需安装语言服务器。
- **工作区搜索**跳过 `.git`、`node_modules`、无法读取或不符合文本要求的文件。最多返回 200 处，遍历预算为 3 秒、64 层目录。超出数量、时间、深度或回包大小限制时显示「仅部分结果」。可缩小工作目录或使用更具体的搜索词。

### 如何验证文件插件

在源码根目录运行 `go -C plugins/files test -count=1 ./...` 和 `go test -count=1 ./pages`，可复查以下行为。

- [插件进程测试](../plugins/files/main_test.go)在临时工作区调用文件方法，检查 Git 着色、刷新和只读差异。[文件操作测试](../plugins/files/files_test.go)覆盖路径限制、并发保存、版本冲突和中文搜索位置。开发自己的文件页时，参照[注册流程和文件接口](internal-plugins.md#注册原生文件编辑器)。
- [编辑器测试](../pages/code_syntax_test.go)覆盖 Go、Python、TypeScript、JSON 和 Dockerfile 的语法识别，以及行号、缩进、括号配对、中文补全和 CRLF 换行往返。[查找测试](../pages/code_find_test.go)覆盖匹配导航、正则分组替换、行列跳转和只读保护。
- [中间页集成测试](../pages/code_page_integration_test.go)把插件安装到临时本机内核，验证文件树、编辑与保存、工作区切换、冲突与关闭保护，并用另一个插件打开文件变更页，检查路径校验和标签复用。测试没有连接真实 SSH 服务器。

## 让文件编辑器和 AI 对话并排显示

1. 使用支持多区域页面的桌面版本。在「设置 → 插件管理」确认当前内核，分别从「官方插件」安装「文件」和「AI 对话」，或依次将 `files.zip` 和 `acp.zip` 拖到插件管理页，分别检查预览后确认安装。
2. 启用两个插件。装过旧版时，结束相关会话后可[直接更新](#检查更新和卸载)。
3. 打开工作目录，中间会显示文件树。点「AI 对话」，右侧出现对话。点对话右上角的加号，在同一区域新建独立对话。也可以点左上角的位置菜单，选择在中间、右侧或底部新建。每个区域可打开多个标签，点标题切换，点 × 关闭，标签太多时用左右箭头或滚轮切换。
4. 新版桌面默认在工作台显示对话。「新窗口」会在工作台中间新建独立标签。点输入框下方的模型名称可选择 Agent、模型、模式和免审批设置。默认使用内核主机上的 SolCode，缺少时自动下载安装。其他 Agent 需自行安装。在「模型 → Agent」中可删除单个或清空自定义配置，保留默认 SolCode。「工具与扩展 → 模型网关」可添加多个提供商、从上游拉取并多选模型，按用途分配聊天、辅助、Jev、嵌入和图片服务。同一内核的全部工作区共享网关设置，本机和各 SSH 服务器分别配置。登录要求见 [ACP 配置与测试](../plugins/acp/README.md)。
5. AI 对话 1.27.3 首次配置模型网关时默认启用。保存后 SolCode 启动时自动接入网关，未配置或已停用时沿用自身设置。原生面板支持历史操作菜单、模型选择和授权弹窗。窄面板中可以滚动模型列表。点子代理、工具组或思考过程的标题查看详情，再点一次收起。正文中的文件链接与前后文字同行显示，点链接可跳转到编辑器。

右键工作区文件夹，或点该行的「…」，选择「新建对话」。发出第一条消息后，目录下会显示标题和时间。点标题回到该对话，点标题旁的「…」可以置顶、取消置顶、重命名、创建分支、归档或删除。创建分支只复制本地消息，两个会话仍共用工作区文件。归档记录可从「对话历史 → 查看归档」恢复。置顶的记录排在前面，每个目录显示前 10 条，更多记录从「查看更多对话…」打开。删除前需要确认，正在回复的对话请先停止。历史保存在内核所在电脑的插件数据目录，SSH 对话记录留在远端。详见[对话恢复和保存范围](../plugins/acp/README.md#从工作区继续对话)。

要给自己的插件加入同样的入口，参考[编译后的 HTML 页面](internal-plugins.md#加载编译后的-html-页面)或 [Vue 页面注册示例](internal-plugins.md#在工作台中嵌入-vue-页面)。[ACP 的 Go 代码](../plugins/acp/main.go)把 [Vue 模块](../plugins/acp/page.js)和样式编进可执行文件，不必另外安装 Node.js 来渲染界面。

## 使用工作区终端

1. 在工作区顶部选择「全部」「本地」或 SSH 服务器名称。未连接的服务器会标明状态。筛选不会启动连接，点击连接入口或打开具体文件夹后才会切换目标。
2. 先更新桌面，再在目标主机安装并启用「终端」1.7.0。可从官方插件列表安装，或把 `terminal.zip` 拖到插件管理页，核对预览后确认。使用 SSH 时，在远端内核启用插件。
3. 打开文件夹，在**中间标签栏**点「终端」启动 Shell，起始目录为当前工作区。在第二行选择 Shell，点右端「＋」可新建独立会话。多个 Shell 可从下拉列表切换。橙色数字是尚未查看的换行数，超过 99 显示 `99+`。正常退出的 Shell 显示勾号。切换到文件或其他工作区再回来，可继续原会话。执行命令前请核对主机名。终端以该主机上的内核账户运行，能访问工作区外的文件。
4. 在新版桌面点进终端直接输入。按键会立即传给 Shell 或前台程序，按回车执行命令。可直接使用方向键、Tab、Esc 和功能键操作全屏程序。底部不再显示命令输入框和发送按钮。字符网格会随面板调整大小，最多 320 列、140 行。滚轮可回看最多 2000 行历史。
5. 拖选文字后按 `⌘C` 或 `Ctrl+Shift+C` 复制。程序接管鼠标时，按住 Shift 拖选。按 `⌘V` 或 `Ctrl+Shift+V` 粘贴，单次上限 8 KiB，超出时请分段粘贴。多行文本可能直接执行，粘贴前请核对内容。
6. 无选区时按 `Ctrl+C` 中断前台程序。顶部工具栏也可以中断、清屏和结束 Shell。「清屏」只清除显示和滚动历史。输入 `exit` 或点「结束」后可重新启动 Shell。关闭运行中的终端标签后，可从工作区文件夹下的「后台任务」回到原会话。

新版桌面默认使用[原生模式](internal-plugins.md#原生-vue-渲染)。终端插件用 CVT 处理输出，桌面绘制[字符网格](internal-plugins.md#字符网格)。旧桌面缺少 `goPage` 或 `cellGrid` 能力，或启动桌面时设置了 `APLA_NATIVE_VUE=0`，终端会使用 xterm 网页。在网页中右键或按 `Shift+F10` 可打开菜单。

## 插件生命周期

打开「设置 → 插件管理」，点支持常驻运行的插件卡片，选择「进程」。打开该页时读取一次，点「刷新」查看最新结果。列表包含当前连接的 RPC 进程，以及本机或远端当前账户下该插件登记的会话。可查看工作区、启动时间、PID、驻留内存和退出信息。Agent 或 Shell 作为直接子进程单列 PID 和可用的内存、退出结果。内存是采样时的值，不包含整个进程树。当前连接拥有的会话可点「停止」并再次确认。此操作可能丢失尚未保存的内容。

| 操作或事件 | 处理方式 |
| --- | --- |
| 安装、扫描、启用 | 读取清单。第一次调用时按需启动进程，启用本身不会启动 Agent 或 Shell。 |
| 普通调用和轮询 | [支持复用的 RPC](#json-rpc-请求与错误)按连接、插件和工作区隔离，轮询与普通请求分开。空闲 90 秒后回收 RPC 进程，独立会话不受影响。 |
| 关闭声明 `background:true` 且正在保活的中间、右侧或底部网页标签 | 保留原页面、草稿、会话及心跳。工作区文件夹下的「后台任务」显示数量和标题，点标题恢复，点「结束」停止。其他普通页面沿用原关闭行为。 |
| 关闭工作区 | 结束当前连接在该目录的任务和独立窗口，其他工作区继续运行。 |
| 主动断开连接、关闭桌面窗口 | 在断开前请求关闭所管理的会话，释放页面和进程。 |
| SSH 意外断开 | 原桌面窗口暂存已保活的页面 5 分钟。在「设置 → SSH 服务器」重新连接，桌面核对端点、已验证的主机指纹、数据根目录、平台、已打开目录和已启用的插件版本，再从上次确认的位置续读。接管后旧连接不能再输入、续期或停止该会话。 |
| 失去心跳 | 终端连续 6 分钟没有调用会回收。ACP 空闲 15 分钟回收，持续忙碌或等待授权的上限为 8 小时。查看进程列表不会续期。 |
| 更新 | 无需停用。内核会回收当前连接上空闲的 RPC 和轮询进程。若仍有调用、会话、独立窗口或其他连接持有运行锁，更新会被拒绝。释放占用后重试即可。更新保留原来的启用状态。旧窗口中的插件页面需要重新打开，内核会拒绝旧版本页面的调用。 |
| 停用、卸载 | 停用会阻止新调用并停止该主机当前账户下插件的会话，影响其他窗口。保存工作后再停用。包括现有原始流、RPC 和页面租约。停用会等待其他内核连接释放运行锁。如果提示仍在运行，请稍后重新扫描，在旧任务退出后再启用。卸载需先停用并等运行锁释放。 |

意外断线时不会自动重发提示词、输入、命令或审批。若最后一次操作的回执丢失，先检查实际结果。服务器重启、远端系统清理会话、桌面窗口关闭或超过 5 分钟，都可能使原页面无法恢复。仍可从已保存的 AI 对话历史继续，已退出的 Shell 需要重新打开。进程列表保留当前连接最近 32 条 RPC 退出记录，查询时清理超过 24 小时或最近 20 条以外的插件会话退出记录。

## 开发和安装需要哪些文件

**单平台的 JSON-RPC 或字节流插件至少需要两个文件**。包根目录放 `plugin.json`，清单指向与内核操作系统和架构匹配的原生可执行二进制文件。以下以 Linux x86-64 上的 Go 插件 `hello` 为例，左边是开发目录，右边是安装用 ZIP 内的文件。

~~~text
plugins/hello/                  hello.zip
├── main.go                     ├── plugin.json
└── plugin.json                 └── hello
~~~

| 文件 | 开发时 | 发布和安装时 |
| --- | --- | --- |
| `main.go` | 第 2 步给出完整源码，用 `go build` 编译 | 发布编译产物。内核不编译或动态加载 Go 源码 |
| `plugin.json` | 必需，可手写或在第 3 步由命令生成 | 必须放在插件包根目录，使用 UTF-8。ZIP 可[多包一层目录](#zip-包要求) |
| `hello` 或 `hello.exe` | 第 3 步编译生成 | 必需。文件名和相对路径要与 `entry` 一致。macOS 和 Linux 需要执行权限，Windows 使用 `.exe` |
| `bin/<平台>/…` | 多平台包分别构建各目标程序 | 使用 `entries` 时按映射放置各平台的入口。单平台包可省略 `bin/`，见[多平台包](#多平台包用-entries) |
| 网页资源，如 `dist/index.html` 和 `dist/assets/` | 仅网页需要 | 由内核从当前插件包读取。单文件 HTML 和原有 Vue 模块也可直接通过 `source` 注册 |
| `go.mod`、`go.sum`、`*_test.go`、构建脚本、README | 按项目需要准备。本例用标准库编译单个 Go 文件，无需新建模块 | 内核不读取这些文件。安装时会复制整个包，请只放运行必需的内容 |

下面是与目录树匹配的完整 `plugin.json`。必填项为 `id`、`name`、`version` 和 `entry` 或 `entries` 其中一项。单入口包建议另写 `platform`，按实际内核平台替换示例值。

~~~json
{
  "id": "hello",
  "name": "问好",
  "version": "1.0.0",
  "entry": "hello",
  "platform": "linux-amd64"
}
~~~

普通 JSON-RPC 插件还要在程序里处理 `plugin.initialize`，返回业务方法列表，然后响应调用。方法、标签页和设置项都不需要独立的配置文件。静态侧栏放在清单的可选 `sidebar` 字段里，动态界面由运行中的程序[调用注册方法](internal-plugins.md#七个注册位置和两个管理方法)。

**打开桌面应用，进入「设置 → 插件管理」，看清「当前内核」的主机和平台。** 第一次练习选「本机」。如果当前是服务器，到「设置 → SSH 服务器」找到「本机」，点「使用」或「连接」。记下类似 `darwin-arm64` 的平台名。

桌面负责显示界面，内核负责安装和运行插件。服务端必须能直接运行，不依赖 Python、Node.js、JVM 等语言环境。Go 页面代码须在发布前编译。Vue 的 JavaScript 仅作前端资源，主题是纯数据。

下面先用 Go 写一个 `hello`，让桌面显示「你好，小林！」。已有插件包可以直接看[安装指南](#第一次安装插件)。要构建仓库里的文件和 AI 对话插件，跳到[第 5 步](#5-从源码打包仓库插件)。

## 1. 准备工具和源码目录

| 运行位置 | 支持的平台名 |
| --- | --- |
| 本机 macOS | `darwin-amd64`（Intel）、`darwin-arm64`（Apple 芯片） |
| 本机 Windows | `windows-amd64`、`windows-arm64` |
| Linux 服务端（无 Linux 桌面包） | `linux-amd64`、`linux-arm64` |
| SSH 远端 | 仅 `linux-amd64`（x86_64）、`linux-arm64`（aarch64） |

- 运行预制包需要完整的桌面应用及随包内核。编译这些示例只在开发机上需要 Go，安装插件的本机或 SSH 服务器无需另装 Go。
- 开发示例需要文本编辑器和 Go。macOS 和 Linux 示例使用 `zip` 命令打包，Windows 使用 PowerShell 的 `Compress-Archive`。按[项目要求](../go.mod)使用 Go 1.26 或更高版本。`hello` 只用标准库，不需要插件 SDK。安装前只选择可信的程序，插件有内核账户的权限，工作区目录不会限制文件访问。
- 在**本机**打开终端，为 `hello` 选择仓库外的空开发目录作为根目录。仓库的批量打包会扫描 `plugins/*/plugin.json`，单平台练习包不符合它的六平台要求。不要把项目放进安装目录。以下命令按系统二选一，第 1 至 3 步保留同一终端。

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

先分清下面三处。第 3 步会把打包目录里的文件压缩成 ZIP，安装时将**生成的 ZIP** 拖到插件管理页。

| 位置 | 应有什么 | 谁来写 |
| --- | --- | --- |
| 练习目录中的 `plugins/hello/` | 源码 `main.go` 和清单 `plugin.json` | 开发者。与仓库中批量构建的插件分开存放 |
| 打包目录 | 根部有 `plugin.json`，还有清单所指的可执行文件和所需资源 | 下文用新的临时目录打包 `hello`，仓库插件的输出目录如 `dist/plugins/files/` |
| 内核账户的 `~/AplaResearch/Plugins/<id>/` | 安装后复制到这里的包 | 内核。`~` 表示账户主目录，Windows 对应 `$HOME\AplaResearch\Plugins\<id>\` |

## 2. 写一个能问好的程序

用编辑器在刚进入的 `plugins/hello/` 新建 **`main.go`**，按 UTF-8 保存下面的完整代码。检查文件名没有多出的 `.txt`。这个最小示例只用 Go 标准库。程序逐行读标准输入，第一行响应 `plugin.initialize`，声明 `hello` 方法。第二行根据 `name` 返回问候语。每条回复独占标准输出一行。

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

仍在 **`plugins/hello/`**。下面的命令会在源码旁生成或覆盖示例的 `plugin.json`，每次构建都会新建一个打包目录，并在旁边生成同名的 `.zip`。清单里的 `id` 标识插件，`name` 显示在桌面，`version` 决定能否升级，`entry` 指向编译出的程序，`platform` 标明适用的内核。

### macOS / Linux

~~~sh
target="$(go env GOOS)-$(go env GOARCH)"
printf '%s\n' "$target"
~~~

确认输出和第 1 步的本机内核一致。例如 Apple 芯片的原生版本应显示 `darwin-arm64`。如果不一致，请先检查终端里是否设过交叉编译用的 `GOOS` 和 `GOARCH`，以及 Go 与应用是否为同一架构。

~~~sh
printf '{"id":"hello","name":"问好","version":"1.0.0","entry":"hello","platform":"%s"}\n' "$target" > plugin.json &&
  pkg=$(mktemp -d "$PWD/hello-package.XXXXXX") &&
  CGO_ENABLED=0 go build -trimpath -o "$pkg/hello" main.go &&
  chmod +x "$pkg/hello" &&
  cp plugin.json "$pkg/" &&
  (cd "$pkg" && zip -q "$pkg.zip" plugin.json hello) &&
  printf '%s\n' "$pkg.zip"
~~~

记下最后打印的 ZIP 路径。接着在同一终端模拟内核，连续发送两行请求，最后一行 `JSONL` 须顶格。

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
Compress-Archive -LiteralPath "$pkg\plugin.json", "$pkg\hello.exe" -DestinationPath "$pkg.zip" -ErrorAction Stop
"$pkg.zip"
~~~

记下最后打印的 ZIP 路径。继续在同一个 PowerShell 窗口发送两行请求。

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

看到两行后应回到命令提示符，键的顺序可以不同。若只运行了程序，它会等待输入，请使用完整的调试命令。若编译失败，先检查当前目录有 `main.go`，再按第一条报错核对代码。ZIP 根目录内应只有 `plugin.json` 和 `hello`（Windows 为 `hello.exe`）。终端测试只验证程序，下一步才验证清单和安装。

## 4. 在桌面安装、启用和调用

1. 打开「设置 → 插件管理」，核对「当前内核」。将第 3 步生成的 **ZIP 文件** 拖到插件管理页。确认预览显示「问好」、ID `hello`、版本 `1.0.0` 后点「安装」。
2. 「插件管理」应出现「问好」，新装默认停用。打开卡片右侧开关，点击名称或图标进入详情，确认右上角开关已打开。若找不到，清空搜索、选「全部」，再点「重新扫描」。
3. 切换到「高级」，点「读取方法」，选 `hello`。在「请求参数」只填 `{"name":"小林"}`，点「调用方法」。在「返回结果」看到 `{"message":"你好，小林！"}` 就成功了。这里仅填写参数，桌面负责组装完整请求。
4. 改填 `{}` 再调一次，应看到 `-32602` 和「name 必须是非空字符串」。说明插件也能把参数错误传回桌面。`hello` 没有声明侧栏，工作台不会多出按钮。

### 按版本安装和更新

官方插件、远程 ZIP 和直接拖入的本地 ZIP 都按包内 `plugin.json` 的 `id` 和 `version` 判断是否可更新。同一内核账户对同一 ID 只保留一个已安装版本。

| 当前内核上的状态 | 选择新包后的结果 |
| --- | --- |
| 没有这个 ID | 点「安装」首次安装，默认停用 |
| 已装 `1.9.0`，选 `1.10.0` | 结束相关调用和会话，直接点「更新」。从「安装」入口选中更高版本的同 ID 官方包时，确认按钮也会变为「更新」。保留原启用状态 |
| 已装 `1.0.0`，选 `v1.0.0` 或 `1.0.0+build.2` | 版本相同，保留原包。只改构建信息不会触发更新 |
| 已装 `2.0.0`，选 `1.9.0` 或 `2.0.0-rc.1` | 所选版本较低，保留原包 |
| 已装旧包缺少版本号或原版本字符串无法比较 | 现有包仍可用。从原插件详情点「更新」，明确选择同 ID、带有效版本号的新包 |
| 新包缺少 `version` 或格式错误 | 安装和更新均失败。修正清单后重试 |

建议使用字符串形式的 `主版本.次版本.修订号`，例如 `"1.2.3"`。允许小写 `v` 前缀和 `"1"`、`"1.2"` 简写，省略的段按零计算。预发布和构建信息需要完整三段版本。预发布按语义化版本比较，例如 `1.2.0-rc.2 < 1.2.0-rc.10 < 1.2.0`。JSON 数字、`"latest"` 和 `"01.2.3"` 都无效。

**更新问好示例。** 修改源码后，把第 3 步生成清单的命令中 `1.0.0` 改为 `1.0.1`，重新执行打包命令。等所有工作区中的调用结束并关闭活动流，再把新生成的 ZIP 拖到插件管理页，核对预览中的 `hello` 和 `1.0.1`，点「更新」。更新后可直接读取已启用插件的方法。显式更新要求新旧 ID 完全相同。卸载需要先停用，只移除包，保留数据和日志。

## 5. 从源码打包仓库插件

回到 **AplaResearch 仓库根目录**（有 `go.mod` 和 `packaging/`），使用 Go 1.26 或更高版本。文件和 ACP 的六平台插件包可直接用 Go 交叉编译。也可使用[GitHub Actions](#用-github-actions-打包和发布)。

| 目标 | Make 命令 | 直接用 Go | 产物 |
| --- | --- | --- | --- |
| 文件 | `make files` | `go run ./packaging files` | `dist/plugins/files/` 和 `dist/plugins/files.zip` |
| AI 对话 | `make acp` | `go run ./packaging acp` | `dist/plugins/acp/` 和 `dist/plugins/acp.zip` |
| 终端 | `make terminal` | `go run ./packaging terminal` | `dist/plugins/terminal/` 和 `dist/plugins/terminal.zip` |
| 端口映射 | `make ports` | `go run ./packaging plugin ports` | `dist/plugins/ports/` 和 `dist/plugins/ports.zip` |
| Git | `make gitforge` | `go run ./packaging plugin gitforge` | `dist/plugins/gitforge/` 和 `dist/plugins/gitforge.zip` |
| 所有仓库插件及官方索引 | `make plugins` | `go run ./packaging plugins` | 每个插件的目录、ZIP 和一份 `dist/plugins/plugins.json` |

打包器按清单发现插件。使用 `go run ./packaging plugin <id>` 单独构建。插件目录的可选 `build.json` 声明 `cgo` 适用的系统、`strip`、`windowsGUI` 和 `assetsSHA256`。终端使用仓库里的 xterm.js 和尺寸适配扩展，打包和打开网页版终端时均核对摘要。资源缺失或校验失败时，请重新安装完整的插件包。升级 xterm 资源时在 `plugins/terminal/` 执行 `go run update_assets.go`，核对资源、许可证和 `build.json`。升级 CVT 或 Go 模块依赖时，同步核对随包分发的[许可证与 NOTICE](../plugins/terminal/licenses.html)。

### 插件代码边界

可从 [Go SDK 示例](../sdk/README.md) 开始开发。仓库中每个 Go 插件在自己的目录维护 `go.mod`，模块路径为 `github.com/solosw/AplaResearch/plugins/<id>`。共享能力从 `github.com/solosw/AplaResearch/sdk` 引入，仓库内用 `replace` 指向 `../../sdk`。`go.mod` 描述编译依赖，`plugin.json` 的 `dependencies` 描述运行时需要的插件。两者分别维护。

业务逻辑、页面、翻译和专属构建资源放在 `plugins/<id>/`。桌面根据已启用清单与当前工作区提供通用控件和授权操作，内核负责进程、数据与请求路由。新增插件无需在桌面、内核、Makefile 或打包器增加 ID 分支。跨插件调用使用公开协议，禁止直接导入其他插件实现。

运行 `go test ./packaging -run TestPluginBound` 检查模块路径、本地替换、源码与测试的导入，以及宿主和 SDK 生产代码中的插件 ID、私有方法等字符串。集成测试可以使用具体插件。静态检查不能限制运行中的本机进程访问系统资源，请只安装可信插件。

单独构建某个插件不会更新索引。安装时将生成的 ZIP 直接拖到插件管理页，核对预览后确认。每个插件 ZIP 已包含六种入口，内核会选择适合自己的那一个。要替换已装版本，先提高对应 `plugin.json` 的 `version` 再构建。

[批量打包程序](../packaging/plugins.go)扫描 `plugins/*/plugin.json`。目录名必须与 `id` 相同，`name` 非空，版本有效。仓库里的 Go 插件必须用 `entries` 列出 `darwin`、`linux`、`windows` 各自的 `amd64` 和 `arm64`，路径为 `bin/<系统>-<架构>/<id>`，Windows 追加 `.exe`。不能同时写 `entry` 或 `platform`。可对照[文件清单](../plugins/files/plugin.json)和[AI 对话清单](../plugins/acp/plugin.json)。前面的单平台练习和纯主题包可以独立安装，请放在批量扫描范围外。

打包时重新编译入口，复制清单、清单指定的 PNG 图标、可选的 `README.md`、`LICENSE`、`dist/` 下[支持的网页资源](../sdk/webasset/asset.go)以及原有前端资源和 `assets/`、`static/` 中的非隐藏普通文件。不要把凭据或本地数据放进资源目录。`plugins.json` 顶层的 `plugins` 数组为每个包记录 `id`、`name`、`version`、`description`、`asset`（`<id>.zip`）和 ZIP 的 `sha256`。有依赖时还会记录与清单一致的 `dependencies` 数组。索引中的可选 `icon` 是 Base64 编码的 PNG。图标编码后合计最多 512 KiB，超出剩余容量的图标会从索引中省略，ZIP 仍包含原图。请让同一次构建的索引和 ZIP 一起发布，重新压缩也会改变摘要。

## 6. 数据存储接口与重开验证

要验证工作区隔离，可让自己的插件在目录 A 用 `apla.storage.set` 写入工作区键，关闭并重开 A 后用 `apla.storage.get` 读取。换到同一内核下从未写过此键的目录 B，应返回 `{"found":false}`。要跨工作区共享，请使用 `global`。

### 在自己的插件中调用存储接口

下面四个方法由内核处理。表中以当前工作区的 `draft` 键为例，参数和返回值均为 JSON 对象。

| 方法 | 用途 | `params` 示例 | 成功时的 `result` |
| --- | --- | --- | --- |
| `apla.storage.get` | 读取一个键 | `{"scope":"workspace","key":"draft"}` | 有值时返回 `{"found":true,"value":"你好"}`。键不存在时只返回 `{"found":false}` |
| `apla.storage.set` | 新增或覆盖一个键 | `{"scope":"workspace","key":"draft","value":"你好"}` | `{"ok":true}` |
| `apla.storage.delete` | 删除指定的键 | `{"scope":"workspace","key":"draft"}` | `{"ok":true}`，键已不存在时也成功 |
| `apla.storage.keys` | 列出本插件在指定作用域内的键 | `{"scope":"workspace"}` | `{"keys":["draft"]}`，没有键时返回 `{"keys":[]}` |

只有**已启用的 JSON-RPC 插件在处理已注册业务方法时**才能反调。反调指插件在回复桌面之前，先通过标准输出向宿主发请求，再从标准输入读回复。初始化、单独运行的程序和 `stream` 都无法直接使用这组接口。桌面「请求参数」框只用于调用插件提供的方法。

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

上述请求共占用本次业务调用的 5 次[反调额度](#反调宿主)。完成后仍要用原业务请求的 `id` 返回最终结果。

内核用 SQLite 保存数据，自动绑定插件 ID 和调用时的工作区路径，参数里不要传插件 ID、路径或其他额外字段。不同插件互相隔离，同一插件的 `global` 和各个 `workspace` 也相互独立。数据写到**内核主机**的 `~/AplaResearch/Config/state.vscdb`。SSH 下属于远端登录账户，和本机分开。数据库未加密，请勿保存口令、令牌或私钥。插件只通过接口读写，不直接执行 SQL。参见[参数校验](../internal/core/storage.go)、[内核绑定](../internal/core/server.go)与[持久化实现](../internal/state/state.go)。

## 7. 为目标平台准备插件包

单平台和多平台入口仅适用于 `jsonrpc` 和 `stream`。制作原生主题时可直接查[清单与文件要求](#清单与文件要求)。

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

在包根目录保存 `plugin.json`，按清单创建子目录，在 `plugins/hello/` 用对应的 `GOOS`、`GOARCH` 编译 `main.go` 到各自路径。在包根目录执行 `zip -r ../hello.zip plugin.json bin`，Windows PowerShell 可执行 `Compress-Archive -LiteralPath .\plugin.json, .\bin -DestinationPath ..\hello.zip`。将生成的 ZIP 拖到插件管理页，检查预览后确认。内核检查所有声明的路径格式，按自身平台选择入口。少了当前平台就无法安装。要直接试一个完整的多平台包，用第 5 步的 `files.zip`。

### 清单与文件要求

| 字段 | 要求 |
| --- | --- |
| `id` | 必填，匹配 `^[a-zA-Z0-9][a-zA-Z0-9._-]*$`。不能以点结尾或使用 Windows 保留设备名（如 `CON`、`NUL`）。更新时 ID 必须完全一致 |
| `name` | 必填，去除首尾空白后不能为空 |
| `entry` 或 `entries` | 可执行插件二选一，主题禁用这两个字段。单入口填非空路径，多入口填非空的平台到路径的映射。平台名见第 1 步 |
| `platform` | 主题禁用。单入口包建议填写目标平台，如 `linux-arm64`。多入口包通过 `entries` 的键声明平台，不能再填这个字段 |
| `version` | 新装或更新必填，使用可比较的版本字符串，如 `"1.0.0"`。详见[按版本安装和更新](#按版本安装和更新) |
| `description` | 可选字符串，在桌面展示插件用途 |
| `icon` | 可选的包内 PNG 文件相对路径，例如 `"icon": "assets/icon.png"`。路径相对于 `plugin.json`，用 `/` 分隔。图标文件非空且不超过 32 KiB，宽和高均为 1 至 256 像素 |
| `protocol` | 省略或空字符串默认 `jsonrpc`。另可选 `stream`（双向字节流）或 `theme`（工作台配色） |
| `colors` | 仅限 `theme` 且必填，键和值见[颜色表](#自己改一种颜色) |
| `sidebar` | 可选，仅限 `jsonrpc`。至少提供一个按钮或设置 `folders: true` |

- 系统保留 `apla.layout`、`apla.settings`、`apla.plugins`、`apla.workspace`、`apla.connection`、`apla.notification` 和 `apla.storage` 七个 ID，校验不区分大小写。
- 内核按自身平台选中入口后，[检查文件头、架构和可执行入口](../internal/store/native.go)，校验时不启动程序。macOS 使用 Mach-O（通用二进制须包含目标架构），Linux 使用 ELF64，Windows 使用原生 PE32+。脚本、托管程序集、动态库和其他架构的程序不能用作入口。改变扩展名或添加执行权限不能替代编译。文件结构检查不能保证程序可信或依赖齐全。
- 入口必须是包内普通文件。路径相对于 `plugin.json`，所有平台都用 `/`。不要用绝对路径、反斜杠、冒号、空路径段、`.` 或 `..`。Windows 入口必须以 `.exe` 结尾，文件名应符合 Windows 规则。macOS 和 Linux 的入口要有执行权限，例如在包目录运行 `chmod +x bin/linux-arm64/hello`。
- 声明 `icon` 后，把对应 PNG 放在 ZIP 内的相同相对路径。路径最长 1024 字节、最多 32 段（含文件名），各段均须符合 Windows 文件名规则，不允许空段、`.`、`..` 或符号链接。图片缺失、格式错误或超限会导致校验失败。省略 `icon` 时桌面使用默认图标。详见[图标校验](../internal/store/icon.go)。
- 安装时内核解压并检查 ZIP，拒绝符号链接和特殊文件。JSON-RPC 方法在初始化时注册。可查阅[清单校验](../internal/store/store.go)和[入口选择与安装](../internal/store/packages.go)。

## 8. 通过 SSH 部署到远端 Linux

### 连接并确认平台

1. 在「设置 → SSH 服务器」添加或编辑服务器。需要同步时，勾选「连接时自动同步本机插件」，保存后连接或重新连接。这个开关针对当前服务器，默认关闭。首次连接先和管理员核对主机指纹，确认一致后再信任。
2. 桌面检测远端系统与架构，校验并按需上传随包的 `apla-core` 到远端账户的 `~/AplaResearch/bin/`。内核启动后，桌面读取远端插件列表。打开同步开关后，桌面会逐个上传缺失或版本较旧的兼容插件，通知中心会显示本次安装或更新的数量和失败原因。
3. 在「插件管理」核对主机、平台、版本和启用状态。新装插件沿用本机开关，已有插件保留远端开关。正在运行的插件保留原版，结束任务后可重连更新。单个插件失败不影响其他插件或 SSH 连接。

同步仅在建立连接时从本机发往服务器。切换到已连接的主机不会重传。版本相同或远端较新时跳过，远端独有的插件会保留。要单独管理服务器上的版本或卸载后避免下次重装，请先关闭该服务器的同步开关。

桌面从本机已安装的插件中提取清单、匹配 Linux 架构的原生入口和[支持的静态资源](../internal/store/export.go)。清单声明的 PNG 图标也会一并传输。主题包只传清单和可选图标。自定义插件若需要其他资源，请使用完整 ZIP 手动安装。缺少对应架构的程序时，请改用包含 Linux 入口的包。同步不复制本机的 Config、Data、Logs、Agent 程序、登录信息或会话历史。使用 AI 对话前，请在服务器上安装并登录 Agent。

例如，Apple 芯片 Mac 本机使用 `darwin-arm64`。连接 Linux x86-64 时要用 **`linux-amd64`**，连接 Linux ARM 服务器时要用 **`linux-arm64`**。已有 `files.zip`、`acp.zip`、`gitforge.zip`、`terminal.zip` 或 `ports.zip` 可直接[选择安装来源](#选择一种安装来源)。

### 在桌面电脑上为 Linux 构建 hello

进入源码目录 `plugins/hello/`，选择对应终端的命令。下例面向 `linux-amd64`，目标是 `linux-arm64` 时把第一行的 `amd64` 改成 `arm64`。命令会单独生成远端清单，保留本机包。

**macOS 或 Linux 终端**

~~~sh
arch=amd64
remote_pkg=$(mktemp -d "$PWD/hello-linux.XXXXXX") &&
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -trimpath -o "$remote_pkg/hello" main.go &&
  chmod +x "$remote_pkg/hello" &&
  printf '{"id":"hello","name":"问好","version":"1.0.0","entry":"hello","platform":"linux-%s"}\n' "$arch" > "$remote_pkg/plugin.json" &&
  (cd "$remote_pkg" && zip -q "$remote_pkg.zip" plugin.json hello) &&
  printf '%s\n' "$remote_pkg.zip"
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
Compress-Archive -LiteralPath "$remotePkg\plugin.json", "$remotePkg\hello" -DestinationPath "$remotePkg.zip" -ErrorAction Stop
"$remotePkg.zip"
~~~

记下最后打印的 ZIP 路径。包里应有 `plugin.json` 和 Linux 版 `hello`。即使在 Windows 上编译，给 Linux 用的文件也叫 `hello`。下一步到服务器上验证。

### 选择一种安装来源

在「设置 → 插件管理」确认当前内核是目标服务器。将上一步生成的 ZIP 从桌面电脑直接拖到插件管理页，检查预览中的 `hello`、版本和目标内核。也可以点「＋ 安装插件」，选择「官方插件」或在「远程 ZIP」填写 HTTPS 下载直链。桌面负责将 ZIP 上传给远端内核。

**确认成功。** 点「安装」，在远端插件列表启用插件。若用 `hello`，按第 4 步调用。打开远端工作目录后，可从中间标签栏进入「文件」和「终端」，从工作区菜单新建 AI 对话。若连接阶段就失败，先检查桌面包中是否带有两种 Linux 内核、远端主目录的归属和写入权限、磁盘空间以及 `/bin/sh`、`uname`、`stat`、`sha256sum` 等命令。详见 [SSH 自动部署](../internal/transport/ssh_deploy.go)。

## 用 GitHub Actions 打包和发布

[Build and release 工作流](../.github/workflows/release.yml)从 `go.mod` 读取 Go 版本。想先拿安装包试用，请手动运行工作流。**向官方仓库推送以 `v` 开头的标签会触发公开发布**，不要拿这类标签试包。

| 触发方式 | 验证 `verify` | 打包 `package` | 发布 `release` |
| --- | --- | --- | --- |
| Pull Request 或推送到分支 | 是 | 跳过 | 跳过 |
| Actions 中手动运行（`workflow_dispatch`） | 是 | 上传构建产物 | 跳过 |
| 在启用了该工作流的其他仓库推送 `v*` 标签 | 是 | 上传构建产物 | 跳过 |
| 向 `solosw/AplaResearch` 推送 `v*` 标签 | 是 | 上传构建产物 | 校验通过后创建 GitHub Release |

### 先手动打包试用

1. 确认仓库已启用 Actions，默认分支已有该工作流。用有运行权限的账号进入 **Actions → Build and release → Run workflow**，选待验证的分支，再点 **Run workflow**。
2. 打开本次运行。`verify` 在 Ubuntu 上执行 `go test ./packaging ./internal/releases` 和 `make test-plugins`，再构建 Linux 内核和 Windows amd64 桌面。验证通过后，`package` 在 macOS 上构建插件和服务端，用刚打好的 ZIP 测试安装流程，运行插件管理界面的自动化测试，再生成桌面安装包。若失败，查看首个失败步骤的日志，先核对插件清单和入口路径。
3. 两项通过后，在运行摘要的 **Artifacts** 下载 `AplaResearch`，解压外层下载包。先检查下表中的文件，再在解压目录执行 `shasum -a 256 -c sha256sums`（macOS）或 `sha256sum --check sha256sums`（Linux）。Windows 可用 PowerShell 的 `Get-FileHash .\files.zip -Algorithm SHA256` 计算所选文件的摘要，与 `sha256sums` 中对应行核对。
4. 按[桌面下载说明](../README.md#如何下载)选择并解压桌面 ZIP。启动应用后，将内层所需的 `files.zip`、`acp.zip`、`gitforge.zip`、`terminal.zip` 或 `ports.zip` 逐个拖到插件管理页，分别检查预览后确认安装。手动运行不会改变桌面读取的官方列表。

| 文件 | 包含内容 | 本地构建位置 |
| --- | --- | --- |
| `<id>.zip` | 每个插件一份，当前有 `files.zip`、`acp.zip`、`gitforge.zip`、`terminal.zip` 和 `ports.zip`，每份含六个平台入口 | `dist/plugins/` |
| `plugins.json` | 同一批插件的版本、文件名和 SHA-256 | `dist/plugins/` |
| `AplaResearch-<系统>-<架构>.zip` | `darwin` 和 `windows` 各有 `amd64`、`arm64` 两种。每包带本机内核和两种 Linux SSH 内核 | `dist/desktop/` |
| `apla-core-<系统>-<架构>.zip` | 独立服务端，`darwin`、`linux`、`windows` 各有 `amd64`、`arm64` 两种。桌面自动部署的 SSH 目标仍限 Linux | `dist/servers/` |
| `sha256sums` | 所有 ZIP 和 `plugins.json` 的 SHA-256 | 工作流汇总到 `release/` 后生成 |

### 在本地复核打包命令

在装有 Go、Make 和 Xcode 命令行工具的 Mac 上，从仓库根目录运行工作流使用的打包命令。生成文件会替换 `dist/` 下对应的旧产物。以下命令只在本机打包，不会创建标签或发布。

~~~sh
make plugins servers
for arch in amd64 arm64; do
  make desktop GOOS=darwin GOARCH="$arch"
  make desktop GOOS=windows GOARCH="$arch"
done
~~~

[打包器](../packaging/build.go)的 `app` 生成可直接运行的应用目录，`desktop` 生成指定平台的桌面 ZIP。`core` 只编译一个目标的内核，`servers` 生成六个[独立服务端 ZIP](../packaging/archive.go)。直接用 Go 时可执行 `go run ./packaging servers` 或 `go run ./packaging desktop -goos windows -goarch amd64`。macOS 应用使用本地临时签名（`codesign --sign -`），工作流未配置 Apple 公证或 Windows 代码签名。

### 由维护者发布正式版

1. 在准备发布的提交中提高有改动的插件清单版本。Git 标签标识整次发布，桌面检查更新比较的是各插件的 `version`。只换标签不会触发同版插件更新。先手动验证该提交的产物和摘要。
2. 确认远端指向 `solosw/AplaResearch`、待发布提交无误且标签名未使用，再创建并推送一个 `v` 开头的版本标签。工作流匹配 `v*`，即使标签带 `-rc` 也会进入发布任务，当前命令没有设置 `--prerelease` 或 `--draft`。
3. 在 Actions 检查三个任务。前两项成功后，只有官方仓库的标签推送才会启动 `release`。这个任务申请 `contents: write`，用 GitHub 提供的令牌下载本次产物，执行 `sha256sum --check sha256sums`，随后用 `gh release create` 验证远端标签、自动生成说明并上传所有 ZIP、`plugins.json` 和 `sha256sums`。发布权限不足或同名 Release 已存在时，检查该任务日志。
4. 打开 [Releases](https://github.com/solosw/AplaResearch/releases) 核对 Assets。确认目标版本已成为 Latest，且 [官方索引](https://github.com/solosw/AplaResearch/releases/latest/download/plugins.json) 中每项的 `asset` 都与附件名一致。回到桌面刷新「官方插件」，用已装旧版的内核点「检查更新」，核对显示的目标版本。客户端只读取最新 Release，不会回查更早版本的附件。

## JSON-RPC 请求与错误

默认每次「读取方法」或「调用方法」都启动一个新进程。支持连续处理多次请求的 JSON-RPC 插件可以在 `plugin.json` 声明 `"persistent": true`。内核为每个进程初始化一次，缓存方法列表，按递增的请求 ID 串行发送后续调用。普通调用和以 `.poll` 结尾的轮询各最多并行使用 4 个进程。每次重新解析参数，回调仅属于当前请求，不能依赖两次请求分配到同一个进程。收到合法的业务错误后仍可复用进程。协议错误、活动调用取消或异常退出时，内核丢弃该进程，由下次新请求按需启动。失败请求不会自动重试。

用 UTF-8 编码，每行一条 JSON-RPC 2.0 消息，每行小于 1 MiB。从标准输入（stdin）读请求，向标准输出（stdout）写单行 JSON 并立即刷新。日志只写标准错误（stderr），否则内核会把日志当成回复解析。

1. 内核发送 `plugin.initialize`，参数为 `{}`。返回 `{"methods":["hello"]}` 作为 `result`。`methods` 必须是字符串数组，可返回空数组，不能为 `null` 或含空方法名。仅对单次调用模式，读取方法后内核会关闭 stdin。
2. 执行调用时，内核会在同一进程中再请求一个已注册方法。控制台接受 JSON 对象或数组，具体结构由插件约定。处理期间可以反调宿主。
3. 用原请求的 `id` 回复，保留其值和类型。响应只含 `result`、`error` 之一，省略 `method` 和 `params`。收到 stdin EOF 后正常退出。

`error` 需包含整数 `code` 和字符串 `message`。例如 `hello` 收到空参数时返回以下内容。

~~~json
{"jsonrpc":"2.0","id":2,"error":{"code":-32602,"message":"name 必须是非空字符串"}}
~~~

常用错误码有 `-32700`（JSON 解析失败）、`-32600`（请求无效）、`-32601`（找不到方法）、`-32602`（参数无效）。单次调用模式默认给整个 RPC 进程 **10 秒**，包含初始化、反调和退出。常驻模式每次请求的内核时限为 **12 秒**，包含排队和必要的初始化。桌面与内核的普通请求读写时限为 **15 秒**。详见[RPC 客户端实现](../sdk/rpc/call.go)。

## 反调宿主

宿主支持[查询桌面信息和发送通知](#桌面方法)、[存取插件数据](#在自己的插件中调用存储接口)、[管理目录操作和子项](#目录操作与多级子项)以及[注册界面和读取插件设置](internal-plugins.md)。只有已启用的 JSON-RPC 插件在处理自己注册的业务方法时才能反调。初始化阶段和 `stream` 均不支持。每次外层调用最多反调 **16 次**，各类方法合并计数。

插件向 stdout 发一行请求，用自己的字符串或数字 `id`。从 stdin 读取同 ID 的响应，核对 `result` 或 `error`，最后再用外层请求的 ID 返回结果。下面假设插件声明了 `hostInfo`，用它演示两次反调。奇数行是插件接收的消息，偶数行是插件发出的消息，路径和布局仅为示例。

~~~jsonl
{"jsonrpc":"2.0","id":1,"method":"plugin.initialize","params":{}}
{"jsonrpc":"2.0","id":1,"result":{"methods":["hostInfo"]}}
{"jsonrpc":"2.0","id":2,"method":"hostInfo","params":{}}
{"jsonrpc":"2.0","id":"ws-1","method":"apla.workspace.current","params":{}}
{"jsonrpc":"2.0","id":"ws-1","result":{"path":"/work/project"}}
{"jsonrpc":"2.0","id":"layout-1","method":"apla.layout.get","params":{}}
{"jsonrpc":"2.0","id":"layout-1","result":{"leftVisible":true,"centerVisible":true,"rightVisible":true,"leftWidth":240,"rightWidth":300,"pairRatio":0.5}}
{"jsonrpc":"2.0","id":2,"result":{"workspace":{"path":"/work/project"},"layout":{"leftVisible":true,"centerVisible":true,"rightVisible":true,"leftWidth":240,"rightWidth":300,"pairRatio":0.5}}}
~~~

### 桌面方法

前六项查询都可传 `{}` 或 `[]`，也可省略 `params`。切换工作区后，已有调用仍绑定原来的目录和内核。布局和偏好取自本机桌面窗口。详见[桌面方法实现](../pages/host.go)。

| 方法 | 用途 | `params` 示例 | 成功时的 `result` 示例 |
| --- | --- | --- | --- |
| `apla.workspace.current` | 获取本次调用所属的工作区绝对路径 | `{}` | `{"path":"/work/project"}`，无目录时返回 `{"path":""}` |
| `apla.layout.get` | 查询工作台布局和[纯 Go 控件页](internal-plugins.md#注册纯-go-控件页)支持情况 | `{}` | `{"goPage":true,"cellGrid":true,"leftVisible":true,"centerVisible":true,"rightVisible":true,"leftWidth":240,"rightWidth":300,"pairRatio":0.5}` |
| `apla.settings.get` | 读取通知与启动偏好 | `{}` | `{"mute":false,"startOnDesktop":false}` |
| `apla.plugins.list` | 查询内置服务及当前调用所在内核的外部插件，包括停用的插件 | `{}` | `{"plugins":[{"id":"apla.workspace","name":"工作区","version":"","enabled":true,"methods":["apla.workspace.current","apla.workspace.registerAction","apla.workspace.registerItem","apla.workspace.unregister","apla.workspace.clear","apla.workspace.refreshItems"]},{"id":"hello","name":"问好","version":"1.0.0","enabled":true}]}`（节选） |
| `apla.connection.status` | 判断调用来自本机还是 SSH 内核 | `{}` | `{"connected":true,"remote":true}`。成功时 `connected` 为真，`remote` 仅在 SSH 连接下为真 |
| `apla.connection.sshInfo` | 获取当前窗口仍有效的 SSH 连接。本机插件可见所有已连接项，远端插件仅可见所属连接 | `{}` | `{"remote":false,"connections":[{"id":"…","name":"Lab","user":"alice","host":"lab","port":22,"connected":true}]}` |
| `apla.plugins.registerTab` | 向同一工作区内另一个已启用的同名固定标签提交请求 | `{"plugin":"ports","id":"ports","params":{"remotePort":8080}}` | 返回目标插件的结果。端口映射返回 `{"pending":true}`，需用户审阅并启动 |
| `apla.notification.show` | 向通知中心发送一条带来源插件 ID 的消息 | `{"message":"处理完成"}` | `{"ok":true}` |

- `leftWidth` 和 `rightWidth` 的单位是 dp。`pairRatio` 表示隐藏中栏时左栏所占的比例。宽度和比例为零时使用默认值。
- `mute` 为真时关闭弹出提示，消息仍记入通知中心。`startOnDesktop` 为真时启动后打开桌面文件夹，为假时恢复上次工作区。
- 内置服务的 `version` 为空字符串，`enabled` 为真，`methods` 列出可反调的方法全名。外部插件条目省略 `methods`，其业务方法通过 `plugin.initialize` 声明。
- 通知只接受一个 `message` 字段。消息长度为 1–500 个字符，不能全为空白，显示时去掉首尾空白。整个参数对象用 UTF-8 编码后不能超过 8192 字节。

反调失败时先检查同一 `id` 的 `error.code` 和 `error.message`。例如，传入标量参数会收到 `-32602`，宿主拒绝额外字段或存储作用域无效时会收到 `-32000`。插件仍需使用原业务请求的 ID 回复调用方。详见[反调校验与错误处理](../sdk/rpc/call.go)。

### 从其他插件打开文件变更

先更新桌面，再在目标内核安装并启用 Files 1.8.0。Files 1.7.0 只支持 Git 变更。更早的桌面不支持固定编辑器作为公开注册目标。已启用的 JSON-RPC 插件可在当前工作区向桌面反调以下方法。

~~~jsonl
{"jsonrpc":"2.0","id":"review","method":"apla.plugins.registerTab","params":{"plugin":"files","id":"files","params":{"kind":"changes","path":"src/main.go"}}}
{"jsonrpc":"2.0","id":"review","result":{"ok":true}}
~~~

省略 `path` 可打开整个工作区的列表。传入路径时使用 `/` 分隔的工作区相对路径。重复打开复用当前工作区的变更标签并重新定位。成功回包表示桌面接受了打开请求。若目标已经没有变更，页面会提示。调用方只能指定 `kind` 和可选的 `path`，不会收到文件内容，也无法借此暂存或还原文件。

对于对话审阅等已有差异正文的场景，使用 `patch`。由调用方生成 24 位十六进制的 `group` 区分各个窗口和会话。桌面限定整个注册参数在 128 KiB 以内，需计入 JSON 转义开销。回包与上例相同。

~~~jsonl
{"jsonrpc":"2.0","id":"snapshot","method":"apla.plugins.registerTab","params":{"plugin":"files","id":"files","params":{"kind":"patch","group":"1234567890abcdef12345678","path":"src/main.go","diff":"@@ -1 +1 @@\n-old\n+new\n","binary":false,"truncated":false}}}
~~~

同一工作区、来源插件和分组复用一个只读标签，展示最近一次收到的快照，标题旁标出来源。路径必须是有效的工作区相对路径。二进制文件传空字符串作为 `diff`。页面只接收 `files.take` 消息，不读取磁盘、不运行 Git，也不执行传入的内容。只传递用户选择的、已脱敏的差异，不要传入凭据或撤销信息。快照不会随磁盘更新，请从来源插件重新打开以刷新。

### 固定中间标签与公开注册

在清单中使用 `"sidebar":{"buttons":[{"id":"ports","title":"端口映射","region":"tab"}]}` 即可提供中间一级标签。点击仍触发 `sidebar.activate`，插件用 `apla.layout.registerPage` 注册同名的 `tab` 页面。省略 `region` 时仍是左侧按钮。

若按钮 ID 与插件 ID 相同，或目标插件通过 `editor:true` 提供同名固定编辑器，其他插件可通过 `apla.plugins.registerTab` 请求该插件的 `<插件ID>.register` 方法。宿主校验工作区、调用方和目标安装版本，传递 `{"caller":"来源插件ID","params":{...}}`，拒绝自调用与递归注册。目标插件负责校验业务字段。见[注册端口映射](../plugins/ports/README.md#从其他插件注册映射)。

中间网页可在 `registerPage` 指定可选的 `data` 对象（新版桌面最多 128 KiB，旧版最多 16 KiB），并在 `methods` 声明 `<插件ID>.take`。页面通过 `apla.call('<插件ID>.take', {})` 按顺序取出一条数据，没有数据时返回 `null`。每页最多排队 16 条，数据随页面销毁。不要把取到的数据作为自动执行的授权。

`apla.connection.sshInfo` 只返回活跃连接的公开信息。无连接时 `connections` 是空数组。连接 ID 随重连改变，不提供身份凭据、私钥路径或主机指纹，也不授予 SSH 操作权限。

### 申请工作区文档和 SSH 通道

- 在 HTML 或 Vue 页面 `methods` 中声明 `workspace.openEditor`，用户点击时调用 `await apla.call('workspace.openEditor', {path:'src/main.go', line:12, column:5})`。只传路径和可选的行列（从 1 开始，列需同时给出行）。支持工作区相对路径、工作区内绝对路径及本机形式的 `file:///` 路径。桌面在当前工作区选取唯一启用的固定编辑器，通过 `<插件ID>.identify` 校验路径和类型。文件交给同一编辑器打开，目录在文件树中展开选中。返回 `{"ok":true}` 表示已交给编辑器，后续读取错误由编辑器显示。不会向调用方返回内容。越界、无编辑器、提供方不唯一、操作冲突或页面绑定失效均拒绝。
- 本机独立窗口的启动页可同时声明 `workspace.editorBridge` 和 `workspace.openEditor`。调用 `await apla.call('workspace.editorBridge', {})` 获取仅允许定位的临时回环地址，通过私有管道交给本机子进程。使用与页面相同的 JSON POST 请求，`Origin` 为该地址的源，方法只能是 `workspace.openEditor`。不得记录、持久化、转发给远端或通过代理、重定向发送。原页面关闭后地址失效。SSH 页面直接调用 `workspace.openEditor`。
- 在 HTML 或 Vue 页面 `methods` 中声明 `workspace.openDocument`，用 `await apla.call('workspace.openDocument', {path: 'notes.txt'})` 请求打开工作区文档。桌面检查页面归属、工作区和文件类型，用户在系统弹窗中确认后才打开。SSH 工作区只取不超过 640 KiB 的临时副本，不写回服务器。链接解析和图片预览由插件负责。
- 打开网页须在页面 `methods` 中声明 `workspace.openURL`。页面可在用户点击时调用 `await apla.call('workspace.openURL', {url: 'https://example.org/'})`。只传绝对 HTTP(S) 网址，最长 4096 字节，不能嵌入用户名、密码或控制字符。桌面根据当前绑定取得身份、工作区和安装版本，每次单独确认完整网址，确认后再次校验。浏览器启动成功返回 `{"ok":true}`，不读取网页内容。取消、绑定失效、非法地址或启动失败会拒绝请求。
- 两端内核均须启用 ID 和版本相同、清单声明 `"peer":true` 的 JSON-RPC 插件。可见且已保活的中间页在 `sshMethod` 和 `methods` 中声明同一个本插件方法，不能用 `.take` 或 `.badge`。本机工作区可选当前窗口已登录的服务器，SSH 工作区仅可连接所属服务器与本机。
- 例如在调用参数中加入 `"ssh":{"id":"连接ID","server":"alice@lab","serverPort":22,"local":{"operation":"listen","host":"127.0.0.1","port":0,"preferred":8080},"remote":{"operation":"dial","host":"127.0.0.1","port":8080,"preferred":0}}`。`local` 始终代表桌面所在主机。系统弹窗展示两端操作。用户核准后，插件在原调用中把相同的 `ssh` 对象传给 `apla.connection.channel`。桌面复查页面、版本和连接，每次批准只可申请一次。
- 调用方取得 `{port,secret,remote}`，在 10 秒内通过回环端口兑换一次性票据。`remote` 标记调用方是否在 SSH 工作区。对端内核以 `--apla-peer` 启动已安装的插件，通过 `APLA_PEER_REQUEST` 提供对端操作。对端进程使用标准输入输出通信。桌面只桥接数据流，不向插件交付 SSH 登录凭据。端点校验和票据格式见 [sshchannel](../sdk/sshchannel/protocol.go)，使用示例见[端口映射](../plugins/ports/README.md)。

## 侧栏按钮与文件夹子项

清单可用 `nameEn`、`descriptionEn` 提供英文名称和描述，按钮可用 `titleEn` 和 `icon`。固定原生编辑器使用 `editor:true`，分组中间标签使用 `groupMethod`，二者互斥。参见[页面注册与分组](internal-plugins.md#在工作台中嵌入-vue-页面)。

在 `plugin.json` 顶层加入 `sidebar`。可以只提供按钮、只提供文件夹子项或同时提供两者。

~~~json
{
  "sidebar": {
    "buttons": [{"id":"info","title":"系统信息"}],
    "folders": true
  }
}
~~~

启用插件后才显示入口。顶部按钮和直接返回的平铺子项都需要在 `methods` 中声明 `sidebar.activate`，启用 `folders` 时还要声明 `sidebar.items`。下表举例说明平铺方式。要分组，请看[目录操作与多级子项](#目录操作与多级子项)。

每个插件最多有 16 个顶部按钮。按钮 `id` 在插件内唯一，匹配 `^[a-zA-Z0-9][a-zA-Z0-9._-]*$`，最多 64 字节。`title` 去除首尾空白后为 1–64 个字符，不能含控制字符、U+2028 或 U+2029。

| 操作 | 方法 | `params` | `result` 示例（文本节选） |
| --- | --- | --- | --- |
| 展开文件夹 | `sidebar.items` | `{"folder":"/work/project"}` | `{"items":[{"id":"environment","title":"运行环境"}]}` |
| 点击顶部按钮 | `sidebar.activate` | `{"kind":"button","id":"info","folder":""}` | `{"title":"系统信息","text":"系统  linux"}` |
| 点击子项 | `sidebar.activate` | `{"kind":"item","id":"environment","folder":"/work/project"}` | `{"title":"运行环境","text":"系统  linux\n工作区  /work/project"}` |

顶部按钮的 `folder` 为当前工作区绝对路径，无目录时为空字符串。子项按请求中的 `folder` 定位所属文件夹，即使该目录尚未获得焦点。同一插件在同一文件夹下的子项 ID 应唯一。桌面跳过 ID 或标题为空白的子项和重复 ID，无子项时返回 `{"items":[]}`。

[桌面侧栏](../pages/sidebar_events.go)按需查询并缓存子项。同一工作区同时只执行一个 `sidebar.activate`，运行中重复点击不会重发。「返回工作区」只隐藏内容，再点原入口会恢复显示。执行完后可点「工作区」标题旁的刷新按钮，清除当前工作区的结果并重新查询子项。

## 目录操作与多级子项

左栏里的工作目录对应内核主机上的真实文件夹。下面添加的菜单项和分组由插件维护，创建和移除这些入口都不会改动磁盘文件。

| 想让用户做什么 | 调用哪个宿主方法 | `params` 示例 |
| --- | --- | --- |
| 在目录旁的「…」里执行命令 | `apla.workspace.registerAction` | `{"id":"check","title":"检查目录","method":"sidebar.activate"}` |
| 在目录下增加分组 | `apla.workspace.registerItem` | `{"id":"workspaceInfo","title":"工作区信息"}` |
| 把可点击的子项放进分组 | `apla.workspace.registerItem` | `{"id":"path","title":"工作区路径","parent":"workspaceInfo","method":"sidebar.activate"}` |
| 删除某个操作、子项或整棵分组 | `apla.workspace.unregister` | `{"id":"workspaceInfo"}` |
| 刷新本插件在当前工作区的 `sidebar.items` 列表 | `apla.workspace.refreshItems` | `{}`，需要在清单声明 `sidebar.folders: true`。数据变化后调用，勿在 `sidebar.items` 内调用 |
| 清空本插件在本目录注册的操作和子项 | `apla.workspace.clear` | `{}` |

### 何时注册

必须先打开工作目录。普通业务方法可以直接注册。想在用户首次展开目录时自动注册，就在清单中写 `"sidebar":{"folders":true}`，在 `plugin.initialize` 的 `methods` 里声明 `sidebar.items` 和点击后要调用的方法，再在 `sidebar.items` 中完成注册。折叠再展开会使用缓存，点刷新才会重新查询。

下面模拟一个只提供「检查目录」和「工作区信息 → 工作区路径」的插件。收到 `sidebar.items` 后，插件向宿主逐行发送以下请求。**每发一行就等待并检查对应回包**，全部成功后再回复 `sidebar.items`。不要把这些行粘进「请求参数」。

~~~jsonl
{"jsonrpc":"2.0","id":"folder-check","method":"apla.workspace.registerAction","params":{"id":"check","title":"检查目录","method":"sidebar.activate"}}
{"jsonrpc":"2.0","id":"folder-workspaceInfo","method":"apla.workspace.registerItem","params":{"id":"workspaceInfo","title":"工作区信息"}}
{"jsonrpc":"2.0","id":"folder-path","method":"apla.workspace.registerItem","params":{"id":"path","title":"工作区路径","parent":"workspaceInfo","method":"sidebar.activate"}}
~~~

第一条成功回包是 `{"jsonrpc":"2.0","id":"folder-check","result":{"ok":true}}`。外层 `id` 用来配对消息，`params.id` 才是之后更新或删除入口时用的标识。如果原始 `sidebar.items` 请求的 ID 为 `2`，最后回复 `{"jsonrpc":"2.0","id":2,"result":{"items":[]}}`。这里的 `items` 只放其他需要平铺的子项，重复放入已经注册的子项会显示两次。

### 如何响应点击

点「检查目录」会调用该插件注册时指定的方法，`kind` 为 `action`。点「工作区路径」时 `kind` 为 `item`。下面两行是后者的一次请求与应答，第一行由内核发送，第二行由插件返回。

~~~jsonl
{"jsonrpc":"2.0","id":2,"method":"sidebar.activate","params":{"kind":"item","id":"path","folder":"/work/project"}}
{"jsonrpc":"2.0","id":2,"result":{"title":"工作区路径","text":"/work/project"}}
~~~

桌面会先切到用户点击的目录。`folder` 是该目录在内核主机上的绝对路径。读取目录时应使用内核传入的 `APLA_WORKSPACE`，先确认它已设置且和 `folder` 一致。结果的 `title` 和 `text` 显示在中栏。若只需更新界面，可返回空对象 `{}`，不留结果面板。

- 只有标题的分组在有子项时可点标题展开或折叠。分组同时有 `method` 时，点箭头展开，点标题执行方法。展开和折叠由桌面处理，不触发额外调用。
- 同一目录一次只执行一个点击操作。点「返回工作区」会隐藏结果，随后重开刚才的子项会恢复已有结果。已结束的目录命令可再次执行，例如重新统计子项数量。

### 给工作区子项添加操作

用户点子项标题时打开内容，点右侧的「…」时展开操作菜单。比如一个笔记插件可以在 `sidebar.items` 的 `result` 中返回以下内容。

~~~json
{
  "items": [{
    "id": "note-7",
    "title": "发布计划",
    "actions": [
      {"id": "pin", "title": "置顶"},
      {"id": "rename", "title": "重命名", "input": "发布计划"},
      {"id": "delete", "title": "删除", "confirm": "确认删除这篇笔记及其内容？"}
    ]
  }]
}
~~~

平铺子项可用 `titleEn`、`updatedAt`（Unix 毫秒）和 `pinned` 提供显示信息。`placement:"workspaceMenu"` 将入口放进工作区菜单。`menu:"custom"` 使用插件的操作列表，`doubleClick` 指定双击执行的操作 ID。标题只放显示文本。操作可用 `titleEn`、`confirmEn`、`icon`、`inlineIcon` 和 `style:"danger"`。`copy:"id"` 或 `copy:"title"` 让桌面直接复制当前子项的 ID 或标题。

也可以把同一组 `actions` 放在 `apla.workspace.registerItem` 的参数里，此时须提供处理点击的 `method`。一个子项最多有 16 个操作。各操作的 `id` 和 `title` 遵循下文的标识和标题规则，同一子项下分别不能重复。

| 操作声明 | 用户看到什么 | 插件收到什么 |
| --- | --- | --- |
| 仅有 `id` 和 `title` | 点击后直接执行 | `action` 为所点操作的 ID |
| 带 `input` | 单行输入框，初值可为空字符串 | 确认后多一个 `value` 字符串，插件负责校验内容 |
| 带 `confirm` | 显示非空确认提示，必须点「确认」 | 取消时不会发送请求 |

`input` 和 `confirm` 可一起使用，均为最多 512 个字符的单行文本。平铺子项调用 `sidebar.activate`，注册子项调用其 `method`。以下两行展示用户把「发布计划」改为「六月计划」时的一次往返。

~~~jsonl
{"jsonrpc":"2.0","id":2,"method":"sidebar.activate","params":{"kind":"item","id":"note-7","folder":"/work/project","action":"rename","value":"六月计划"}}
{"jsonrpc":"2.0","id":2,"result":{"title":"笔记","text":"已重命名"}}
~~~

普通点击没有 `action`。执行操作前，请核对 `folder` 和 `APLA_WORKSPACE`，并确认记录属于这个目录。插件保存修改后再返回成功。宿主会显示通知并刷新该插件在该目录的平铺列表。注册的子项由插件重新注册或注销。使用 [ACP 的实现](../plugins/acp/history.go)可以看到如何保存置顶状态、修改标题和删除记录。

### 更新、移动与删除

1. 同一个插件在同一个目录内使用稳定的 `id`。要把「工作区路径」改名并移到顶层，再调 `apla.workspace.registerItem`，传 `{"id":"path","title":"项目路径","method":"sidebar.activate"}`。请传完整字段，省略 `parent` 表示放到目录下第一层，省略 `method` 表示没有点击方法。移动分组会带上后代，并保留展开状态。
2. 先注册父项，再把其 ID 写到子项的 `parent`。可以继续嵌套。父项只能是本插件在同一目录注册的子项，不能选操作、自身或自己的后代。操作和子项不能共用同一 ID。要改变类型，先注销再注册。
3. `unregister` 只收 `id`，移除指定项及其全部后代。重复删除不存在的 ID 也成功。`clear` 传空对象，仅清空本插件在该目录的注册。二者都不清理其他插件、其他目录、清单按钮或 `sidebar.items` 平铺列表。刷新时，如要移除过期注册，请显式注销它们。

**参数与生命周期**

- 每个请求的 `params` 为不超过 128 KiB 的 UTF-8 JSON 对象。注册操作必填 `id`、`title`、`method`。注册子项必填 `id`、`title`，可选 `parent`、`method` 和 `actions`。除 `actions` 数组外，各字段均为字符串。宿主从调用中确定插件、主机和工作目录，不接受额外的 `owner`、`folder` 等字段。
- `id`、`parent` 和业务方法名须匹配 `^[a-zA-Z0-9][a-zA-Z0-9._-]{0,63}$`。`method` 必须由本插件在初始化时声明，不能是 `plugin.initialize` 或以 `apla.`、`rpc.` 开头。`title` 长度为 1–64 个字符，不能全是空白，也不能含控制字符、U+2028 或 U+2029。
- 一个插件在一个目录内最多同时保留 64 个操作和子项，分组也计数。单次业务调用最多反调宿主 16 次，含查询、注册和注销。各请求逐条生效，失败时可用原 ID 重试。可以先用 `apla.plugins.list` 确认宿主支持目录注册，再注册一个操作、一个分组、两个子项，共 5 次反调。
- 同一路径在不同主机上分别管理。切换目录会保留各自的入口。关闭目录、断开连接、停用或更新插件后需要重新注册。实现见[注册与清理](../pages/folder_registry.go)、[目录树显示](../pages/folder_tree.go)和[点击与回包](../pages/sidebar_events.go)。

## 双向字节流

**流由 Go 宿主发起，普通插件控制台不能直接调用流。** 只有宿主已有配套调用方时，才适合选择 `stream` 做长连接或自定义二进制通信。插件管理支持安装和启停，流插件不注册方法或侧栏。

~~~json
{"id":"reader","name":"数据读取器","version":"1.0.0","entry":"reader","platform":"linux-amd64","protocol":"stream"}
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

同一插件可能在多个工作区并发运行，进程各自独立，却共享数据目录和日志。按工作区区分缓存，对共享写入加锁。关闭一个工作区只中断该工作区的任务。断开或成功重连会结束原连接上的调用和原始流。常驻插件进程还会收到内核提供的随机连接标识 `APLA_OWNER`，仅用于会话归属管理，不应传给 Agent 或 Shell。会话进程可用[共享运行库](../sdk/pluginworker/worker.go)管理版本锁、心跳、接管、退出与状态记录。参见[插件生命周期](#插件生命周期)。

## 常见问题

先核对「当前内核」，再在**这台机器**查看日志。以 `hello` 为例，在 macOS / Linux 终端执行 `tail -n 40 ~/AplaResearch/Logs/hello.log`，Windows PowerShell 执行 `Get-Content "$HOME\AplaResearch\Logs\hello.log" -Tail 40`。插件运行正常且未向 stderr 写内容时，日志可以为空。若连安装都未成功，优先看桌面提示。

| 现象 | 优先检查 |
| --- | --- |
| 原生主题未出现或暂时恢复默认 | 确认提供主题的主机仍在线、主题已启用，检查 `protocol` 和 `colors`。在插件详情中重新应用 |
| 没有目录操作或分组 | 打开并展开工作目录，确认插件已启用，刷新工作区子项。自行开发时检查 `apla.plugins.list` 和注册回包 |
| 程序安装失败或入口无法启动 | 确认 ZIP 内有唯一的 `plugin.json` 且[层级正确](#zip-包要求)，核对 `entry` 或 `entries` 选中的文件、执行位和[原生格式](#清单与文件要求)。旧脚本包需要重新编译服务端并升版 |
| 提示同版或低版 | 核对已装版本和新包根目录 `plugin.json` 的 `version`。重新发布时提高版本号，并检查实际下载或拖入的 ZIP |
| 连接后找不到本机插件 | 在远端单独安装、启用。确认主机和登录用户，点「重新扫描」 |
| 存储失败或读不到上次的值 | 检查 `scope`、`key`、值大小、当前插件与主机。用 `apla.workspace.current` 核对工作区，区分 `found:false` 和 `value:null` |
| 读取方法失败、EOF 或超时 | 查看内核主机日志。确认 stdout 只有单行协议消息，响应后及时刷新，收到 EOF 后退出 |
| 方法未注册或侧栏没有更新 | 检查 `methods` 拼写，确认新包已更新并启用，再读取方法或刷新侧栏 |
| 反调失败或一直等待 | 检查调用阶段、方法名、回包 ID 和 16 次上限。直接运行 `hostInfo` 时需提供两条宿主响应 |
| 提示插件仍在运行 | 检查其他工作区或窗口是否仍有调用或流占用同一安装包 |
