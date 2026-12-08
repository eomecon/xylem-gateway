# 文档

项目文档按用途分三类，语言入口见 [English](en/README.md)。

## 使用

面向部署与日常操作：

- [配置](guide/configuration.md) — `~/.xylem/config.json` 字段、权限、迁移
- [CLI](guide/cli.md) — 子命令、参数优先级、写入位置
- [排错](guide/troubleshooting.md) — 常见问题与已知坑

## 设计

面向理解实现：

- [架构](design/architecture.md) — 数据流、分层职责、目录约定、生成物
- [协议入口](design/protocols.md) — 三套入口、请求转换、SSE、鉴权现状
- [路由](design/routing.md) — 寻址方式、优先级、兜底、停用开关

## 开发

面向参与开发与发版：

- [开发](dev/development.md) — 工具链、构建、加路由、代码规范
- [流程](dev/workflow.md) — Issue → 分支 → PR → 合并 → 发版
- [发布](dev/release.md) — 版本号、tag 流程、发布正文

## English

- [README](en/README.md)
- [Changelog](en/CHANGELOG.md)
