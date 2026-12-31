| 时间 | 目录 | 内容 | 验证 |
| --- | --- | --- | --- |
| 2026-12-31 12:23 | sdk/gopage/ | 加入 Grid、Run、Cursor 和 X、Y、Mods 网格交互字段，按 goPage 与 cellGrid 能力协商。 | SDK 竞态、vet、宿主帧校验、事件隔离与真实 PTY 联调通过。 |
| 2026-12-31 02:40 | sdk/vuepage/ | 原生 Vue 与 Go 页默认走无 HTTP 监听的桥。编译 HTML 和浏览器兼容模式保留回环服务，宿主只从本机页面地址打开浏览器。 | SDK 竞态、浏览器面板和宿主全仓测试通过。 |
| 2026-12-31 02:01 | sdk/gopage/、sdk/vuepage/native.go | gopage 定义纯 Go 页面的配置、请求、控件和画面。OpenControls 无需脚本或 HTTP 服务，沿用页面方法、保活和取消机制。 | SDK 竞态和 vet 通过。测试覆盖空回调、保留方法、未注册调用、无网页地址和关闭后拒绝调用。 |
| 2026-12-30 23:35 | sdk/vuepage/ | 桌面原生模式已接入 OpenNative。原生挂载使用授权方法、保活和主题订阅，不打开页面 HTTP 服务。 | 全模块竞态和 vet 通过，打包终端经原生桥执行本地 PTY 命令，确认页面 URL 为空。 |
| 2026-12-30 22:54 | sdk/vuepage/ | OpenNative 创建无监听端口的原生 Vue 页面桥，VueSource 返回嵌入式 Vue 3 及许可。CallNative、KeepNative 保留方法白名单、参数限制、并发上限、保活、重连及关闭清理。NativeTheme 和 NativeDrag 提供主题和拖放订阅，宿主负责随挂载取消。 | Go 1.26.11，SDK 全模块竞态、Chrome、vet、git diff --check 通过。未修改宿主或业务插件。 |
