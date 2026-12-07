# 协议入口

三个推理入口共享同一套路由与上游逻辑，差别只在请求/响应格式。

| 入口 | 路径 | 使用方 | 上游要求 |
|---|---|---|---|
| OpenAI Chat Completions | `POST /v1/chat/completions` | Cursor、各类 SDK、curl | `api_type: openai` |
| Anthropic Messages | `POST /v1/messages` | Claude Code | `api_type: anthropic` 或 openai 兼容上游 |
| OpenAI Responses | `POST /v1/responses` | Codex CLI | 同上，支持 tools 与 SSE |

辅助接口：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/health` | 健康检查，返回 `{"status":"ok"}` |
| GET | `/v1/models` | 当前启用的模型清单 |
| GET\|PUT | `/api/config` | 读取（key 掩码）/ 保存完整配置 |
| GET\|POST | `/api/providers` | 厂商列表 / 新增 |
| DELETE | `/api/providers/:name` | 删除厂商 |
| GET | `/api/providers/:name/models` | 读取厂商自身 `/models`，供控制台下拉选择 |
| POST | `/api/models` | 新增模型 |
| DELETE | `/api/models?provider=&name=` | 删除模型（查询参数传，模型名可能含 `/`） |
| GET | `/api/stats` | 请求统计与最近留痕 |
| GET | `/install` | 安装脚本 |
| GET | `/download/xylem` | 二进制（即当前运行的可执行文件） |
| GET | `/ui/` | 控制台 |

## 转换要点

**Anthropic Messages**

- `system` 字段合并成内部 `system` 消息；`content` 支持字符串或分块数组
- `stop_sequences` → `stop`；`max_tokens` 必填透传
- 响应转回 `content[]` 分块与 `usage.input_tokens / output_tokens`
- 流式：`message_start` → `content_block_delta` → `message_stop`

**OpenAI Responses**

- `developer` 角色归一为 `system`
- `input` 里的 `function_call` / `function_call_output` 合并回 Chat 的 `tool_calls` / `tool` 消息
- 流式事件序列：`response.created` → `output_item.added` → `*_delta` → `response.completed`

内部统一结构定义在 `internal/core/chat_types.xgo`，协议侧只做映射，不重复实现路由逻辑。
`message.content` 既接受字符串，也接受 `[{"type":"text","text":"..."}]` 分块数组（文本拼接，
图片等非文本块目前忽略），因此 omp 这类客户端可直接接入。

## 流式

`POST /v1/chat/completions` 接受 `"stream": true`：网关仍以非流式方式调用上游，再把完整结果
包装成 OpenAI SSE（`chat.completion.chunk` + `finish_reason` + `data: [DONE]`）返回，
满足 opencode 等只接受流式响应的客户端。工具调用会放在 `delta.tool_calls` 中一次性下发。

## 鉴权现状

配置了平台 key（`api_key`）后，三个推理入口要求：

```
Authorization: Bearer <key>
# 或
X-Api-Key: <key>
```

`/health`、`/v1/models`、`/api/*`、`/ui/`、`/install`、`/download/xylem` **不校验**。
网关默认只应监听本机或内网。
