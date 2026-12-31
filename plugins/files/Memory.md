| 日期 | 目录 | 内容 | 验证 |
| --- | --- | --- | --- |
| 2026-12-30 21:35 | AplaResearch/plugins/files/ | 1.11.0 根目录 list 声明 upload。files.upload 接收单块最多 384 KiB 的二进制数据，按连接、工作区和目标绑定随机令牌，跨 RPC 进程续传。分块上传暂存于插件数据目录 uploads/，提交拒绝覆盖，支持取消，下一次分块上传清理超过 24 小时的残留。files.read 可选 externalFallback 仅提示无法编辑的二进制、非 UTF-8、过大文本和超限 JSON 由桌面申请系统打开。 | 模块竞态测试（含 Chrome、跨进程 RPC、冲突、取消、过期和越界拒绝）、vet、TestPluginBound、Windows 与 Linux amd64 交叉编译及 git diff --check 通过。系统选择和文件树交互由配套桌面实现。 |
| 2026-12-30 20:40 | AplaResearch/plugins/files/ | 1.10.1 变更列表和快照标签内嵌 Seti UI 图标与 MIT 授权，未知文件显示文档图标。 | 映射、CSS 注入及测试脚本语法检查通过。终端创建失败，Go 和浏览器用例未运行。 |
| 2026-12-30 19:59 | AplaResearch/plugins/files/ | 1.10.0 在 Git 变更和外部只读快照页中按相对路径保留可关闭的文件标签，保留滚动和展开位置。同组快照按路径更新，Git 刷新时清理失效标签和缓存。 | JS 模拟批量打开、同名路径、切换与关闭、迟到响应、刷新和实例隔离通过。已补浏览器用例。终端创建失败，未能执行 Go、Chrome、插件边界和打包检查。 |
