# 开发

## 从零到第一个 PR

完整流程见 [流程](workflow.md)（Issue → 分支 → PR → 合并 → 发版）。这里是最短路径：

```bash
# 1. 开 Issue（写清现象、期望、范围、验收）
gh issue create --title "fix: 流式首字延迟高" --body-file issue.md --label bug

# 2. 分支（一个 Issue 一个分支）
git switch -c fix/stream-first-token-latency

# 3. 改代码、提交（提交约定见 AGENTS.md）
make check                      # 提交前的门禁
git commit -F commit-msg.txt

# 4. 提 PR（描述写清 为什么 / 怎么验的 / 影响面）
gh pr create --title "fix: 流式首字延迟高" --body-file pr.md

# 5. 合并后收尾
git checkout main && git pull && git branch -d fix/stream-first-token-latency
```

**Issue 和 PR 的正文一律写文件再提交**（`--body-file`），不内联 `-b "…"`：
正文里要带代码块和缩进，内联引号会把它弄坏。这跟 `git commit -F` 同理。

## 工具链

- Go 1.27+
- Python 3（仅用于少量脚本）

本机若装有 gvm 等工具会设置旧 `GOROOT`，构建前先 `unset GOROOT`。

## 构建与运行

```bash
unset GOROOT
go build -o xylem ./app
./xylem serve                   # :10178，控制台 /ui/
```

改完代码直接 `go build`，没有生成步骤。只有改动 `routes/routes.json` 时才需要
`make gen`（重新生成 `app/routes_gen.go`）。

## 验证清单

```bash
go run ./tools/genroutes --check
go build ./... && go vet ./... && go test ./...
test -z "$(gofmt -l $(find . -name '*.go' -not -path './.git/*'))"
curl -s localhost:10178/health
curl -s -o /dev/null -w "%{http_code}\n" localhost:10178/ui/
```

涉及 Agent 接入时再跑：

```bash
claude -p "只回复两个字：收到"
codex exec "只回复两个字：收到"
curl -s localhost:10178/api/stats        # 应出现对应记录
```

## 端到端测试（容器化）

上面那组命令会动到真实环境：真实 agent 会写 `~/.claude/settings.json`，真实网关用真配置和真账本，
真实上游烧额度。想重复验证又不动机器，用容器化的 e2e：

```bash
make e2e          # mock 上游：不烧额度、不连外网、不碰宿主
```

它把网关、假上游、断言客户端都放进同一个容器网络里，断言包括：

- 网关把请求正确转给上游，答案原样到达
- 流式帧存在、正常结束
- **首字延迟**：假上游先睡 2 秒再吐第一块，客户端必须在 2 秒左右拿到第一个**带内容**的帧，
  而不是等整个答案（缓冲式实现会在这里露馅）
- **宿主未被污染**：跑完宿主的 agent 配置文件 mtime 没变

需要容器运行时。podman 和 docker 都能用，脚本自动挑一个**真正可用**的：

```bash
make e2e                      # 自动选
CONTAINER_RUNTIME=docker make e2e   # 强制指定
```

「可用」不等于「装了」：podman 把自有网络上的名字解析交给 `aardvark-dns` 这个独立包，
有些发行版不带它（Deepin 就不带）。缺了它容器起得来但互相解析不了，测试会报
「网关没起来」—— 看着像网关坏了，其实是个缺包。所以检测会看这个能力在不在，
podman 不可用就自动退到 docker。

要装 podman 的话：

```bash
sudo apt-get install -y podman      # Debian / Ubuntu / Deepin
sudo dnf install -y podman          # Fedora / RHEL
brew install podman && podman machine start   # macOS
```

> **不把 e2e 放进 CI。** 它要构建镜像、起容器，对每次 push 来说又重又慢，而且
> podman 的容器网络还要 aardvark-dns 这个 DNS 帮助包，不是每个 runner 都有。
> 按需跑：新功能落地后 `make e2e`，加 `E2E_AGENT=claude` 就把 agent 也一起测。
> CI 里跑的是单测那层（`make check`），不含容器。

依赖扫描同理放本地（`make vuln`）。govulncheck 每次要从网上拉工具链，
会因为跟这次改动无关的原因失败——CI 红了分不清是不是自己的锅。

### 连 agent 一起测

默认只测网关。加上 `E2E_AGENT` 会把 agent 也放进容器 —— agent 才是宿主测试隔离不掉的那部分
（它会写自己的 settings 和会话状态）。容器里 agent 的 HOME 是容器自己的目录，宿主的
`~/.claude` 一个字节都不动：

```bash
E2E_AGENT=claude make e2e          # 真实 Claude Code 2.1.339
E2E_AGENT=codex  make e2e          # Codex CLI
```

agent 镜像比较大、跑得慢，所以默认不开——网关那层改动最常见，agent 集成按需跑。

### 真实上游

默认用假上游。要打真实上游必须**显式给凭据**——不提供就拒绝跑，免得不小心烧额度：

```bash
E2E_MODE=real \
E2E_UPSTREAM_URL=https://your-upstream/api \
E2E_UPSTREAM_KEY=sk-... \
E2E_UPSTREAM_MODEL=your-model \
make e2e
```

key 只以环境变量传给容器，不会写进测试配置文件。

## 新增路由

1. 在 `routes/routes.json` 加一条：`method`、`path`（路径参数写 `{name}`）、`handler`（函数名）、
   `desc`（一句话说明）
2. 在 `internal/httpapi/handlers.go` 实现 `func(w http.ResponseWriter, r *http.Request[, params...])`，
   路径参数按 `{name}` 出现顺序追加到参数表
3. `make gen` 重新生成 `app/routes_gen.go`（`mount(mux)` 里每个路由一行，带参数的路由自动
   用 `r.PathValue` 取值）

生成文件是 `app/routes_gen.go`，只做「注册 + 调 handler」，业务逻辑写在 `internal/httpapi`。

## 代码规范

- 全部是标准 Go：`gofmt` / `go vet` / `go test` 直接跑，没有语言扩展
- 字符串拼接用 `fmt.Sprintf`（需要保持字面量的 `${...}` 时显式转义或常量拼接）
- 库层返回 error；错误用 `core.BadRequestError{Message: ...}` / `core.NotFoundError{...}`，
  状态码由 `core.ErrStatus` 决定
- 提交前确认 `config.json` 未被测试写脏，且没有 key 进入版本库

更完整的约定见 [`AGENTS.md`](../../AGENTS.md)。
