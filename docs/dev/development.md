# 开发

## 工具链

- Go 1.27+
- [XGo](https://github.com/goplus/xgo) 1.8+（`xgo build` 生成 `xgo_autogen.go`）
- Python 3（仅用于路由生成脚本）

本机若装有 gvm 等工具会设置旧 `GOROOT`，构建前先 `unset GOROOT`。

## 构建与运行

```bash
unset GOROOT
xgo build -o xylem ./app        # 必须带 -o：app 是目录名
./xylem serve                   # :10178，控制台 /ui/
```

### Makefile 快捷指令

仓库根目录的 `Makefile` 已封装上面的步骤（内部 `unexport GOROOT`，不必每次手动清理）：

```bash
make                  # 同 make build
make help             # 列出全部目标
make build            # 编译 ./app，版本号取自 git describe
make run PORT=8080    # 编译后 serve 到指定端口
make serve            # 不重编，直接起已有的 ./xylem
make tui / status     # 交互式接入 / 网关与 Agent 状态
make autogen          # 改了 .xgo 后刷新各包 xgo_autogen.go
make gen              # 由 routes/routes.json 重生成 app/*.yap
make check            # 提交前门禁，与 CI 同一套检查
make test / vet / fmt
make dev              # 监听 .xgo，改动即重编 ./xylem
make snapshot         # 交叉编译 6 平台 tar.gz + checksums 到 dist/
make clean / clean-gen / install-deps
```

`make check` 失败项与 CI 的 `test` job 等价；`make snapshot` 产物结构与
`release.yml` 一致（`xylem_<os>_<arch>.tar.gz`），可在本地先验证发版产物。

改了 `.xgo` 需要重新生成对应包的 `xgo_autogen.go`：

```bash
for pkg in ./internal/core ./internal/protocol ./internal/httpapi \
           ./internal/install ./internal/web ./internal/cli; do
  xgo build "$pkg"
done
xgo build -o xylem ./app
```

CI 只校验生成物存在；重新生成必须在本地做（上游 xgo 模块无法 `go install`）。

## 验证清单

```bash
python3 scripts/gen_routes.py --check
go build ./... && go test ./...
go vet ./...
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

1. 在 `routes/routes.json` 加一条：`file`（yap 文件名）、`handler`（handler 函数名）、
   `method`、`params`（路径参数名）
2. 在 `internal/httpapi/handlers.xgo` 实现 `func(w http.ResponseWriter, r *http.Request[, params...])`
3. `python3 scripts/gen_routes.py` 生成 `app/*.yap` 与 `app/serve_gen.xgo`

`.yap` 只做「解析 + 调 handler」，业务逻辑写在 `.xgo`。

## 代码规范

- 实现代码只写 `.xgo`；`.go` 仅限 `xgo_autogen.go` 与 `*_test.go`
- 字符串拼接用 `"${a} = ${b}"`，不用 `fmt.Sprintf`（格式化宽度/精度除外）
- 库层返回 error，不用 `!`（`!` 是 panic 语义）
- 错误使用 `core.BadRequestError{Message: ...}` / `core.NotFoundError{...}`，状态码由 `core.ErrStatus` 决定
- 提交前确认 `config.json` 未被测试写脏，且没有 key 进入版本库

更完整的约定见 [`AGENTS.md`](../../AGENTS.md)。
