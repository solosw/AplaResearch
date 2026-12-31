| 时间 | 目录 | 内容 | 验证 |
| --- | --- | --- | --- |
| 2026-12-31 13:06 | AplaResearch/plugins/browser/ | 0.1.1 修复慢导航超过 3 秒后整个标签永久断线。导航等待 7 秒，轮询跳过忙碌期间，断开时只重连原目标并恢复视口与下载限制，不重复输入。 | 临时安装实测专用 Chrome 与原生工作台，旧版 4 秒断线，新版 4 秒正常，8.5 秒超时后自动恢复并打开下一页。插件竞态、vet、MCP、浏览器面板、打包边界和六平台 ZIP 校验通过。修复包位于 AplaResearch/dist/browser-preview/browser.zip，未替换用户安装或发布。 |
| 2026-12-31 02:40 | plugins/browser/ | 移除仅用于 WKWebView 的 Swift 测试，用现有 TestBrowserPanel 测试两种界面路径。浏览器插件的网页访问仍使用独立 Chrome。 | Chrome 模拟会话、离线 ZIP 测试、竞态和 vet 通过。 |
| 2026-12-30 23:00 | AplaResearch/plugins/browser/ | Vue 原生路径按宿主面板尺寸请求 JPEG，用归一化坐标发送点击，支持地址栏回车、输入文字、回车和翻页。保留网页路径、标签隔离、服务端 URL 检查与 MCP 控制确认。新增 SDK Vue 测试带入 x/image 间接依赖。 | 本机 Chrome 下两种 Vue 分支模拟会话测试、原 WKWebView 页测试、插件竞态两轮、vet 和 TestPluginBound 通过。未下载内核或访问外部网页。Goja 与 Gio 联调由宿主测试覆盖范围决定。 |
