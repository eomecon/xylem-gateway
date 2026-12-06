# vX.Y.Z — <一句话主题>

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
# CLI
curl -fsSL https://raw.githubusercontent.com/eomecon/xylem-gateway/main/scripts/install.sh | bash

# 网关（二进制）
curl -fsSL -o ai-gateway.tar.gz \
  https://github.com/eomecon/xylem-gateway/releases/download/vX.Y.Z/ai-gateway_$(uname -s | tr 'A-Z' 'a-z')_$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/').tar.gz
tar xzf ai-gateway.tar.gz
```

## 校验

```bash
curl -fsSL https://github.com/eomecon/xylem-gateway/releases/download/vX.Y.Z/checksums.txt
shasum -a 256 xylem_*.tar.gz ai-gateway_*.tar.gz
```

## 变更清单
- <commit 摘要，或指向 CHANGELOG.md 对应段落>
