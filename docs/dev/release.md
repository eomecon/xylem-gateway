# 发布

## 版本号

遵循 SemVer：修复 → PATCH，新增能力 → MINOR，不兼容改动 → MAJOR（0.x 阶段按 MINOR 处理不兼容）。

## 流程

```bash
# 1) 把 CHANGELOG.md 的 [Unreleased] 整理成新版本段
git add CHANGELOG.md
git commit -m "chore(release): vX.Y.Z"

# 2) 打 tag 并推送（tag 触发 release workflow）
git tag -a vX.Y.Z -m "vX.Y.Z: <一句话主题>"
git push origin main && git push origin vX.Y.Z

# 3) 等 Actions 完成，再补发布正文
gh release edit vX.Y.Z --notes-file notes.md
```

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

## 验证发布

```bash
XYLEM_VERSION=vX.Y.Z XYLEM_INSTALL_DIR=/tmp/verify bash scripts/install.sh
/tmp/verify/xylem version          # 应等于 X.Y.Z
gh release view vX.Y.Z --json assets --jq '.assets[].name'
```

`releases/latest/download/...` 有 1–2 分钟 CDN 延迟，刚发布后若装到旧版属正常现象。
