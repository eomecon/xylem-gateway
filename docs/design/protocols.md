# 协议入口

三个推理入口共享同一套路由与上游逻辑，差别只在请求/响应格式。

| 入口 | 路径 | 使用方 | 上游要求 |
|---|---|---|---|
| OpenAI Chat Completions | `POST /v1/chat/completions` | Cursor、各类 SDK、curl | `api_type: openai` |
| Anthropic Messages | `POST /v1/messages` | Claude Code | `api_type: anthropic` 或 openai 兼容上游；支持 tools / tool_use |
| OpenAI Responses | `POST /v1/responses` | Codex CLI | 同上，支持 tools 与 SSE |

辅助接口：

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/health` | 健康检查，返回 `{"status":"ok"}` |
| GET | `/v1/models` | 模型清单，OpenAI/Anthropic 双形状：`{"object":"list","data":[…],"has_more":false}`，每项带 `id`/`display_name`/`type` 与 `context_length`（= `max_context`），并包含 `auto` 与 `xylem-auto-1.1` 两条别名，窗口取可用模型里的最小值——客户端探测上下文时据此得到真实值，而不是自己的默认 256K |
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
- `tools` 的 `{name, description, input_schema}` → OpenAI `{type:"function", function:{name, description, parameters}}`；
  没有 `name` 的服务端工具（`web_search` 等）跳过，`tool_choice` 的 `auto`/`any`/`tool`/`none` 分别映射为
  `"auto"`/`"required"`/`{"type":"function",...}`/`"none"`
- 多轮工具：assistant 的 `tool_use` 分块还原成 `tool_calls`，user 的 `tool_result` 分块还原成 `role=tool`
  消息（同一轮里排在文本之前），`is_error` 前缀 `[tool error]`
- 回程：上游 `tool_calls` → `tool_use` 分块（`input` 用解析后的参数，非法 JSON 退化为 `{}`），
  `finish_reason: tool_calls` → `stop_reason: tool_use`
- `reasoning_content` / `thinking`：有正文时思考不进 `content`（只在 OpenAI 入口按原字段回给客户端）；
  正文为空（`max_tokens` 全被思考吃掉，上游常见 `content:""` + `finish_reason=length`）时把思考作为 text 分块回，
  不再返回空 `content`；不伪造 `thinking` 分块（那需要上游签名）。客户端回传的 `thinking` 分块会作为
  `reasoning_content` 还给上游，DeepSeek 一类推理模型的多轮工具调用需要它
- 跨协议回程：`api_type: anthropic` 的上游同样收发工具——内部 OpenAI 形状的 `tools` 反解成
  `{name, description, input_schema}`（无 `parameters` 的补空 object schema），`tool_choice` 反向映射
  `auto/required/none/具名函数` → `{type:auto}/{type:any}/{type:none}/{type:tool,name}`；assistant 的
  `tool_calls` 变 `tool_use` 分块、`role=tool` 变 `tool_result` 分块并与相邻 user 轮合并（tool_result 置于该轮首位），
  上游 `stop_reason` 归一为 `stop/length/tool_calls/content_filter`；带签名的 `thinking` 分块原样回传
- 响应转回 `content[]` 分块与 `usage.input_tokens / output_tokens`
- 流式：`/v1/messages` 目前整包返回（不解析客户端传来的 `stream`），Claude Code 接受这种非 SSE 响应，
  工具调用照常往返；真正的 SSE（`message_start` → `content_block_delta` → `message_stop`）尚未实现

**OpenAI Responses**

- `developer` 角色归一为 `system`
- `input` 里的 `function_call` / `function_call_output` 合并回 Chat 的 `tool_calls` / `tool` 消息
- 流式事件序列：`response.created` → `output_item.added` → `*_delta` → `response.completed`

内部统一结构定义在 `internal/core/chat_types.go`，协议侧只做映射，不重复实现路由逻辑。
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
