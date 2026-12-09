# PRD: xylem-gateway 智能工具包与语义路由

## 一句话

在网关上维护一个独立的工具包仓库（技能 + MCP），通过轻量模型做意图路由，自动选择技能和工作模型，让任何 agent 连上就能获得「lazy senior dev」级别的代码能力，无需逐 agent 安装插件。

## 谁用、典型场景

### 场景 1：Codex CLI 用户

```
$ codex exec "review 这个 PR"

[网关内部]
1. 轻量模型（router 技能）判断：意图 = review，需要工作模型
2. 工作模型分配：claude-opus-4.5（可用）或 deepseek-r1（冷却降级）
3. 拉取 ponytail-review 技能注入上下文
4. 执行 review，返回结果

[用户看到]
正常的 review 结果，无感知
```

### 场景 2：工作模型全冷却

```
$ codex exec "review 这个 PR"

[网关内部]
1. router 判断：意图 = review
2. 工作模型全部冷却 → 降级到轻量模型
3. 返回结果带降级标记

[用户看到]
⚠️ 工作模型冷却中，当前由轻量模型代为回复（质量可能下降）

[review 结果，较简略]
```

### 场景 3：新 agent 接入

```
任何支持 SKILL.md 的 agent（Claude Code、Cursor、Windsurf...）
→ 配置 gateway URL
→ 启动时拉取工具包清单
→ 获得全部技能，无需安装插件
```

## 范围（做）

### F1 工具包仓库存储

独立仓库 `xylem-toolkit`，结构：

```
toolkit/
├── router/
│   └── SKILL.md          # 意图路由技能（常驻）
├── ponytail/
│   ├── SKILL.md          # 主技能（lazy senior dev）
│   ├── review/
│   │   └── SKILL.md      # PR/diff review
│   ├── audit/
│   │   └── SKILL.md      # 全仓审计
│   └── debt/
│       └── SKILL.md      # shortcut: 注释收割
└── mcp/
    └── ...               # MCP servers（后续扩展）
```

**验收标准**：
- 仓库可独立 clone、独立版本管理
- 每个技能一个目录，包含完整 SKILL.md（frontmatter + body）
- router 技能包含意图→技能→模型档位的映射表

### F2 网关 API

**F2.1 工具包清单**

```
GET /api/toolkit
→ {
    "version": "1.0.0",
    "skills": [
      {"name": "router", "description": "...", "tier": "light"},
      {"name": "ponytail", "description": "...", "tier": "work"},
      {"name": "ponytail-review", "description": "...", "tier": "work"},
      ...
    ]
  }
```

**F2.2 技能内容**

```
GET /api/toolkit/:name
→ SKILL.md 完整内容（含 frontmatter）
```

**F2.3 语义路由**

```
POST /api/route
{"input": "review 这个 PR", "context": {"repo": "xylem-gateway"}}
→ {
    "skill": "ponytail-review",
    "model_tier": "work",
    "model": "claude-opus-4.5",
    "fallback": false
  }
```

**验收标准**：
- 三个端点返回正确 JSON
- `/api/route` 在 100ms 内返回（轻量模型本地或缓存）
- 技能内容与仓库文件一致

### F3 语义路由（router 技能）

router 是一个常驻的轻量技能，负责：
1. 读用户输入
2. 判断意图（写代码 / review / 审计 / 简单问答 / ...）
3. 返回对应技能名 + 模型档位

**意图映射表**（router SKILL.md 内嵌）：

| 用户意图 | 技能 | 模型档位 |
|---------|------|---------|
| 写/改/重构代码 | ponytail | work |
| review PR/diff | ponytail-review | work |
| 审计整个仓库 | ponytail-audit | work |
| 收割 shortcut 注释 | ponytail-debt | work |
| 简单问答/闲聊 | none | light |
| 意图不明 | none | light |

**验收标准**：
- 20 条测试输入，意图判断准确率 ≥ 90%
- 误判时返回 `none` + `light`，不瞎派活

### F4 模型档位与冷却

两档模型配置：

```json
{
  "models": {
    "light": ["haiku", "gpt-4o-mini", "local-7b"],
    "work": {
      "coding": ["codex", "claude-sonnet-4", "gpt-4o"],
      "reasoning": ["claude-opus-4.5", "o1", "deepseek-r1"]
    }
  }
}
```

**降级规则**：
1. 优先分配同档位第一个可用模型
2. 同档位全冷却 → 降级到 light 档位
3. light 也全冷却 → 返回 503

**降级标记**：

```json
{
  "model": "haiku",
  "x_fallback": true,
  "x_fallback_reason": "work models cooling down",
  "x_preferred_tier": "work"
}
```

**验收标准**：
- 冷却中的模型不被分配
- 降级时返回 `x_fallback: true`
- 降级响应体开头有 `⚠️` 警告文本

### F5 agent 接入

agent 侧配置（以 Codex 为例）：

```toml
# ~/.codex/config.toml
[model_providers.xylem]
base_url = "http://127.0.0.1:10178/v1"
wire_api = "responses"

# 新增：工具包配置
[toolkit]
url = "http://127.0.0.1:10178/api/toolkit"
auto_load = true  # 启动时拉取清单
```

**验收标准**：
- agent 启动时自动拉取工具包清单
- 用户输入匹配到技能时，自动加载并注入
- 无匹配时正常走原模型，不注入额外内容

## 范围（不做）

- **不做意图判断的机器学习模型**：用 prompt-based router（轻量模型 + 映射表），不训练分类器
- **不做技能的热更新**：技能更新需要 agent 重新拉取，不推送到运行中的 agent
- **不做 MCP server 的动态加载**：MCP servers 在工具包仓库里声明，agent 自行启动
- **不做用户级别的技能定制**：所有用户共享同一份工具包，不支持用户上传私有技能
- **不做技能的版本锁定**：agent 总是拉取最新版，不支持 `v1.0.0` 这样的版本固定

## 判定口径

### 意图判断准确率

测试集：20 条覆盖各意图的输入，人工标注正确答案。

| 输入 | 期望技能 | 期望档位 |
|------|---------|---------|
| "帮我写一个日期选择器" | ponytail | work |
| "review 这个 PR" | ponytail-review | work |
| "这个仓库代码质量怎么样" | ponytail-audit | work |
| "今天天气怎么样" | none | light |
| ... | ... | ... |

通过率 = 正确数 / 总数，≥ 90% 为通过。

### 降级判定

- 工作模型全部冷却时，必须返回 `x_fallback: true`
- 降级响应必须以 `⚠️` 开头
- 降级响应的 `model` 字段必须是 light 档位的模型

### 冷却优先级

1. 同档位按配置顺序分配
2. 同档位全冷却 → 降级
3. 降级也冷却 → 503

不存在「跳过冷却中的模型直接降级」的情况。

## 依赖与待定

| 依赖 | 状态 | 备注 |
|------|------|------|
| xylem-gateway 冷却机制 | ✅ 已有 | v2.3.0+ |
| SKILL.md 格式标准 | ✅ 已有 | Hermes / Claude Code 通用 |
| 工具包仓库 | 待定 | 需要创建 `xylem-toolkit` 仓库 |
| agent 侧插件 | 待定 | Codex / Claude Code 需要支持从 URL 拉取技能 |

## 给下一位的交接

1. 创建 `xylem-toolkit` 仓库，按 F1 结构填充 Ponytail 技能
2. 在 xylem-gateway 实现 F2 的三个 API 端点
3. 编写 router SKILL.md，包含意图映射表
4. 实现 F4 的模型档位配置与降级逻辑
5. 在 Codex 或 Claude Code 验证 F5 的接入流程

## 变更记录

- **v1.0** (2026-12-08): 初版
