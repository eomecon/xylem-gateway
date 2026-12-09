# 发布

## 版本号

四段式 `MAJOR.MINOR.PATCH.BUILD`（如 `v2.1.1.0`）。第四段是本项目自加的
「构建段」，用来吸收不需要独立成版的改动。

| 段 | 什么时候动 | 例子 |
|---|---|---|
| MAJOR | 3.0 起：不兼容改动（2.x 期间不升 MAJOR，破坏性变更走 MINOR） | `2.x.x.x` → `3.0.0.0` |
| MINOR | 新增用户可见的能力（新入口、新 agent、新配置项）；2.x 期间含破坏性变更 | `2.1.1.0` → `2.2.0.0` |
| PATCH | 修复：原来给错结果的地方现在给对 | `2.1.1.0` → `2.1.2.0` |
| BUILD | 只在 MINOR/PATCH 都不动时递增：依赖升级、CI、文档、代码整理 | `2.1.1.0` → `2.1.1.1` |

**第四段不是 SemVer 的一部分**，只在前三段都不变时用。判断顺序永远是自上而下：先问要不要动
MAJOR，再问 MINOR，再问 PATCH，都不动才动 BUILD。四段都相同的发布没有意义——那种情况直接
把改动攒进下一个版本，不要发。

**只动了 BUILD 段的东西，默认不发版本。** 文档、CI 配置、测试基建、工具链这类改动
进 BUILD 段，意思是「不值得单独成版」——不是「凑齐了就得发一个」。发 BUILD 段要等
它跟 MINOR/PATCH 一起发，不是发它自己。所以文档改完不急着发：攒着，下次有功能或修复
的时候一起走。`2.1.0` 和 `2.1.0.0` 视为相等，缺省段按 0 算。

**为什么要第四段**：早先只有三段时，一次「改依赖 + 修 CI」的提交也要发一个版本，三段里的
PATCH 被这类改动占满，真正的修复反而挤不进去。加了第四段后，日常杂项落在 BUILD 上，
PATCH 只留给用户能感知的修复。第四段的正当用途是「**跟着别的段发**」，不是「单独发」。

**版本号不要跳着长**：一次发布只进一段。要发 `2.2.0.0` 就不要在同一批里发 `2.2.0.1`——
把改动攒起来。

**比较逻辑已经是通用的**：`internal/cli/update.go` 的 `versionParts` 按 `.` 拆成任意多段数字，
四段版本不需要改代码就能正确比较（`2.1.0` 与 `2.1.0.0` 视为相等，缺省段按 0 算）。

## 版本线（2026-12-09 修订）

- **2.x = 稳定前开发线。** 不承诺向后兼容；破坏性变更通过 MINOR 体现（例如 2.5 → 2.6 可以直接改 HTTP 接口、配置字段或 CLI 参数）。
- **3.0.0 = 第一个稳定版。** 自 3.0.0 起守 SemVer：只有破坏性变更才升 MAJOR。
- 四段号 `MAJOR.MINOR.PATCH.BUILD` 继续保留；`BUILD` 仍然只表示构建段（依赖升级、CI 调整、文档、代码整理这类不值得单独发版的改动）。
- 判断顺序不变：自上而下，一次发布只进一段。

## 待定：Go module 形态（推迟到 3.0 规划时决定）

现状记录，供届时判断：

- `go.mod` 的 module path 是 `github.com/eomecon/xylem-gateway`，**没有 `/v2` 后缀**
- 四段 tag（如 `v2.5.1.0`）不是合法 semver
- 实测：`go list -m github.com/eomecon/xylem-gateway@v2.5.1.0` 会解析成伪版本 `v1.0.1-0.2026…`，而不是该 tag

因此 2.x 期间本仓**不作为 Go module 对外分发**，只提供二进制、容器镜像与安装脚本。若 3.0 需要对外以库的形式分发，届时 module path 需改为 `github.com/eomecon/xylem-gateway/v3`，tag 用三段 `v3.0.0`。

## 流程

CHANGELOG 条目在**功能 PR 里**就写好了（写进 `[未发布]` 段，见 `docs/dev/workflow.md`
「CHANGELOG 条目跟着功能 PR 走」）。发版这一步**只做改名**，不写内容：

```bash
# 1) 把 CHANGELOG.md 的 [未发布] 改名为新版本段（加日期），中英两份都改
git add CHANGELOG.md docs/en/CHANGELOG.md
git commit -m "chore(release): vX.Y.Z.W"

# 2) 打 tag 并推送（tag 触发 release workflow）
git tag -a vX.Y.Z.W -m "vX.Y.Z.W: <一句话主题>"
git push origin main && git push origin vX.Y.Z.W

# 3) 等 Actions 完成，再补发布正文
gh release edit vX.Y.Z.W --notes-file notes.md
```

发版前确认 `[未发布]` 段里的条目确实都进了这一版 —— 攒了没发的改动（比如只动了 BUILD 段的
文档）应该留在 `[未发布]` 里，不跟着这一版走。

## 制品

`.github/workflows/release.yml` 交叉编译 darwin/linux/windows × amd64/arm64，产出：

```
xylem_darwin_arm64.tar.gz
xylem_darwin_amd64.tar.gz
xylem_linux_arm64.tar.gz
xylem_linux_amd64.tar.gz
xylem_windows_amd64.tar.gz
xylem_windows_arm64.tar.gz
checksums.txt
```

版本号通过 `-ldflags "-X github.com/eomecon/xylem-gateway/internal/cli.version=${tag}"` 注入，
`xylem version` 输出应与 tag 一致。

## 发布正文

六段式模板见 [`.github/RELEASE_NOTES_TEMPLATE.md`](../../.github/RELEASE_NOTES_TEMPLATE.md)：

1. 亮点
2. 新增
3. 修复
4. 破坏性变更
5. 升级
6. 校验

自动分类规则见 [`.github/release.yml`](../../.github/release.yml)。

正文支持 Markdown，变更清单末行请链到冻结的 CHANGELOG，而不是 main：

```markdown
- 详细条目见 [CHANGELOG.md 的 2.1.1.0 段](https://github.com/eomecon/xylem-gateway/blob/v2.1.1.0/CHANGELOG.md#2110---2026-12-07)
```

锚点由标题生成：小写、去标点（方括号、点）、空格转连字符。四段版本的锚点就是
`2110---<日期>`（四个点变三个连字符）。不确定时先核对：

```bash
curl -sL https://github.com/eomecon/xylem-gateway/blob/vX.Y.Z.W/CHANGELOG.md | grep 'id="user-content-'
```


## 验证发布

```bash
XYLEM_VERSION=vX.Y.Z.W XYLEM_INSTALL_DIR=/tmp/verify bash scripts/install.sh
/tmp/verify/xylem version          # 应等于 X.Y.Z.W
gh release view vX.Y.Z.W --json assets --jq '.assets[].name'
```

`releases/latest/download/...` 有 1–2 分钟 CDN 延迟，刚发布后若装到旧版属正常现象。
