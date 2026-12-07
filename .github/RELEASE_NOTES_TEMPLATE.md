# vX.Y.Z.W — <一句话主题>

<!-- 用法：复制本文件为 dist 前的发布正文，或 gh release create --notes-file 引用。
     只写使用者关心的内容；内部折腾（重命名变量、调格式）不必出现在这里。 -->

## 亮点
- <本次最值得说的一件事，用结果描述，不用过程>
- <第二件>

## 新增
- <能力 / 端点 / 命令>（`涉及入口`）

## 修复
- <问题现象> → <现在的行为>

## 破坏性变更
<!-- 没有就整段删掉 -->
- <旧写法/旧行为> 不再生效，迁移方式：<一步操作>

## 升级

```bash
# CLI 与网关是同一个二进制：装好后 `xylem serve` 就是网关
curl -fsSL https://raw.githubusercontent.com/eomecon/xylem-gateway/main/scripts/install.sh | bash
xylem version
```

## 校验

```bash
curl -fsSL https://github.com/eomecon/xylem-gateway/releases/download/vX.Y.Z.W/checksums.txt
shasum -a 256 xylem_*.tar.gz
```

## 变更清单
- <commit 摘要>
- 详细条目见 [CHANGELOG.md 的 X.Y.Z.W 段](https://github.com/eomecon/xylem-gateway/blob/vX.Y.Z.W/CHANGELOG.md#锚点)

<!-- CHANGELOG 链接：指向 tag（冻结），不要指 main。锚点由标题生成：小写、去标点（方括号/点）、
     空格转连字符。例：`## [2.1.1.0] - 2026-12-07` → `#2110---2026-12-07`；
     发布前用 `curl -sL <blob 页> | grep 'id="user-content-'` 核对。 -->
