# AplaResearch Go 插件 SDK

需要 Go 1.26 或更高版本。模块路径为 `github.com/solosw/AplaResearch/sdk`。当前使用本地源码，尚未发布可供 `go get` 下载的版本。SDK 和插件可以离开桌面及内核源码独立构建。

## 在仓库外运行示例

将整个 `sdk/` 复制到一个空目录，进入这个空目录执行以下命令。示例使用 macOS 或 Linux 的 Shell，Windows 构建时给入口加上 `.exe` 并同步修改清单。

~~~sh
mkdir hello
cp sdk/examples/hello/main.go sdk/examples/hello/main_test.go sdk/examples/hello/plugin.json hello/
cd hello
export GOWORK=off
go mod init example.org/hello
go mod edit -require=github.com/solosw/AplaResearch/sdk@v0.0.0 -replace=github.com/solosw/AplaResearch/sdk=../sdk
go mod tidy
go test ./...
go build -o hello .
printf '%s\n' '{"jsonrpc":"2.0","id":1,"method":"plugin.initialize"}' '{"jsonrpc":"2.0","id":2,"method":"hello","params":{"name":"Ada"}}' | ./hello
~~~

第一行结果包含 `hello` 和 `workspace` 两个方法，第二行返回 `{"message":"你好，Ada！"}`。用 `zip hello.zip plugin.json hello` 生成当前平台的安装包。示例中的 `workspace` 需要支持反调的宿主，测试已用真实 RPC 客户端模拟允许及拒绝两种情况。

`v0.0.0` 是本地占位版本。把插件放在其他位置时，调整插件自己 `go.mod` 中的 `replace` 路径。仓库内插件使用 `../../sdk`。将来以 `sdk/vX.Y.Z` 标签发布模块后，再移除本地替换并选择已发布版本。

## 实现方法

[查看完整示例](examples/hello/main.go)和[集成测试](examples/hello/main_test.go)。

- 用 `sdk.Serve(sdk.Methods{...})` 注册处理函数。SDK 自动处理 `plugin.initialize` 并按名称排序返回方法列表。用 `sdk.ServeIO` 可指定测试输入和输出。
- 处理函数签名为 `func(*sdk.Host, json.RawMessage) (any, error)`。参数为 JSON 对象或数组，省略时为 `{}`。校验业务字段后返回可 JSON 编码的结果。需要公开错误时返回 `*sdk.Error`，其他错误统一返回内部错误。
- 仅在当前处理函数内使用 `host.Call("apla.workspace.current", nil, &result)`。反调必须逐次等待回复，每次业务请求最多 16 次。权限与工作区由宿主核验。
- 标准输入和输出只传每行一条的 JSON-RPC 2.0 消息，每条含换行不超过 1 MiB。日志写入标准错误。进程可串行处理多个请求，直到输入关闭。

## 按需使用的包

| 包 | 用途 |
| --- | --- |
| `sdk` | 插件服务端、宿主反调、标识校验 |
| `rpc` | 启动插件、调用方法及测试协议交互 |
| `pluginworker`、`workerlock` | 后台进程、心跳、退出与版本锁 |
| [`gopage`](gopage/page.go) | [纯 Go 控件页](../doc/internal-plugins.md#注册纯-go-控件页)的注册配置、事件和画面结构，桌面以 `vuepage.OpenControls` 绑定方法与保活 |
| `vuepage`、`theme` | `Open` 挂载 Vue 组件，`OpenHTML` 加载独立 HTML，均支持主题和页面桥接 |
| `webasset` | [HTML 构建产物](../doc/internal-plugins.md#加载编译后的-html-页面)的公开路径、文件大小和 MIME 类型校验 |
| `sshchannel` | 已登录会话中插件对等通道的端点、一次性票据和流确认格式 |
| `workdocument`、`nativeprompt` | 文档路径校验、系统打开和原生确认。`workdocument.EditorPath` 仅规范化路径，编辑器提供方仍须在工作区内检查目标。`workdocument.OpenURL` 在本机确认并打开 HTTP(S) 网页，调用方提供检查当前页面绑定的回调 |

在 SDK 目录运行 `go test ./...` 和 `go vet ./...` 即可独立检查。SDK 不导入宿主或具体插件，集成宿主能力时仍须按照公开协议声明权限。
