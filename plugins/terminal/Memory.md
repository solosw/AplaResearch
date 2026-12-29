| 时间 | 目录 | 内容 | 验证 |
| --- | --- | --- | --- |
| 2026-12-29 10:30 | AplaResearch/plugins/terminal/ | 独立 Go 模块，终端插件自行维护 PTY 依赖和 SDK 引用。 | 脱离宿主独立构建、竞态、Chrome 和六平台包验证通过。 |
| 2026-12-29 01:11 | AplaResearch/plugins/terminal/ | 1.4.1 运行时按内嵌 build.json 校验 xterm 前端资源 SHA-256，缺失或损坏时返回提示。 | 六入口 ZIP 校验、Chrome 集成和全仓竞态测试通过。 |
| 2026-12-29 00:38 | AplaResearch/plugins/terminal/ | 1.4.0 通过 groupMethod 创建分组标签。页面统计换行及退出状态并上报 badge。build.json 固定资源摘要，更新脚本在本目录。 | 六平台包与本地 Chrome 集成测试、全仓竞态测试及 go vet 通过。 |
| 2026-12-28 19:07 | AplaResearch/plugins/terminal/ | 1.3.0 移除侧栏。宿主调用 terminal.open 并传入 {}，每次注册独立中间页，标题与目标平台 Shell 同名。右键或 Shift+F10 可查看主机、清屏或结束会话。 | 临时目录 make terminal、包级竞态测试（含 Chrome 模拟断线恢复、退出、字体和尺寸）、go vet 通过。未连接真实 SSH，未发布。 |
