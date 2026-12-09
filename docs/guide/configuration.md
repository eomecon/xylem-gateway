# 配置

配置文件默认在 `~/.xylem/config.json`（保存时统一两空格缩进）：

- 目录权限 `0700`，文件权限 `0600`
- 环境变量 `AI_GATEWAY_CONFIG` 可指定其他路径
- 网关**不会自动创建**配置，缺失时启动报错

## 示例

见 [`config/example.json`](../../config/example.json)：

```json
{
  "api_key": "sk-<平台 key：客户端 → 网关>",
  "language": "zh",
  "providers": [
    {
      "name": "opencode",
      "api_type": "openai",
      "base_url": "https://opencode.ai/inference/go/v1",
      "api_key": "<厂商 key>",
      "timeout_ms": 120000,
      "models": [
        { "name": "deepseek-v4.1-flash", "display": "DeepSeek V4.1 Flash",
          "quality": 0.8, "cost": 0.02, "latency_ms": 900, "max_context": 128000 }
      ]
    }
  ],
  "routing": {
    "intent": {
      "chat": { "quality_band": 0.55, "cost_weight": 0.75, "latency_weight": 0.25 }
    }
  }
}
```

`providers` 数组的顺序就是优先级与兜底顺序；`routing` 只用于按意图覆盖评分权重（可整段省略）。
旧配置里的 `preference` / `strategy` / `preference_order` / `fallback_chain` 不再生效，
其中 `preference_order` 会被读取一次做迁移，保存时丢弃。

## 统计文件

请求统计单独存放在 `~/.xylem/stats.jsonl`，每行一条请求记录（时间、来源、客户端、请求模型、实际路由、状态、耗时、tokens）。重启后从该文件恢复计数与最近 200 条记录；超过 5000 行时自动截断到最近 2000 行。删除该文件即可清零。

## 字段

**顶层**

| 字段 | 说明 |
|---|---|
| `api_key` | **已废弃**：不再用于认证。客户端改用设备 token（`xylem login`），本机/内网免登录 |
| `language` | 界面语言 `zh` / `en`；留空则跟随系统 |
| `providers[]` | 厂商列表；数组顺序 = 厂商优先级 = 失败兜底顺序 |
| `routing.intent` | 按意图覆盖质量带/成本/延迟权重，缺省用内置值（见 `docs/design/routing.md`） |

**provider**

| 字段 | 说明 |
|---|---|
| `name` | 厂商名，也是 `provider:model` 的前缀 |
| `api_type` | `openai` 或 `anthropic` |
| `base_url` | 上游地址，需包含版本段，如 `.../v1` |
| `api_key` | 厂商 key |
| `timeout_ms` | 单次请求超时 |
| `enabled` | 缺省启用，`false` 停用 |
| `models[]` | 该厂商可用模型 |

**model**

| 字段 | 说明 |
|---|---|
| `name` | 上游真实模型名 |
| `display` | 控制台显示名，留空用 `name` |
| `quality` / `cost` / `latency_ms` | 选型权重，0–1 / 相对成本 / 毫秒 |
| `max_context` | 上下文窗口，供 `auto` 过滤 |
| `enabled` | 缺省启用，`false` 停用 |

## 语言

- 解析顺序：`--lang` > `XYLEM_LANG` > 配置里的 `language` > 系统语言（`LC_ALL` / `LC_MESSAGES` / `LANG`）
- 系统语言不是中文时使用英文
- `xylem lang <zh|en>` 会把选择写回本文件；控制台右上角的切换按钮同样写入

## 认证与密钥处理

推理入口（`/v1/*`）的认证有两种方式：

| 来源 | 说明 |
|---|---|
| 本机 / 内网 | 回环与 RFC1918 私网直接放行（docker 端口映射的来源是网桥私网地址，也在这里）|
| 设备 token | 远程客户端跑一次 `xylem login`，浏览器确认后签发，存 `~/.xylem/credentials.json` |

- token 只存 SHA-256 哈希（SurrealDB 的 `auth_token` 表），原始值只在签发时返回一次
- 默认 90 天有效，网关重启不失效；控制台可查看并撤销
- `XYLEM_AUTH_TRUST_CIDRS` 覆盖默认信任网段；`XYLEM_AUTH_REQUIRE_LOCAL=1` 连本机也要 token
- `config.json` 的 `api_key` 已废弃，不再参与认证
- `GET /api/config` 返回时对厂商 `api_key` 打掩码；保存时掩码值保留原值
- 厂商 key 不要提交、不要打印、不要写进日志

## 迁移

旧版本把 `config.json` 放在仓库根目录。启动时若发现旧文件且 `~/.xylem/config.json` 不存在，
会自动迁移并在终端提示；旧文件保留不动。
