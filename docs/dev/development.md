# 开发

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
