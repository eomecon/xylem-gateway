# AGENTS.md

给 AI 编码代理（Codex CLI / Claude Code / Cursor 等）的项目约定。**先读这里再改代码。**

## 先安装 xgo-dev 技能（必须）

本仓库全部实现代码是 XGo（`.xgo` + yap Classfile）。动手前先加载官方实践技能，
按它的规范写代码，而不是照 Go 的习惯硬写。地址：

```
https://github.com/eomecon/xgo-dev
```

```bash
# 推荐：用 skills CLI 安装（Claude Code / Cursor）
npx skills add eomecon/xgo-dev -g -a claude-code
npx skills add eomecon/xgo-dev -g -a cursor

# 手动安装
git clone https://github.com/eomecon/xgo-dev.git
mkdir -p ~/.claude/skills && cp -R xgo-dev/skills/xgo-dev ~/.claude/skills/xgo-dev
```

技能覆盖：Mini Spec（日常写法）、Classfile（yap / cobra / gsh / spx）、
Domain Text Literals（json / tpl / regexp 反引号标签）、LLGo（c" / py"，需 -llgo）、
XGo 1.8 语法（`for..in`、autoclosure、autolambda）与 agentic 工作流。

**本仓库相关的三条**（技能里的硬约束）：
- yap 是 Classfile：文件名即路由，不要写 `package main` / `func main`
- `.yap` 里只做「解析 + 调 handler」，业务逻辑放 `.xgo`
- Domain Text 的反引号标签与 LLGo 的 c" / py" 不是一回事；本仓库不需要 -llgo

## 项目是什么

本地 AI 路由网关：对外提供 OpenAI `POST /v1/chat/completions`、Anthropic `POST /v1/messages`、
OpenAI Responses `POST /v1/responses` 三套入口，按「智能选型 / 指定模型 / `provider:model`」路由到真实上游；
自带 Linear 风格控制台（`/ui/`）与 `xylem` CLI（TUI 选择 Agent 与模型并写配置）。

技术栈：**XGo（yap Classfile + `.xgo`）+ Go 生态库**。默认端口 `10178`。

## 目录与分层

```
app/                  yap 应用包：main.yap + 路由 .yap（全部生成，勿手改）
routes/routes.json    路由唯一清单
scripts/gen_routes.py 路由生成器（--check 供 CI）
internal/core/        领域层：注册表、路由选择、上游客户端、统计、配置
internal/protocol/    协议层：Anthropic / Responses ↔ 内部 Chat
internal/httpapi/     HTTP 适配层：一路由一个 net/http handler
internal/install/     分发层：安装脚本模板（assets/install.sh）+ 二进制下载
internal/web/         控制台静态资源（public/ 经 go:embed 打包）
internal/cli/         命令实现（cobra 子命令 + bubbletea TUI）
app/commands.xgo      cobra 子命令树与 main()
```

规则：
- 实现代码写 `.xgo`；`.go` 只允许 `xgo_autogen.go`（生成物）和 `*_test.go`
- 领域逻辑不要塞进 `.yap`；`.yap` 只做「调用一个 handler」
- 各层依赖方向：`app(commands) → internal/cli`，`httpapi → protocol/core/install/web`，禁止反向依赖

## 构建 / 运行 / 测试

```bash
unset GOROOT                       # 本机 gvm 会设置旧 GOROOT，必须清掉

xgo build -o xylem ./app           # 单二进制：网关 + CLI（必须带 -o，app 是目录名）
go build ./... && go test ./...    # 编译 + 单测（含生成物）
go vet ./...

./xylem serve                      # 启动网关，监听 :10178，控制台 /ui/
./xylem                            # TUI：选 Agent → 选模型 → 写入配置
./xylem status                     # 网关状态 / 可用模型 / 各 Agent 当前配置
```

**改了 `.xgo` 必须重跑对应的 `xgo build <pkg>`** 更新 `xgo_autogen.go`，否则 `go build` 用的是旧代码。
包列表：`./internal/core ./internal/protocol ./internal/httpapi ./internal/install ./internal/web ./cmd/xylem`。

## 代码规范（XGo 纯血）

- 字符串拼接用 `"${a} = ${b}"`，不用 `fmt.Sprintf`（宽度/精度格式化除外）
- 字面量优先 `[1,2,3]` / `{"k": v}`，但**依赖外层类型推导**的地方（结构体字段、`map[string]any` 嵌套）保持原样
- **不要**把 `if err != nil` 改成 `!`：库层必须把 error 返回给调用方，`!` 是 panic 语义
- 不用 `for..in` 替换 `for _, x := range` 除非值语义明确（`for v in xs` 绑定的是**值**不是索引）
- 错误用已有类型：`core.BadRequestError{Message: ...}` / `core.NotFoundError{...}`，状态码由 `core.ErrStatus` 决定

## 路由怎么加/改

1. 改 `routes/routes.json`（唯一入口），`file` 是 yap 文件名，`handler` 是 `internal/httpapi` 里的函数
2. 在 `internal/httpapi/handlers.xgo` 实现 handler（签名 `func(w http.ResponseWriter, r *http.Request[, params...])`）
3. `python3 scripts/gen_routes.py` 生成到 `app/`
4. 带路径参数的在清单里写 `params: ["name"]`，生成器会展开 `this.Context.Param("name")`

注意（已实测）：yap **只注册包目录下的 `.yap`**，子目录、软链、`yap/` 目录都不生效；
所以整个应用放在 `app/` 包，根目录保持干净。

## 配置与数据

- 配置：`~/.xylem/config.json`（目录 0700 / 文件 0600），env `AI_GATEWAY_CONFIG` 可覆盖
- 旧版仓库内 `config.json` 会在首次加载时自动迁移（旧文件保留）
- 配置文件里含平台 key 与厂商 key：**不要提交、不要打印、不要写进日志或测试夹具**
- `GET /api/config` 对 key 做掩码；保存时若仍是掩码值则保留原值

## 验证清单（改完必须跑）

```bash
python3 scripts/gen_routes.py --check      # 路由清单与生成物一致
go build ./... && go test ./...
curl -s localhost:10178/health             # {"status":"ok"}
curl -s -H "Authorization: Bearer <key>" localhost:10178/v1/models
curl -s -o /dev/null -w "%{http_code}\n" localhost:10178/ui/
```

涉及 Agent 接入时额外验证：
- Claude Code：`claude -p "只回复两个字：收到"`
- Codex CLI：`codex exec "只回复两个字：收到"`（走 `/v1/responses`）
- 统计页 `GET /api/stats` 应出现对应记录（`client` 字段能识别 Claude Code / Codex CLI）

## 发布

```bash
# 1) 更新 CHANGELOG.md（Keep a Changelog）
# 2) git commit
# 3) 打 tag 触发 .github/workflows/release.yml
git tag -a vX.Y.Z -m "vX.Y.Z: <主题>" && git push origin main && git push origin vX.Y.Z
gh release edit vX.Y.Z --notes-file /tmp/notes.md     # 正文按六段式模板
```

版本号 SemVer；发布正文模板见 `.github/RELEASE_NOTES_TEMPLATE.md`，自动分类见 `.github/release.yml`。

## 已知坑

1. **GOROOT**：本机 shell 带 `GOROOT=.../go1.27.1`，不 `unset GOROOT` 会报版本不匹配
2. **`xgo build ./app` 不加 `-o`** → `build output "app" already exists and is a directory`
3. **codex 常驻 app-server 缓存旧 provider**：改完 `~/.codex/config.toml` 若 TUI 报
   `model provider ... is no longer configured`，执行 `pkill -f 'codex app-server'` 后重开
4. **Claude Code 未知模型名**：`ANTHROPIC_MODEL` 必须是它认识的 ID（用 `claude-sonnet-4-6`），
   真实别名放 `modelOverrides`；网关对未知模型名按智能选型处理
5. **Release CDN 延迟**：新建 Release 后 1–2 分钟内 `releases/latest/download/...` 可能仍是上一版
6. **不要用 `pkill` 从网关进程内杀自己**：用 `kill <pid>` 或外部进程管理器

## 提交约定

- 只用中文写清「做了什么 + 为什么」，一行标题 + 必要时要点
- 不主动 `git push`，除非用户明确要求发布
- 提交前确认 `config.json`（含密钥）未被测试写脏
