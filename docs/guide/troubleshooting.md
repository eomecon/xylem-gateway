# 排错

## 网关起不来

**`config not found`**：网关不会自动创建配置。

```bash
mkdir -p ~/.xylem && cp config/example.json ~/.xylem/config.json && chmod 600 ~/.xylem/config.json
```

**端口占用**：`xylem serve --addr :8080` 换端口，或 `lsof -i :10178` 找占用进程。

## XGo 构建

**`compile version mismatch` / GOROOT 报错**：本机 gvm 残留旧 GOROOT。

```bash
unset GOROOT
```

**`build output "app" already exists and is a directory`**：`xgo build ./app` 漏了 `-o xylem`。

**改了 `.xgo` 但行为没变**：忘了重新生成 `xgo_autogen.go`，见[开发](../dev/development.md#构建与运行)。

## Agent 接入

**Codex TUI 报 `model provider "xylem" is no longer configured`**
常驻的 `codex app-server` 缓存了改配置前的 provider 列表。

```bash
pkill -f 'codex app-server'   # 然后重开 codex
```

`xylem setup --agent codex` 已会自动处理（检测到 app-server 早于配置修改时间就 SIGTERM）。

**Claude Code 告警 `unrecognized_model`**
`ANTHROPIC_MODEL` 必须是 Claude Code 认识的 ID。

```json
{
  "env": {
    "ANTHROPIC_MODEL": "claude-sonnet-4-6",
    "modelOverrides": { "claude-sonnet-4-6": "xylem-v1" }
  }
}
```

网关对未知模型名按 `auto` 处理，所以别名可以随便写。

**请求 401**：客户端没带平台 key。检查 `Authorization: Bearer <key>` 或 `X-Api-Key`，
key 取自 `~/.xylem/config.json` 的 `api_key`。

## 其它

**统计页数字不增长**：确认请求打到的是当前进程的端口；统计只在内存，重启清零。

**Release 装到旧版本**：`releases/latest` 有新版本 CDN 延迟，用 `XYLEM_VERSION=vX.Y.Z` 指定。

**控制台改了配置但没生效**：`PUT /api/config` 会整体覆盖；若页面加载的是旧数据，
刷新后重试，避免用过期快照覆盖新配置。
