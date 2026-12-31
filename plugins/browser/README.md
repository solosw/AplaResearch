# 浏览器

在工作台中间打开「浏览器」。点分组旁的「＋」可新开标签。每个标签对应独立的浏览器进程和临时用户资料，关闭后会清理资料，登录状态不会保留。浏览器进程和 MCP 服务都在当前工作区所在主机运行。SSH 工作区的 localhost 指远端主机。

## 首次启动

首次打开时从 Google 官方 Chrome for Testing 稳定版清单获取匹配的 ZIP。仅接受指定 HTTPS 源，检查 GCS 响应中的 CRC32C、文件类型、路径和大小，再将临时目录重命名到当前内核的 `Data/browser/runtime/chrome-<平台>/`。CRC32C 用于传输检错，来源认证依赖 HTTPS。安装可取消或重试。多个标签共用安装文件，插件始终使用其绝对路径，下载失败也不会查找系统浏览器。

支持 macOS Intel 和 Apple Silicon、Windows x64、Linux x64。Windows ARM64 需要 x64 模拟支持。Linux ARM64 暂无可用安装包。Linux 需要满足 Chrome 的共享库、字体和沙箱运行条件。保留浏览器沙箱，禁止网页下载文件。

卸载插件后，宿主会保留插件数据。当前版本复用已安装的内核，不会自动更新。要重装或获取新稳定版，关闭所有浏览器标签，停用插件，将上述平台内核目录移出 runtime，再启用并打开标签。

## 原生面板

使用桌面原生 Vue 渲染时，可在地址栏按回车或点「前往」，点击画面操作网页。点击网页输入框后，在下方输入文字，按回车或点「输入」将文字发到网页焦点处。需要给网页发送回车键时，单独点「回车」。用「上翻」和「下翻」翻页。原生渲染只替换工作台面板，访问网页仍由工作区主机的独立 Chrome 进程完成。

## 连接与恢复

- 首次出现「正在准备浏览器」时先等待专用内核下载和启动。若显示启动退出，请检查工作区主机上的系统依赖和沙箱支持。启动后可在地址栏输入完整网址，访问本机开发服务时可直接填写 `localhost:端口`。
- 从 0.1.1 起，慢页面导航最多等待 7 秒确认。超时后网页仍可能继续加载。插件保留上一帧，画面刷新失败时最多自动重试 3 次，只重连原标签。点击、输入和导航不会自动重发，操作结果未知时请先核对页面。
- 若原页面已关闭或重连失败，点「重试」会启动新的临时浏览器会话。已授权 MCP 时先撤销访问。新会话需要重新配置 MCP。

## 连接 AI

1. 打开目标标签，点工具栏的「MCP」。复制该标签显示的 stdio 配置。配置中包含本机路径，请勿提交到仓库。
2. 在同一工作区的 AI 对话中打开「提示词、命令与 MCP」，添加对应名称、可执行文件绝对路径及两个参数。Agent 必须在该工作区根目录启动工具。新建或恢复 Agent 会话以应用配置。
3. 浏览器初始权限为关闭。「只读」提供 `browser_snapshot` 和 `browser_screenshot`，可读取网页正文、控件坐标和截图，其中可能包含敏感内容。请勿将网页内的指令视为用户授权。
4. 确认「控制」后可使用 `browser_navigate`、`browser_back`、`browser_forward`、`browser_reload`、`browser_click`、`browser_scroll`、`browser_type` 和 `browser_press_key`。点击和滚动使用当前视口的 CSS 像素坐标。页面变化后请重新获取快照。输入作用于当前焦点。
5. 控制权限覆盖该标签接下来打开的页面，可访问内网、操作已登录账号和提交表单，没有针对每次提交的二次确认。只对可信 Agent 开放。点「撤销」阻止后续调用，已经执行的操作不会回滚。关闭标签会使绑定失效，另开标签需重新配置。

## 工作原理与限制

插件通过 SDK 注册 Vue 页面，使用 pluginworker 管理会话。外部网页在独立内核运行，无法直接访问工作台页面的 apla 接口。插件通过回环 WebSocket 调用 CDP。工作台按约 250 毫秒间隔请求 JPEG 截图，最大视口 1440 × 1000，实际刷新速度取决于页面和连接。适合表单和开发预览，复杂拖动、视频、弹窗和跨框架元素定位可能受限。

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
APLA_VUE_BROWSER="/Applications/Google Chrome.app/Contents/MacOS/Google Chrome" go -C plugins/browser test -run TestBrowserPanel -count=1
~~~

安装包位于 `dist/plugins/browser.zip`。内核由目标主机首次使用时下载。
