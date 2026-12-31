| 时间 | 目录 | 内容 | 验证 |
| --- | --- | --- | --- |
| 2026-12-31 12:49 | plugins/acp/gatewaywire/ | Chat 与 Anthropic 互转只统计已输出文本的累计长度，保留 Responses 汇总和工具参数。 | 4 MiB 文本流转换累计分配双向下降 65.4% 和 64.0%，不代表进程 RSS。竞态与 vet 通过。 |
| 2026-12-30 18:05 | plugins/acp/gatewaywire/ | 接入模型网关。支持 SolCode 的自适应推理、推理强度与 Responses 附加字段。跨协议时过滤供应商私有推理内容与签名。 | 使用本机 SolCode 和回环模拟上游验证三种直通及六种协议转换。增加多轮推理历史与流式过滤回归，竞态测试通过，包语句覆盖率 81.4%。 |
| 2026-12-30 17:37 | plugins/acp/gatewaywire/ | 补齐 openai、responses、anthropic 六方向请求、响应和 SSE 转换测试。每个 SSE 事件一次 Write，调用方负责 flush、HTTP 和同协议直通。工具失败结果转为含 is_error 的 JSON 文本，跳过响应中的推理块和签名。单份 JSON 及累计增量内容上限 16 MiB，流读写各 64 MiB。 | GOWORK=off、GOTOOLCHAIN=go1.26.11、GOPROXY=off 下包测试、race、vet 通过，语句覆盖率 81.2%。未接入网关或调用真实服务。 |
