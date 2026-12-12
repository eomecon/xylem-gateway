# 知识库查询与主动注入

本文是设计的**规范来源**。它回答一个问题：agent 反复踩同一个坑时，能不能在它开口之前
就把"历史上怎么修好的"递过去。

## 现象

Claude Code 跑 `go test` 失败 → 改一处 → 再跑 → 同样失败 → 再改同一个地方。或者：
`nil pointer` 报错 → 它读文件 → 再跑 → 还是报错。每次都是**从零开始想**，不知道这个
报错在同一个仓库里已经被修过三次。

`trajectory-store.md` 已经铺了数据层：`trajectory` 表记会话、`step_event` 表记工具调用、
`solved_by` 图边记"这个失败被哪条轨迹修好"。但数据躺在那里，**没人查**。

## 现状里已经有的，以及缺的

| 已有 | 做什么 | 缺什么 |
|---|---|---|
| `trajectory` 表 | 会话级记录 | 没有查询 API |
| `step_event` 表 | 工具调用 + 结果 | 没有"类似报错"的检索 |
| `solved_by` 图边 | 失败 → 修复的关联 | 只能从控制台看，agent 没法"问" |
| `loop-breaker.md` | 拦死循环 | 硬拦，不告诉模型"为什么拦" |

缺的是**查询侧**：一个端点让 agent 能问"这个报错历史上怎么修的"，以及一个机制让网关
在请求到达时**主动查**并注入提示。

## 设计

### 一、查询 API

```
POST /api/knowledge/query
{
  "repo_hash": "abc123",
  "error_pattern": "nil pointer dereference",
  "tool_name": "Bash",
  "limit": 5
}
```

返回：

```json
{
  "matches": [
    {
      "command": "go test ./...",
      "stderr_summary": "nil pointer dereference at main.go:42",
      "fix_trajectory": {
        "session_id": "sess-xyz",
        "model": "claude-opus-4.5",
        "turns": [
          {"role": "assistant", "content": "检查 main.go:42 的空指针..."},
          {"role": "tool", "tool_name": "Read", "args": {"path": "main.go"}},
          {"role": "assistant", "content": "添加 nil 检查..."}
        ]
      },
      "confidence": 0.9,
      "resolved_at": "2026-12-10T14:30:00Z"
    }
  ]
}
```

**实现**：

```go
// internal/core/knowledge.go
type KnowledgeQuery struct {
    RepoHash     string
    ErrorPattern string  // stderr 片段
    ToolName     string  // 可选：限定工具类型
    Limit        int
}

type KnowledgeMatch struct {
    Command       string
    StderrSummary string
    FixTrajectory *TrajectoryRecord
    Confidence    float64
    ResolvedAt    time.Time
}

func QueryKnowledge(ctx context.Context, q KnowledgeQuery) ([]KnowledgeMatch, error) {
    // SurrealQL:
    // SELECT command, stderr_summary, ->solved_by->trajectory AS fix, confidence
    // FROM step_event
    // WHERE outcome = 'failed'
    //   AND (repo_hash = $repo_hash OR repo_hash = '')
    //   AND stderr_summary CONTAINS $error_pattern
    //   AND ($tool_name = '' OR tool_name = $tool_name)
    // ORDER BY confidence DESC, resolved_at DESC
    // LIMIT $limit
}
```

**关键**：`repo_hash` 匹配时允许空字符串 —— 跨仓库的通用修复（比如 `pnpm install` 网络
问题）也能命中。

### 二、主动注入

agent 不会主动"问" —— 它不知道什么时候该问。所以网关要在**请求到达时**主动查：

```
请求到达
  └─ 提取最后一条 role=tool 消息（如果有 ToolError）
       └─ 从 stderr 里抽错误模式（前 200 字符 + 关键错误码）
            └─ 查 trajectory 表：有没有类似报错被修过
                 └─ 有 → 在 messages 最前面注入一条 system 消息：
                        "[XYLEM_KNOWLEDGE] 这个报错历史上是这样修好的：..."
```

**实现**：

```go
// internal/core/gateway.go:HandleChat
func HandleChat(req *ChatRequest) (*ChatResponse, error) {
    // 1. 提取错误模式
    lastToolResult := findLastToolResult(req.Messages)
    if lastToolResult != nil && lastToolResult.ToolError {
        // 2. 查知识库
        matches, _ := QueryKnowledge(ctx, KnowledgeQuery{
            RepoHash:     req.RepoHash,
            ErrorPattern: extractErrorPattern(lastToolResult.Content),
            Limit:        3,
        })
        // 3. 注入
        if len(matches) > 0 {
            req.Messages = prependSystemMessage(req.Messages, formatKnowledgeHint(matches))
        }
    }
    // 4. 正常转发
    return HandleChatInner(req)
}
```

**错误模式提取**：

```go
func extractErrorPattern(stderr string) string {
    // 1. 取前 200 字符（够覆盖错误类型 + 位置）
    // 2. 折叠路径：/home/user/... → ~/...
    // 3. 折叠数字：line 42 → line N
    // 4. 返回归一化后的字符串
}
```

**提示词模板**：

```
[XYLEM_KNOWLEDGE] 这个报错历史上是这样修好的：

第 1 次修复（2026-12-10，Claude Opus，置信度 0.9）：
  命令：go test ./...
  报错：nil pointer dereference at main.go:42
  修复：在 main.go:42 添加 nil 检查，确保 db 连接成功后再查询

第 2 次修复（2026-12-08，GPT-4o，置信度 0.6）：
  命令：go test ./...
  报错：nil pointer dereference at main.go:42
  修复：初始化 db 连接时添加重试逻辑

建议：检查 main.go:42 的 db 变量是否已初始化。
```

### 三、和熔断的协同

| | 熔断（`loop-breaker.md`） | 知识库注入 |
|---|---|---|
| 触发 | 连续 4 轮同签名 | 最后一条 tool_result 报错 |
| 动作 | 拦下，返回提示词 | 在请求前注入提示 |
| 效果 | 逼模型**换个思路** | 告诉模型**历史上怎么修的** |
| 时机 | 请求**前**判定 | 请求**前**注入 |

两者不冲突：熔断硬拦，知识库软劝。熔断触发时把 `trajectory.status="aborted"`，知识库
可以查"哪些会话被熔断过" —— 这是**负样本**，告诉模型"这条路走不通"。

### 四、配置

```json
"knowledge": {
  "enabled": true,
  "min_confidence": 0.5,
  "max_injects": 3,
  "cross_repo": false
}
```

| 字段 | 默认 | 含义 |
|---|---|---|
| `enabled` | `true` | 总开关 |
| `min_confidence` | `0.5` | 低于此置信度的不注入 |
| `max_injects` | `3` | 最多注入几条修复历史 |
| `cross_repo` | `false` | 是否允许跨仓库匹配（`repo_hash=''`） |

### 五、观测

- `RequestLog` 加 `knowledge_injected int`（注入了几条）
- 控制台请求明细显示"注入了 N 条历史修复"
- `xylem status` 显示"本会话知识库命中率"

## 改造点

| 文件 | 改动 |
|---|---|
| **`internal/core/knowledge.go`（新）** | `KnowledgeQuery` / `KnowledgeMatch` / `QueryKnowledge` / `extractErrorPattern` / `formatKnowledgeHint` |
| `internal/core/gateway.go:196` | `HandleChat` 在 `HandleChatInner` 之前查知识库并注入 |
| `internal/httpapi/handlers.go` | 加 `POST /api/knowledge/query` 端点 |
| `internal/store/surrealdb.go` | 实现 `QueryKnowledge` 的 SurrealQL |
| `internal/core/stats.go` | `RequestLog` 加 `knowledge_injected` 字段 |
| `internal/web/` | 请求明细显示知识库注入 |

## 优先级

| 级别 | 内容 | 理由 |
|---|---|---|
| **P0** | `QueryKnowledge` + 错误模式提取 | 没有可靠查询，后面全是空转 |
| **P1** | `HandleChat` 主动注入 | 让 agent 看到历史 |
| **P2** | `/api/knowledge/query` 端点 | 让外部工具（IDE 插件、CLI）也能查 |
| **P3** | 配置段 + 观测字段 | 可控、可查 |
| **P4** | 控制台知识库视图 | 好用 |

## 验收

- [ ] 一次 Claude Code 会话跑完，`trajectory.jsonl` 有轮次链，`solved_by` 边已建
- [ ] 下一次相同报错到来时，`RequestLog.knowledge_injected > 0`
- [ ] 注入的 system 消息里包含"历史上是这样修好的" + 至少一条修复轨迹
- [ ] `min_confidence=0.8` 时，低置信度的不注入
- [ ] `cross_repo=false` 时，只匹配同 `repo_hash` 的修复
- [ ] `/api/knowledge/query` 返回 JSON，包含 `matches` 数组
- [ ] 关掉 `knowledge.enabled` 时，主路径行为与改造前完全一致（回归）

## 明确不做的

- **不做语义匹配**（不调用模型判断"这两个报错是否相似"）—— 只用字符串 `CONTAINS`，
  能覆盖绝大多数场景，且零额外 token
- **不做跨用户数据共享** —— 同一机器的多会话共库，但 `repo_hash` 隔离，不跨机器同步
- **不做实时学习** —— 知识库只读 `trajectory` 表，不自己维护额外状态
- **不做修复验证** —— 注入的提示词不保证模型会采纳，只保证"递过去"
- **不改客户端** —— 提示词走正常 system 消息，Claude Code / Codex 都能读

## 与其他设计的协调

### 与 loop-breaker 的协调

如果 breaker 已拦截，不执行知识库注入（避免在拦截响应上再叠加提示）。执行顺序：breaker check → (if tripped, return synthetic response) → knowledge inject → HandleChatInner。

### 与 trajectory-store 的协调

trajectory-store 提供数据层（`trajectory` / `step_event` / `solved_by`），knowledge-query 提供查询侧。两者共用 `args_hash` 算法。

### 执行顺序

knowledge inject 在 HandleChatInner 之前执行。如果 breaker 已拦截，跳过注入。
