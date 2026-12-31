| 时间 | 目录 | 内容 | 验证 |
| --- | --- | --- | --- |
| 2026-12-31 12:23 | plugins/terminal/ | 1.7.0 用 CVT 解析 PTY 输出，接收按键、粘贴、鼠标和尺寸事件，滚动历史 2000 行。移除原生底部输入栏，旧桌面保留 xterm 兼容路径。 | 竞态与 vet、PTY 实测尺寸、组合字符跨包、重启和临时 Vim 交互测试通过。六平台 ZIP 及 CVT 许可已核对。 |
| 2026-12-31 11:16 | AplaResearch/plugins/terminal/ | 1.6.2 纯 Go 面板调整主机与运行状态、工具栏、输入行、深浅主题和 ANSI 配色，窄窗口优先保留主机名。调研 Charm CVT、Gritty 与 go-libghostty，当前未接入新依赖。 | 竞态、vet、插件边界、真实 PTY 操作及六平台包校验通过。dist/terminal-preview/ 含 terminal.zip 和三张示例截图。未安装、提交或发布。 |
| 2026-12-31 02:40 | plugins/terminal/ | 1.6.1 使用说明更新。新版桌面默认请求纯 Go 控件，APLA_NATIVE_VUE=0 可通过系统浏览器使用 xterm。 | 包内真实 PTY、Chrome 测试、竞态、vet、六平台校验通过。 |
| 2026-12-31 01:48 | AplaResearch/plugins/terminal/ | 1.6.0 每次 terminal.open 先查询 apla.layout.get。goPage 为 true 时只注册 kind=go、纯控件配置和五个所需方法，不读取、校验或发送 xterm 资产。旧桌面和默认模式走原 WebView，保留资产校验，不向网页授权 panel 方法。替代前一条需要全量升级桌面的限制，仅开启纯 Go 模式需要新版桌面。 | 17 个模块测试含裸二进制纯 Go 注册、真实 PTY、混合桌面注册、资源缺失及损坏、Chrome xterm 均通过竞态测试。vet、Windows/Linux amd64 交叉构建和 git diff --check 通过。未联调真实旧桌面。 |
| 2026-12-31 01:41 | AplaResearch/plugins/terminal/ | 1.6.0 使用 SDK goPage 注册纯 Go 原生页面，网页仍使用 xterm。PTY 会话进程维护独立的 80×24 屏幕和最多 256 行历史，处理跨块 UTF-8、常用 ANSI 颜色和光标覆盖，忽略 OSC。重试轮询复用同一帧，动作不等待轮询。命令只在回车或发送时写入，成功才清空输入。需先升级桌面。 | 模块竞态、vet、真实 PTY 发送与重开、重传和清屏、帧上限、模拟并发、Chrome xterm、Windows/Linux amd64 交叉编译和 git diff --check 通过。未运行 Windows 实机和远程 SSH。 |
| 2026-12-30 23:01 | AplaResearch/plugins/terminal/ | 1.5.0 在 apla.native 下以 Vue 单行输入、纯文本输出、Ctrl+C 按钮及清屏操作复用原 PTY 会话、保活、角标和退出管理。固定 80×24，最多 256 行及 16384 个 UTF-16 单位，输入明文。网页模式保留完整 xterm。 | Node 模拟跨块 UTF-8、控制序列、重开与过期回复，Goja 验证组装后的完整模块可加载原生模板。真实 PTY、Chrome xterm、竞态、vet 和边界测试通过。未在真实 SSH/Windows 上操作。 |
| 2026-12-29 10:30 | AplaResearch/plugins/terminal/ | 独立 Go 模块，终端插件自行维护 PTY 依赖和 SDK 引用。 | 脱离宿主独立构建、竞态、Chrome 和六平台包验证通过。 |
| 2026-12-29 01:11 | AplaResearch/plugins/terminal/ | 1.4.1 运行时按内嵌 build.json 校验 xterm 前端资源 SHA-256，缺失或损坏时返回提示。 | 六入口 ZIP 校验、Chrome 集成和全仓竞态测试通过。 |
| 2026-12-29 00:38 | AplaResearch/plugins/terminal/ | 1.4.0 通过 groupMethod 创建分组标签。页面统计换行及退出状态并上报 badge。build.json 固定资源摘要，更新脚本在本目录。 | 六平台包与本地 Chrome 集成测试、全仓竞态测试及 go vet 通过。 |
| 2026-12-28 19:07 | AplaResearch/plugins/terminal/ | 1.3.0 移除侧栏。宿主调用 terminal.open 并传入 {}，每次注册独立中间页，标题与目标平台 Shell 同名。右键或 Shift+F10 可查看主机、清屏或结束会话。 | 临时目录 make terminal、包级竞态测试（含 Chrome 模拟断线恢复、退出、字体和尺寸）、go vet 通过。未连接真实 SSH，未发布。 |
