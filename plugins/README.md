# 插件依赖与安装选择

仓库里的六个插件都可以单独安装和启用。**只用 AI 对话，安装 `acp` 即可。** 要从对话跳到源码或从文件树拖入引用，再在同一工作区启用「文件」。SSH 工作区请在「设置 → 插件管理」核对当前内核，确认插件和所需程序装在工作区所在的主机上。

| 插件与清单 | 必须同时启用的其他插件 | 使用条件和可选配合 |
| --- | --- | --- |
| [AI 对话 `acp`](acp/plugin.json) | 无 | 需要可运行的 ACP Agent。默认查找 SolCode，缺少时尝试自动安装。可选配合「文件」实现跳转、拖入引用和独立差异标签。详见[首次连接与切换 Agent](acp/README.md#第一次使用)。 |
| [文件 `files`](files/plugin.json) | 无 | 文件树、编辑和保存可独立使用。Git 状态着色和工作区变更查询需要主机上的 Git。缺少 Git 时文件树不着色，查询变更会提示缺少 Git。无需安装 GitForge。 |
| [Git `gitforge`](gitforge/plugin.json) | 无 | 直接调用工作区主机上的 Git。仓库历史、差异、暂存和提交均无需「文件」或「终端」。见 [GitForge 使用说明](gitforge/README.md)。 |
| [终端 `terminal`](terminal/plugin.json) | 无 | 使用工作区主机上的 Shell。SSH 工作区在远端运行 Shell，无需「端口映射」。[纯 Go 模式](../doc/external-plugins.md#使用工作区终端)无需加载 xterm。 |
| [端口映射 `ports`](ports/plugin.json) | 无 | **实际转发要求本机和服务器都启用相同版本的 `ports`**，并在当前窗口登录 SSH、确认通道授权。任一端缺少、停用或版本不同都无法转发。见[两端安装与升级](ports/README.md#安装与升级)。 |
| [浏览器 `browser`](browser/plugin.json) | 无 | 首次启动下载 Chrome for Testing。原生 Vue 模式仍通过工作区主机的 Chrome 访问网页。见[安装条件](browser/README.md#首次启动)。 |

工作台对这六个插件的渲染方式见[原生 Vue 渲染](../doc/internal-plugins.md#原生-vue-渲染)。

## AI 对话与文件编辑器

| 操作 | 需要的配合 | 缺少时的表现 |
| --- | --- | --- |
| 点击路径定位文件、行列或展开目录 | 支持 `workspace.openEditor` 的桌面与一个已启用的编辑器，例如「文件」 | 没有编辑器或同时启用多个时提示用户调整。聊天仍可继续。 |
| 从文件树或文件标签拖入引用 | 支持拖拽识别的编辑器 | 可用对话自带的 `@` 搜索引用文件或目录。粘贴图片也可独立使用。 |
| 在工作台单独查看 Agent 修改的差异 | ACP 通过 `apla.plugins.registerTab` 向 `files.register` 发送所选文件的只读快照（`kind=patch`，Files 1.8.0 起支持） | 「文件」未启用、版本不支持、快照过大或请求失败时，在对话内显示差异。接受与撤销始终由 ACP 处理。 |

ACP 自行提供 Agent 的 `fs/*` 和 `terminal/*` 请求处理，无需「文件」或「终端」。Windows 上 ACP 客户端暂不支持 `terminal/*`。SolCode 的[模型网关](acp/README.md#solcode-模型网关)由 ACP 自己启动，无需「端口映射」。

## 维护依赖声明

- 六份清单目前都省略了 `dependencies`。新增必需依赖时，在调用方的 `plugin.json` 填写目标插件 ID，确保同批官方索引提供可下载的包。安装、启用、卸载的顺序见[声明插件依赖](../doc/external-plugins.md#声明插件依赖)。
- 可选协作使用公开接口并说明缺失时的行为。不要把可选插件、Git 等外部程序或另一端的同名插件写进 `dependencies`。声明依赖不会授予访问其他插件私有数据的权限。
- 提供接口不要求安装调用方。例如「文件」还能接收 `kind=changes` 打开自身的 Git 变更页。「端口映射」的 `ports.register` 只接收待确认的转发草稿，调用方不能指定连接 ID 或自动启动转发。
