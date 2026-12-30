# AplaResearch 内部插件与界面注册

## 开发需要哪些文件

给桌面增加一个随应用发布的功能，只要写 Go 代码并在窗口创建时调用它。要做能通过「安装插件」独立分发的程序，请看[外部插件必备文件](external-plugins.md#开发和安装需要哪些文件)。两种方式都可以在工作台和设置中添加控件。

| 目的 | 必须准备 | 可选 |
| --- | --- | --- |
| 内置 Go 功能 | 一段注册代码和窗口启动时的一次调用。下面把代码放进 `cmd/aplaresearch/notes.go`，在已有的 `cmd/aplaresearch/main.go` 接入 | 自定义 Gio 控件、测试、运行时用到的资源。已有项目共用根目录的 `go.mod` 和 `go.sum` |
| VS Code 颜色主题 | 独立主题 JSON/JSONC，或带 `package.json` 和配色文件的主题包。见[导入和制作说明](external-plugins.md#导入-vs-code-颜色主题) | 在「外观」导入，无需注册界面 |
| 原生工作台主题 | 一份声明 `protocol: "theme"` 和 `colors` 的 `plugin.json`，所有平台共用。见[原生主题和配色字段](external-plugins.md#安装原生主题) | 可添加说明文字。无需可执行程序、平台、侧栏或注册调用 |
| 外部可执行插件 | 包根部的 `plugin.json` 和符合[内核平台要求](external-plugins.md#清单与文件要求)的原生二进制程序。JSON-RPC 和 `stream` 服务端均须独立运行，无需其他语言环境 | 网页可携带完整 HTML 构建产物或 Vue 模块。完整 Go 源码、清单和打包命令见[问好插件](external-plugins.md#开发和安装需要哪些文件) |

内置 Go 页面随桌面应用编译，修改后要重新构建应用。运行时不加载 `.go` 源码，无需单独安装内置页面。主题只提供配色数据。桌面的「插件管理」只列外部包和它们提供的业务方法。内置服务的调用方式在本文和[外部插件指南](external-plugins.md)中查阅。

## 用 Go 添加标签页、按钮和设置

在项目根目录下新建 `cmd/aplaresearch/notes.go`。先注册按钮要打开的视图，再注册指向它们的按钮。示例同时演示中间标签页、右栏、底部面板、侧栏、工具栏、状态栏和设置。

~~~go
package main

import "aplaresearch/pages"

func registerNotes(d *pages.Desktop) error {
	const owner = "notes"
	items := []struct {
		region pages.UIRegion
		item   pages.UIItem
	}{
		{pages.UITab, pages.UIItem{ID: "list", Title: "笔记", Text: "第一篇笔记"}},
		{pages.UIRight, pages.UIItem{ID: "detail", Title: "笔记详情", Text: "已载入 1 篇"}},
		{pages.UIBottom, pages.UIItem{ID: "log", Title: "笔记日志", Text: "加载完成"}},
		{pages.UISettings, pages.UIItem{
			ID: "display", Title: "笔记外观", Text: "调整列表的显示方式",
			Fields: []pages.SettingField{
				{ID: "dates", Title: "显示日期", Type: "toggle", Default: "true"},
				{ID: "prefix", Title: "标题前缀", Type: "text"},
				{ID: "density", Title: "行间距", Type: "select", Options: []string{"标准", "紧凑"}},
			},
		}},
		{pages.UISidebar, pages.UIItem{ID: "open", Title: "查看笔记", Target: "list"}},
		{pages.UIToolbar, pages.UIItem{ID: "options", Title: "笔记外观", Target: "display"}},
		{pages.UIStatus, pages.UIItem{ID: "count", Title: "1 篇笔记", Target: "log"}},
	}
	for _, entry := range items {
		if err := d.RegisterUI(owner, entry.region, entry.item); err != nil {
			return err
		}
	}
	return nil
}
~~~

在 [cmd/aplaresearch/main.go](../cmd/aplaresearch/main.go) 的 `run` 函数中，保留已有的 `pages.New` 与 `defer desktop.Close()`，紧接着插入这段代码，位置在 `var ops op.Ops` 之前。

~~~go
if err := registerNotes(desktop); err != nil {
	return err
}
~~~

从项目根目录运行 `go run ./packaging app`，启动 `dist/` 下新生成的应用。点左侧「查看笔记」打开中间页，关闭标签后再点可以重开。右栏选「笔记详情」查看计数。点状态栏「1 篇笔记」展开底部日志，再点折叠。点顶部「笔记外观」或在设置中搜索「行间距」可打开同一分类。

示例的笔记内容是固定文本。要让设置影响内容，在生成内容时调用 `d.SettingValue("notes", "display", "dates")`，处理返回的错误和字符串值，再用原 ID 注册更新后的文本。需要随每帧变化时可改用 `Draw`。

### Go 方法

在 Gio 窗口的事件循环所在 goroutine 调用，避免每一帧重复注册。`owner` 是内置功能的稳定标识，示例使用 `notes`。函数签名和校验规则见 [plugin_ui.go](../pages/plugin_ui.go)。

| 方法 | 作用 |
| --- | --- |
| `d.RegisterUI(owner, region, item) error` | 注册一项或刷新同一区域、同一 ID 的已有项。新标签加入标签栏，保留当前焦点 |
| `d.OpenUI(owner, id) error` | 打开标签、面板或设置分类。传入目标视图 ID，例如 `list` |
| `d.CloseUI(owner, id)` | 隐藏指定视图，保留注册和按钮 |
| `d.UnregisterUI(owner, id)` | 注销指定项，注销视图也会移除指向它的按钮。Go 调用可传空 ID 移除该 owner 的全部项 |
| `d.SettingValue(owner, section, field) (string, error)` | 读取已注册字段的已保存值或默认值，未知分类或字段返回错误 |

内置代码可用 `Draw func(pages.C, *pages.Desktop) pages.D` 自行绘制视图，和视图的 `Text` 二选一。设置分类也能用 `Draw` 代替 `Fields`，自绘控件自行管理数据。按钮在 `Target` 和 `OnClick func(*pages.Desktop)` 中选择一种。外部插件通过下文的宿主方法传递数据或页面模块，不能直接传入 Go 回调。

## 外部插件如何注册界面

先安装并启用 JSON-RPC 插件，打开工作区。在处理已声明的业务方法时向标准输出逐行发送请求，每发一条就从标准输入读一条回复，核对请求 ID 并处理错误。完成后再回复原业务调用。初始化阶段和 `stream` 插件不能反调，主题包不运行进程。桌面「请求参数」只填业务方法的参数。可参照[终端插件的页面注册](../plugins/terminal/main.go)和[安装步骤](external-plugins.md#第一次使用文件插件)。

例如，先创建笔记页，再通过侧栏按钮打开。下表中的 `id` 是控件标识，外层 `jsonrpc` 消息中的 `id` 只用于配对请求和回复。以下四行按插件发送、宿主回复交替排列。

~~~jsonl
{"jsonrpc":"2.0","id":"r1","method":"apla.layout.registerTab","params":{"id":"list","title":"笔记","text":"第一篇笔记"}}
{"jsonrpc":"2.0","id":"r1","result":{"ok":true}}
{"jsonrpc":"2.0","id":"r2","method":"apla.layout.registerSidebarButton","params":{"id":"open","title":"查看笔记","target":"list"}}
{"jsonrpc":"2.0","id":"r2","result":{"ok":true}}
~~~

### 七个注册位置和两个管理方法

| 位置或操作 | Go 区域或方法 | 外部反调方法 | `params` 示例 |
| --- | --- | --- | --- |
| 中间标签页 | `pages.UITab` | `apla.layout.registerTab` | `{"id":"list","title":"笔记","text":"第一篇笔记"}` |
| 原生文件编辑器 | 仅 `pages.UITab` | `apla.layout.registerPage` | `{"id":"files","title":"文件","kind":"editor","open":true}`，见[文件方法](#注册原生文件编辑器) |
| [HTML 构建产物](#加载编译后的-html-页面) | `left`、`tab`、`right`、`bottom`、`settings` | `apla.layout.registerPage` | `{"id":"stats","title":"统计","kind":"html","entry":"dist/index.html","open":true}` |
| [Vue 交互页面](#在工作台中嵌入-vue-页面) | `left`、`tab`、`right`、`bottom`、`settings` | `apla.layout.registerPage` | `{"id":"detail","title":"详情","entry":"detail.js","source":"export default {template:'<p>详情</p>'}","open":true}`，见 [ACP](../plugins/acp/) |
| 右侧面板 | `pages.UIRight` | `apla.layout.registerRightPanel` | `{"id":"detail","title":"笔记详情","text":"已载入 1 篇"}` |
| 底部面板 | `pages.UIBottom` | `apla.layout.registerBottomPanel` | `{"id":"log","title":"笔记日志","text":"加载完成"}` |
| 设置分类 | `pages.UISettings` | `apla.settings.registerSection` | `{"id":"display","title":"笔记外观","fields":[{"id":"dates","title":"显示日期","type":"toggle","default":"true"}]}` |
| 侧栏按钮 | `pages.UISidebar` | `apla.layout.registerSidebarButton` | `{"id":"open","title":"查看笔记","target":"list"}` |
| 顶部工具栏按钮 | `pages.UIToolbar` | `apla.layout.registerToolbarButton` | `{"id":"options","title":"笔记外观","target":"display"}` |
| 底部状态栏项 | `pages.UIStatus` | `apla.layout.registerStatusItem` | `{"id":"count","title":"1 篇笔记","target":"log"}` |
| 读取设置 | `SettingValue` | `apla.settings.getValue` | `{"id":"display","field":"dates"}` |
| 注销 | `UnregisterUI` | `apla.layout.unregister` | `{"id":"list"}` |

注册和注销成功返回 `{"ok":true}`，读取设置返回形如 `{"value":"true"}` 的对象。外部注销必须指定 ID，重复注销同一 ID 也成功。需要启用后立即可见、点击时再运行插件的入口时，使用[清单中的侧栏入口](external-plugins.md#侧栏按钮与文件夹子项)。动态按钮直接打开已注册的目标。

### 注册原生文件编辑器

先按[文件插件入门](external-plugins.md#第一次使用文件插件)安装试用。这个页面分两处编译。

- **桌面**用 `make app` 或 `go run ./packaging app` 编译 Gio 控件，包括[中间页与文件标签](../pages/code_page.go)、[文件树](../pages/file_tree.go)、[gvcode v0.8.2 编辑器与补全](../pages/code_syntax.go)和[查找替换](../pages/code_find.go)。新增或修改这些控件需要重新编译桌面。
- **插件**用 `make files` 或 `go run ./packaging files` 把[请求处理](../plugins/files/main.go)、[目录操作](../plugins/files/files.go)、[文本读写](../plugins/files/text.go)和[搜索](../plugins/files/search.go)编进原生程序。将 `dist/plugins/files.zip` 直接拖到「设置 → 插件管理」页面，核对预览中的 `files`、版本和目标内核，再确认安装。插件与桌面之间只传协议数据，不动态加载 Go 源码或传递 Gio 控件。

在 JSON-RPC 插件清单中声明 `"editor":true`，启用并打开工作区后，桌面会固定一个以插件 ID 命名的原生编辑器，调用 `<插件ID>.list` 列出工作目录。见[文件插件清单](../plugins/files/plugin.json)。其他插件也可以通过下面的请求注册编辑器。第二行是宿主的确认。

~~~jsonl
{"jsonrpc":"2.0","id":"files-page","method":"apla.layout.registerPage","params":{"id":"files","title":"文件","kind":"editor","open":true}}
{"jsonrpc":"2.0","id":"files-page","result":{"ok":true}}
~~~

`kind:"editor"` **仅支持中间标签页**，省略 `region` 或填 `tab`。`open:true` 请求立即打开。不要传 Vue 的 `entry`、`source` 或 `methods`。**注册页面的插件自己提供下表中的编辑器方法**。方法前缀使用注册方的插件 ID，和页面 ID 无关。下表示例的插件 ID 是 `files`。这些调用不占宿主反调次数。

| 方法 | `params` 示例 | 成功时的 `result` 示例 |
| --- | --- | --- |
| `files.identify` | `{"paths":["notes.txt"]}`，Files 1.5.0 起提供 | `{"items":[{"path":"notes.txt","name":"notes.txt","kind":"file","size":42,"mime":"text/plain"}]}` |
| `files.list` | `{"path":""}` 列出根目录，子目录传相对路径 | `{"entries":[{"name":"demo.go","dir":false}],"changes":true,"decorations":{"demo.go":{"tone":"modified","badge":"M"}}}` |
| `files.openChanges` | `{"path":"demo.go"}`，传空字符串查看整个工作区 | `{"ok":true}`，提供方通过 `apla.layout.registerPage` 打开变更页 |
| `files.read` | `{"path":"demo.go"}` | `{"text":"package demo","revision":"…"}` |
| `files.write` | `{"path":"demo.go","text":"package app","revision":"…"}` | `{"revision":"…"}`，返回写入后的版本 |
| `files.create` | `{"path":"new.go","dir":false}` 新建空文件，建目录时传 `true` | `{"ok":true}` |
| `files.paste` | `{"path":"new.go","destination":"src","cut":false}`，目标目录为空字符串表示根目录，剪切时传 `true`。插件负责处理重名并返回最终路径 | `{"path":"src/new.go"}` |
| `files.copy` | `{"path":"new.go","to":"src/new.go"}`，复制文件或目录树，目标父目录须存在，目标不能已存在。文件插件 1.1.0 起支持 | `{"ok":true}` |
| `files.rename` | `{"path":"new.go","to":"main.go"}`，可在同一文件系统内跨目录移动，目标不能已存在 | `{"ok":true}` |
| `files.delete` | `{"path":"main.go"}`，只删文件或空目录 | `{"ok":true}` |
| `files.search` | `{"query":"app"}`，区分大小写的字面搜索 | `{"matches":[{"path":"demo.go","line":1,"column":9,"text":"package app"}],"truncated":false}` |

本机与 SSH 远端使用同一协议。所有文件方法都要求已打开工作目录。插件以所在内核提供的 `APLA_WORKSPACE` 为根，`path` 和 `to` 只传用 `/` 分隔的相对路径。搜索结果的行、列从 1 开始，列按 Unicode 码点计数。`truncated:true` 表示只返回部分结果。[文本和搜索限制](external-plugins.md#快捷键与使用范围)同样适用于远端。

文件树的 `entries` 只表示名称和类型。可选的 `decorations` 按当前目录直属子项名称索引。`tone` 可取 `added`、`modified`、`deleted`、`conflict` 或 `ignored`。可选 `badge` 为 `A`、`M`、`D`、`R`、`U` 或 `!`。目录状态由提供方汇总。缺少装饰时清除旧颜色，保留选择和折叠状态。

根目录返回 `changes:true` 表示实现了 `<插件ID>.openChanges`，桌面才显示树顶入口和有标记且未忽略文件的右键入口。该提供方应接受根目录 `list` 的可选 `refresh:true` 以绕过缓存。桌面在保存后及文件树可见时约每 15 秒按需重读可见行的目录标记。所有调用绑定当前工作区、提供方和版本。旧提供方仍可只返回 `entries`。跨插件打开页面须走[固定标签公开注册](external-plugins.md#固定中间标签与公开注册)。

表中的 `…` 代表实际版本值。写入已有文件时传完整正文和最近一次读取或保存返回的 `revision`。示例插件按原始字节（含 BOM）计算 SHA-256，提交前再次核对版本。遇到冲突先保留编辑内容，重新读取并合并，再用新版本保存。

### 加载编译后的 HTML 页面

Vue、其他前端框架和纯 HTML 可以共用 `kind: "html"`。桌面只在网页首次显示时启动该页的本地服务和 WebView。安装、启用、注册未显示的页面，以及只使用 Go 原生控件、设置表单和编辑器都不会启动网页。编辑器中的 Markdown 预览会在打开时使用 WebView，返回源码后释放。预览只接受当前草稿生成的链接编号。工作区相对路径交给同一编辑器的文件提供方，网页通过 `workdocument.OpenURL` 在本机逐次确认。HTML 和 Vue 页面可声明并调用 [`workspace.openURL`](external-plugins.md#申请工作区文档和-ssh-通道)。该方法仅由桌面处理，关闭页面、替换插件或工作区绑定失效后旧授权不可复用。

系统打开文档的接口无法选中编辑器标签、定位行列或展开目录。页面可通过 [`workspace.openEditor`](external-plugins.md#申请工作区文档和-ssh-通道) 在活动工作区内定位。桌面按绑定和版本异步调用唯一编辑器的 `identify`，回到窗口线程复核页面、工作区和编辑器，再复用原标签及草稿。独立窗口可通过本机页面的 `workspace.editorBridge` 获取限于定位的地址。两个方法只供声明过的页面调用，不属于内核 RPC。原有 `workspace.openDocument` 仍保留系统确认。

在插件包根目录放置 `dist/index.html` 和相邻的 `dist/assets/`。也可把多个独立入口放在 `static/` 的不同子目录中。Vite 构建时设置 `base: './'`，或执行 `vite build --base=./`。所有资源都使用相对路径，包含懒加载的模块和 CSS 引用的字体。把 Vue 运行时一起打包，并让应用自行挂载。宿主不会再加载一份 Vue。

JSON-RPC 插件在处理侧栏点击等请求时发送以下一行，然后等待同一 ID 的回复。

~~~json
{"jsonrpc":"2.0","id":"show-ui","method":"apla.layout.registerPage","params":{"id":"dashboard","title":"仪表盘","kind":"html","region":"right","entry":"dist/index.html","methods":["dashboard.load"],"open":true}}
~~~

独立的单文件 HTML 也可直接通过 `source` 传入。此时不要填写包内路径，整行 JSON-RPC 消息含换行最多 1 MiB。

~~~json
{"jsonrpc":"2.0","id":"show-count","method":"apla.layout.registerPage","params":{"id":"count","title":"计数器","kind":"html","source":"<!doctype html><button id='count'>0</button><script>const b=document.getElementById('count'); b.addEventListener('click',()=>b.textContent=Number(b.textContent)+1)</script>","open":true}}
~~~

- HTML 与 Vue 模块共享下表中的区域、方法白名单、拖放、保活和主题接口。入口以 `.html` 结尾时可省略 `kind`。设置页的 `settings.page` 可以返回相同的页面参数，指定 `region: "settings"` 并省略 `open`。
- 宿主在应用脚本之前提供 `window.apla`。上例仪表盘可以用 `await apla.call('dashboard.load', {})` 取得本插件的数据。主题变量可直接用于 CSS，页面布局和字体由应用自行设置。
- 包内 HTML 入口须为 UTF-8，单个文件最大 16 MiB。只提供入口所在目录及其子目录内的 JS、MJS、CSS、图片和字体，具体扩展名见[资源校验](../sdk/webasset/asset.go)。不允许上级路径、符号链接、隐藏文件或配置目录。禁止加载外部脚本、外部网络请求、iframe、Worker、动态求值和内联事件属性。可使用内联脚本与 `addEventListener`。
- 本机和 SSH 均从当前工作区绑定的内核读取已启用插件的指定版本。打包入口只需传路径，静态文件通过独立流按需获取。升级时先更新桌面和配套内核，再安装插件。若要自动同步到远端，请提升插件版本并重新连接。

### 在工作台中嵌入 Vue 页面

[ACP 对话](external-plugins.md#让文件编辑器和-ai-对话并排显示)使用 `apla.layout.registerPage`。自己的 JSON-RPC 插件也能用相同的接口。以下是一条可直接由插件在处理 `sidebar.activate` 时写到标准输出的消息。发送后换行并刷新，等待相同 ID 的成功响应，再返回原侧栏调用的结果。

~~~json
{"jsonrpc":"2.0","id":"show-counter","method":"apla.layout.registerPage","params":{"id":"counter-right","title":"计数器","region":"right","open":true,"entry":"counter.js","source":"export default {data(){return {n:0}},template:'<button @click=\"n++\">已点击 {{n}} 次</button>'}"}}
~~~

| `region` | 显示位置 | 同时使用时的行为 |
| --- | --- | --- |
| `left` | 左侧面板 | 在左栏顶端切换插件和工作区列表 |
| `tab` 或省略 | 中间标签 | 选中该标签，其他标签保留 |
| `right` | 右侧面板 | 可与中间的文件编辑器并排使用 |
| `bottom` | 底部面板 | 点标题折叠，再点展开 |
| `settings` | 设置页 | 直接注册时出现在设置导航中，也可从所属插件的详情访问 |

- `open:true` 会立即选中当前工作区的目标页面。省略时只注册。同一区域也可以开多个页面，每个页面使用不同的 `id`。例如用 `counter-right-2` 再发一次上例，会出现第二个独立计数器。重用相同区域和 ID 时，保持入口、源码、类型、方法列表、`background` 和 `sshMethod` 不变即可复用已挂载的页面。
- Vue 模块的 `entry` 是以 `.js` 结尾的文件名。桌面执行的是 `source` 里的模块内容。需要调用插件时，在 `methods` 数组列出允许的方法名，在页面中用 `await apla.call('chat.info', {})` 这样的形式调用本插件。此例的计数器只使用 Vue 本地状态。
- 长时间运行的进程可以用 `const release = await apla.keepAlive?.('terminal.ping', {session}, 'terminal.close')` 注册保活。两个方法都要列入 `methods`，每页最多 8 项，整个请求不超过 8 KiB。桌面每 30 秒在页面原属工作区调用一次心跳，即使 WebView 暂停了计时器。心跳应只检查并续期已有会话，不读取输出或重建进程。返回布尔值 `false` 会结束保活，临时错误会在下次重试。
- JSON-RPC 插件通过清单 `"groupMethod":"<插件ID>.open"` 声明分组标签，不能同时声明 `editor:true`。首次打开或点「＋」时，桌面用 `{}` 调用该方法。插件用不同 ID 注册 `region:"tab"` 页面，桌面按插件和工作区分组，恢复上次选中的子标签。
- 子标签在 `methods` 中声明 `<插件ID>.badge` 后，可通过 `apla.call` 上报 `increment`（0 到 100）、`state`（`running`、`done` 或 `failed`）或 `reset:true`。例如[终端](../plugins/terminal/page.js)自己统计输出换行并判断退出状态。
- HTML 或 Vue 页面注册时声明 `background:true` 且有活动保活时，关闭中间、右侧或底部标签会转入工作区的「后台任务」，继续保留原视图和保活。用户选择「结束」或页面被销毁时，宿主会尝试调用关闭方法，并传入相同的参数。插件自行结束进程后可执行 `await release?.()` 注销保活，此时宿主不再发送关闭请求。进程仍需实现失联后的超时清理。
- macOS 使用 WKWebView，Windows 使用 WebView2。嵌入视图禁用浏览器默认右键菜单，页面仍可通过 `contextmenu` 事件实现自己的菜单。每个页面都有独立视图，切换同一工作区的标签或折叠底部面板不会清空计数。Windows 缺少运行时或初始化失败时可用浏览器打开。切换工作区会保留各自的页面实例。关闭普通标签或工作区、停用插件或注销页面会断开相应页面服务，需要持久化的内容请提前保存。后台页面的 SSH 重连条件见[插件生命周期](external-plugins.md#插件生命周期)。
- 只改已有页面的标题时，调用 `apla.layout.updatePage`，传 `{"id":"counter-right","title":"第二轮计数"}`。该接口仅操作本插件在当前工作区的页面，返回 `{"ok":true}`。页面不存在时不会新建，已打开的页面保留当前选中状态和内容。

### 为左中右三栏注册拖拽事件

在 `apla.layout.registerPage` 中选 `left`、`tab` 或 `right`，事件中的 `region` 分别为 `left`、`center`、`right`。每个插件页面可独立注册多个监听器。宿主只把拖拽投递给当前工作区指针下可见的页面。以下 Vue 组件可直接作为上例的页面源码，列出本次拖入的文件或目录。

~~~js
export default {
  data: () => ({ hovering: false, names: [], stopDrag: null }),
  mounted() {
    this.stopDrag = apla.onDrag?.(event => {
      const { phase, types, items, files } = event
      this.hovering = types.includes('Files') && (phase === 'enter' || phase === 'over')
      if (!types.includes('Files')) return false
      if (phase === 'drop') this.names = (items ?? files ?? []).map(f => f.path ?? f.name)
      return true
    })
  },
  beforeUnmount() { this.stopDrag?.() },
  template: '<div>{{ hovering ? "松开以查看文件" : names.join("、") }}</div>'
}
~~~

- `phase` 包括 `enter`、`over`、`leave`、`drop` 和 `cancel`。跨栏时先离开旧页面，再进入新页面。移动事件可能合并。在离开、取消或放下时清理高亮。坐标 `x`、`y` 相对于页面左上角。
- 从文件树或编辑器文件标签拖出时，`source` 为 `workspace`。原生区域接收系统文件时为 `system`。宿主等到放下才调用编辑器所属插件的 `<插件ID>.identify`，成功后通过 `items` 投递元数据。系统拖入优先使用目标编辑器，缺少明确目标时要求工作区只有一个可用提供方。插件按需使用相对路径。识别失败或等待期间目标已切换时取消投递。浏览器单独打开的页面收不到宿主的工作区拖拽。
- `files.identify` 按输入顺序识别 1 至 64 个工作区相对路径或内核本机的工作区内绝对路径。遇到越界路径、符号链接或特殊文件会拒绝整批。识别只查元数据，MIME 根据扩展名推断。目录返回 `kind: "directory"` 和 `mime: "inode/directory"`。SSH 工作区请从远端文件树拖出，宿主不会把本机系统路径发到远端。
- WebView 的原生 DOM 拖放使用 `source: "browser"`。可检查 `types`、`dataTransfer`，放下时读取 `files` 中的浏览器 File 对象，不依赖本机绝对路径。同步返回 `true` 表示接收浏览器事件。宿主投递为异步通知，Vue 处理函数自行过滤不需要的内容。
- Go 内置插件在 `pages.UILeft`、`pages.UITab` 或 `pages.UIRight` 注册 `UIItem.OnDrag func(pages.DragEvent) bool`。在进入和移动时返回 `true` 允许放下，在 `drop` 处理 `Items`。回调在窗口线程运行，请将耗时操作移到后台。

### 提供插件设置页

要让用户点击插件卡片时直接看到自己的 HTML 或 Vue 页面，在 JSON-RPC 插件的 `plugin.json` 中加入以下字段，保留原有 ID、版本和入口。

~~~json
{
  "settingsPage": true,
  "usage": "打开工作区。\n在设置中检查连接。",
  "usageEn": "Open a workspace.\nCheck the connection in Settings."
}
~~~

在 `plugin.initialize` 返回的方法列表里加入 `settings.page`。用户已启用插件并打开工作区后，首次进入详情中的「设置」时，桌面调用此方法，参数为 `{"language":"zh-CN"}` 或 `{"language":"en"}`。浏览列表只读取清单。返回值示例如下，使用与 `apla.layout.registerPage` 相同的页面格式，必须指定 `region: "settings"`，省略 `open` 或设为 `false`。

~~~json
{"id":"preferences","title":"连接设置","region":"settings","entry":"settings.js","source":"export default {template:'<p>连接由当前工作区管理。</p>'}","methods":[]}
~~~

桌面只在插件详情中挂载这个页面。为不同语言保持相同的页面 ID，切换语言后宿主会重新请求模块。需要读写配置时，在 `methods` 中列出本插件允许页面调用的方法，并用 `apla.call` 调用。实例见 [AI 对话的页面返回值](../plugins/acp/main.go)和 [Agent 编辑表单](../plugins/acp/settings.js)。页面按工作区和插件隔离，保存范围由插件自己的存储实现决定。

简单开关、文本或选项也可以用 `apla.settings.registerSection` 注册。已注册的表单会显示在所属插件详情中。需要独立设置导航入口时，可在业务调用期间直接反调 `apla.layout.registerPage` 并指定 `region: "settings"`。此时可用 `open: true` 立即打开。

### 让 Vue 页面跟随主题

在组件样式中引用宿主提供的 CSS 变量。将颜色键中的点换成短横线，保留大小写并加上 `--vscode-` 前缀。例如，`sideBar.background` 对应 `var(--vscode-sideBar-background, #e0f5ec)`，逗号后是缺少该变量时的备用色。

[页面宿主](../sdk/vuepage/)随首屏提供配色，收到新配色时更新样式，无需重新挂载组件。需要手动重绘图表时，先读 `document.body.dataset.vscodeThemeKind`，再在 `window` 上监听 `apla-theme-change`。`event.detail.kind` 与 `body` 的主题类名一致，取值为 `vscode-light`、`vscode-dark`、`vscode-high-contrast` 或 `vscode-high-contrast-light`。同一类型下颜色也可能变化，重绘时从 `getComputedStyle(document.documentElement)` 重新读取 CSS 变量。

页面正文、按钮和输入框默认继承工作台的字体、字号和字形。用 `rem` 表示相对于界面字号的大小，默认 `1rem` 是 14px。需要自定义排版时，可读取 `--vscode-font-family`、`--vscode-font-size`、`--vscode-font-weight`、`--apla-font-style`。代码块和终端使用 `--vscode-editor-font-family`、`--vscode-editor-font-size`、`--vscode-editor-font-weight`，保证列宽一致。仅切换字体也会触发 `apla-theme-change`。终端等自行测量文字的组件应重新计算尺寸，不需要重建会话。

调用 `apla.theme()` 可以取得当前 `{kind, colors, font}` 快照。`font` 包含 `family`、`size`、`style`，空字体名表示系统默认，字号范围为 12–22，字形为空字符串、`bold`、`italic` 或 `bold-italic`。`kind` 取值为 `vs`、`vs-dark`、`hc-black` 或 `hc-light`。`colors` 中的键省略 `--vscode-` 前缀，例如 `editor-background`。ACP 的独立 macOS 窗口在启动时使用这份快照，工作台内嵌页面则实时跟随编辑器。

### 工作目录操作与子项

左侧「已打开」中的每个目录都有独立的操作和子项。可查看[完整 JSON 交互和字段要求](external-plugins.md#目录操作与多级子项)。以下五个方法供已启用的 JSON-RPC 插件在打开的工作目录中反调。使用这些方法时，桌面从原调用取得目录和插件身份。

| 方法 | 操作 | `params` 示例 |
| --- | --- | --- |
| `apla.workspace.registerAction` | 在目录旁的「…」中添加命令 | `{"id":"check","title":"检查目录","method":"sidebar.activate"}` |
| `apla.workspace.registerItem` | 添加分组或可点击子项。先注册父项，再在子项中填写 `parent` | `{"id":"workspaceInfo","title":"工作区信息"}`，然后传 `{"id":"path","title":"工作区路径","parent":"workspaceInfo","method":"sidebar.activate"}` |
| `apla.workspace.unregister` | 删除一个操作或一个子项及其后代 | `{"id":"workspaceInfo"}` |
| `apla.workspace.refreshItems` | 当前目录重新查询本插件的 `sidebar.items`。用于动态刷新会话等列表，需要清单声明 `sidebar.folders: true` | `{}` |
| `apla.workspace.clear` | 清空该插件在本目录中动态注册的操作与子项 | `{}` |

以上方法成功时都返回 `{"ok":true}`。每个插件在每个目录最多注册 64 个操作和子项，与标签、按钮等控件分开计数。点击时桌面传入 `kind`（`action` 或 `item`）、`id`、`folder`。要提供重命名、置顶等额外命令，请为可点击子项声明 [actions 菜单](external-plugins.md#给工作区子项添加操作)。收起分组只改变可见性。关闭目录或停用插件会清理对应入口。代码见[目录注册](../pages/folder_registry.go)和[目录树](../pages/folder_tree.go)。

### 字段与设置

- 控件、字段和内置 owner 的 ID 长度为 1–64 个 ASCII 字符。首字符为字母或数字，后续还允许点、下划线和连字符。同一插件的控件 ID 跨区域唯一，同一设置分类内的字段 ID 唯一。
- `title` 和选择项为 1–64 个字符，不能全为空白。标题、选择项、设置说明和单行文本不能含控制字符或换行。视图 `text` 使用 1–65536 字节的 UTF-8 非空白纯文本，可换行、滚动和选择。
- 按钮的 `target` 只能指向本插件已经注册的标签、面板或设置分类。刷新同 ID 的内容不会强行重开已关闭的标签。外部控件标题带插件 ID，以便区分来源。
- 设置分类的 `text` 和字段的 `description` 可省略，各最多 512 个字符。`fields` 包含 1–16 个字段。每个字段必填 `id`、`title`、`type`。用户可以按标题、说明和选项搜索。所有默认值与读取结果均为字符串。

| `type` | 可用值与默认值 | 保存方式 |
| --- | --- | --- |
| `toggle` | `"true"` 或 `"false"`，默认 `"false"` | 切换时保存 |
| `text` | 最多 512 个字符，默认空字符串 | 按回车或点「保存」 |
| `select` | 必填 `options`，含 1–16 个互不重复的选项。`default` 取其中一项，省略时使用第一项 | 选择时保存 |

### 作用范围与移除

每次业务调用最多反调 16 次，所有方法合计。单条界面请求的 `params` 最多 128 KiB，`apla.layout.registerPage` 允许最多 1 MiB，仍要遵守[整行消息的长度限制](external-plugins.md#json-rpc-请求与错误)。每个外部插件在每个工作区会话最多注册 64 个界面控件。宿主根据客户端、会话和插件 ID 确定归属，参数中不要传 `owner`。请求按条生效，后续失败时可用原 ID 重试或逐项注销。

内置注册跟随窗口。外部动态控件跟随工作区会话，切换工作区后分别显示。关闭工作区、断开连接、停用、升级、卸载或重启后需要重新注册。已失效的请求无法恢复旧控件。

设置值保存在桌面账户的 `~/AplaResearch/Config/state.vscdb`。内置和外部插件分开保存，外部还按内核连接和根目录区分。同一内核上的不同工作区共享同一插件的已保存偏好。注销或停用保留配置。若旧值不再适用于新选项，读取时回到默认值。只在这里存放普通偏好，不存密码或令牌。

## 内部服务方法索引

[桌面入口](../pages/desktop.go)用 `pages.Page` 描述六个内置页面，包含 ID、标题、说明以及主视图 `Draw` 和侧栏 `Side`。内核另提供存储服务。插件可以用 `apla.plugins.list` 查询可用服务。[公开方法清单](../pages/host.go)还包括界面、设置和工作目录操作。下表列出常用方法，详见[桌面请求与返回值](external-plugins.md#桌面方法)和[存储参数](external-plugins.md#在自己的插件中调用存储接口)。

| 服务 | 方法 | 用途 |
| --- | --- | --- |
| 工作区 | `apla.workspace.current` | 获取本次调用所属的目录 |
| 布局 | `apla.layout.get` | 查询各栏可见性、宽度和比例 |
| 设置 | `apla.settings.get` | 查询通知静音和启动偏好。读取插件字段用 `apla.settings.getValue` |
| 插件 | `apla.plugins.list` | 列出内置服务及其公开方法和当前内核的外部包 |
| 插件 | `apla.plugins.registerTab` | 向同一工作区的其他插件提交[固定中间标签请求](external-plugins.md#固定中间标签与公开注册) |
| 连接 | `apla.connection.status` | 获取连接状态和远端标记 |
| 连接 | `apla.connection.sshInfo` | 获取可见的活跃 SSH 连接 ID、名称、用户、主机和端口 |
| 连接 | `apla.connection.channel` | 在用户核准的页面调用内申请一次[同版本插件的对等通道](external-plugins.md#申请工作区文档和-ssh-通道) |
| 通知 | `apla.notification.show` | 将 `{"message":"加载完成"}` 发送到通知中心 |
| 存储 | `apla.storage.get`、`apla.storage.set`、`apla.storage.delete`、`apla.storage.keys` | 按插件和 `global` 或 `workspace` 作用域读写数据 |

Go 页面访问外部服务可使用 `Desktop.Call` 或 `Desktop.OpenStream`。这两个操作可能阻塞，应在窗口事件循环之外执行。外部协议见[调用流程](external-plugins.md#反调宿主)和[双向字节流](external-plugins.md#双向字节流)。
