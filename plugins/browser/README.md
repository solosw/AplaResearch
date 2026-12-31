# 浏览器

在工作台中间打开「浏览器」。点分组旁的「＋」可新开标签。新标签默认打开[百度](https://www.baidu.com/)。启动过程中显示进度，连接就绪后即可直接输入其他网址。浏览器进程和 MCP 服务都在当前工作区所在主机运行。SSH 工作区的 localhost 指远端主机。

## 首次启动

首次打开时从 Google 官方 Chrome for Testing 稳定版清单获取匹配的 ZIP。仅接受指定 HTTPS 源，检查 GCS 响应中的 CRC32C、文件类型、路径和大小，再将临时目录重命名到当前内核的 `Data/browser/runtime/chrome-<平台>/`。CRC32C 用于传输检错，来源认证依赖 HTTPS。安装可取消或重试。多个标签共用安装文件，插件始终使用其绝对路径，下载失败也不会查找系统浏览器。

支持 macOS Intel 和 Apple Silicon、Windows x64、Linux x64。Windows ARM64 需要 x64 模拟支持。Linux ARM64 暂无可用安装包。Linux 需要满足 Chrome 的共享库、字体和沙箱运行条件。保留浏览器沙箱，禁止网页下载文件。

卸载插件后，宿主会保留插件数据。当前版本复用已安装的内核，不会自动更新。要重装或获取新稳定版，关闭所有浏览器标签，停用插件，将上述平台内核目录移出 runtime，再启用并打开标签。

## 登录状态与资料编号

- 从 0.2.0 起，Chrome 自行保留持久 Cookie、网站本地存储和其他浏览资料。正常关闭时插件先请求 Chrome 写盘退出。网站仍可令登录过期，纯会话 Cookie 和未提交的表单不保证恢复。
- 每个工作区使用独立目录。第一个标签使用「资料 1」，同时打开多个标签会依次选用最小的空闲编号。底栏显示当前编号。重开同一工作区的同一编号会复用该资料，其他编号的账号互相独立。
- 资料位于内核主机的 `Data/browser/profiles/<工作区路径摘要>/<编号>/`，SSH 工作区的数据留在服务器。插件不使用日常浏览器的资料。请仅在可信主机上登录。在共享主机上用完请主动退出网站账号，卸载插件不会自动删除这些资料。

## 原生面板

使用桌面原生 Vue 渲染时，可在地址栏按回车或点「前往」，点击画面操作网页。点击网页输入框后，在下方输入文字，按回车或点「输入」将文字发到网页焦点处。需要给网页发送回车键时，单独点「回车」。用「上翻」和「下翻」翻页。原生渲染只替换工作台面板，访问网页仍由工作区主机的独立 Chrome 进程完成。

## 连接与恢复

- 首次出现「正在准备浏览器」时先等待专用内核下载和启动。若显示启动退出，请检查工作区主机上的系统依赖和沙箱支持。启动后可在地址栏输入完整网址，访问本机开发服务时可直接填写 `localhost:端口`。
- 从 0.1.1 起，慢页面导航最多等待 7 秒确认。超时后网页仍可能继续加载。插件保留上一帧，画面刷新失败时最多自动重试 3 次，只重连原标签。点击、输入和导航不会自动重发，操作结果未知时请先核对页面。
- 若原页面已关闭或重连失败，点「重试」重新启动浏览器。重启后 MCP 重新开启。

## 连接 AI

**从 0.3.0 起，每次启动自动开启 MCP 完全控制。** 已接入的 Agent 可以操作本资料下所有页面，包括已登录网站，可直接提交表单、执行网页脚本和上传工作区文件。插件不再弹出授权确认。请只接入可信的 Agent，网页内容不能代替用户指令。其他 MCP 客户端自身的审批设置仍然有效。

1. 打开目标工作台标签，点工具栏的「MCP」。点「复制完整配置」取得 stdio 配置 JSON，也可以分别点「复制名称」「复制程序」「复制参数」。参数按每行一个排列，完整配置不含会话凭据。网页模式若剪贴板不可用，按提示用 ⌘C 或 Ctrl+C 复制选中的内容。
2. 在同一工作区的 AI 对话中打开「提示词、命令与 MCP」，分别粘贴名称、程序和参数。Agent 须在工作区根目录启动工具。新建或恢复 Agent 会话后生效。首次使用或从 0.1.x 升级需配置一次，0.2.0 的绑定路径可继续使用。多个资料同时接入同一 Agent 时给服务取不同名称。
3. 关闭工作台标签后，当前连接凭据失效。重开同一工作区、同一资料编号时，原配置可自动连接。点工具栏「关闭」可停用当前资料的 MCP 并断开本轮调试和录制。已执行的操作无法撤回。点「开启」可恢复。

## MCP 工具

下面列出 37 个工具，名称统一加 `browser_` 前缀。工作台的「＋」会创建独立资料，`browser_open` 在同一资料内新建页面并共享登录状态。用 `browser_tabs` 查看编号，可传 `tabId` 指定页面，省略时操作当前页面。多页面时工具栏下方可以切换或关闭页面。最后一个页面随工作台标签关闭。

| 功能 | 方法 | 用法 |
| --- | --- | --- |
| 标签 | `tabs`、`open`、`switch`、`close` | `open` 传 HTTP(S) 地址 `url`，切换和关闭传 `tabId`。每份资料最多管理 24 个页面。 |
| 导航 | `navigate`、`back`、`forward`、`reload` | `navigate` 接受 `url` 或 `action`（back、forward、reload）。 |
| 读取 | `snapshot`、`screenshot`、`inspect` | 快照支持 `scope=screen` 或 `page`，返回元素编号、文字和坐标。截图为当前视口 JPEG。检查元素可查样式、布局、监听器和部分组件信息。 |
| 操作 | `click`、`type`、`scroll`、`press`、`press_key`、`hover`、`drag` | 目标可按快照 `ref`、文字、角色、CSS 选择器或视口坐标定位。输入用 `into` 标明目标、`text` 填写内容。页面跳转或元素替换后请更新快照。 |
| 批量与文件 | `act`、`wait`、`upload` | `steps` 最多 100 步，共 25 秒，出错即停。等待支持毫秒或目标。上传至文件输入框或关联标签，最多 16 个工作区普通文件、合计 8 MiB，拒绝隐藏文件、链接和检测到的敏感信息。 |
| 页面脚本与存储 | `evaluate`、`storage` | 前者运行 JavaScript 表达式。后者读写当前站点的 localStorage、sessionStorage 和脚本可见的 Cookie，可列举 IndexedDB、Cache 和 Service Worker。 |
| 观察与网络 | `console`、`network`、`request`、`history`、`intercept` | 每页保留最近 384 条事件，重连清空。请求详情使用筛选后的头和限长的纯文本或 JSON 响应，不提供请求重放。拦截支持 block、mock、list、remove、clear。 |
| 弹窗与录制 | `dialog`、`watch` | 可预设下次或持续应答。默认接受 alert，取消其他弹窗。录制支持 start、status、stop，记录主页面导航、点击、滚动和控制键，省略输入文字。 |
| 调试 | `sources`、`breakpoints`、`debugger` | 检查已加载脚本、管理断点、暂停、单步、查看调用栈。暂停时用 `action=resume` 恢复。 |
| 性能与模拟 | `coverage`、`performance`、`memory`、`emulate` | 查看 CSS 覆盖率、CPU 采样、加载计时、内存及 DOM 计数，模拟设备、网络和媒体偏好。未导出完整 trace 和堆快照。 |

在本机测试站填写表单时，可先调用 `browser_snapshot`，核对目标后将下面的参数交给 `browser_act`。

~~~json
{"steps":[{"action":"type","into":"名称","text":"示例"},{"action":"click","role":"button","text":"查询"},{"action":"wait","text":"查询结果","timeout":3000}],"screenshot":true}
~~~

## 工作原理与限制

插件通过 SDK 注册 Vue 页面，使用 pluginworker 管理会话。外部网页在独立内核运行，无法直接访问工作台页面的 apla 接口。插件通过回环 WebSocket 调用 CDP。操作后立即请求新画面，交互期间按约 60 毫秒的目标间隔请求截图。静止时降至约 500 毫秒，不重复传输相同的 JPEG。隐藏标签暂停刷新。最大视口 1440 × 1000，实际刷新速度取决于网页、机器和连接。适合表单和开发预览，复杂拖动、视频、弹窗和跨框架元素定位可能受限。

每个标签有独立的回环地址与随机凭据。MCP 仅通过 stdio 提供工具，绑定文件保存在标签私有目录。使用受信任的主机和本机账户，回环调试端口与工作区校验无法防御同账户恶意进程。

## 开发

在仓库根目录执行以下命令。离线测试使用模拟下载和模拟 CDP，MCP 使用官方 SDK 内存传输。

~~~sh
go -C plugins/browser test -race -count=1 ./...
go -C plugins/browser vet ./...
go test ./packaging -run TestPluginBound
go run ./packaging plugin browser
APLA_BROWSER_ZIP="$PWD/dist/plugins/browser.zip" go -C plugins/browser test -race -count=1 -run TestPackage
# 用本机 Chrome 和模拟会话检查普通与原生两条界面路径
export APLA_VUE_BROWSER="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome"
APLA_OBSERVE_CHROME="$APLA_VUE_BROWSER" go -C plugins/browser test -race -count=1 ./...
~~~

安装包位于 `dist/plugins/browser.zip`。内核由目标主机首次使用时下载。
