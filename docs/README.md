# 文档

项目文档按用途分三类，语言入口见 [English](en/README.md)。

## 使用

面向部署与日常操作：

- [配置](guide/configuration.md) — `~/.xylem/config.json` 字段、权限、迁移
- [CLI](guide/cli.md) — 子命令、参数优先级、写入位置
- [排错](guide/troubleshooting.md) — 常见问题与已知坑
- [SurrealDB 集成](guide/surrealdb.md) — Docker Compose / 本地两种启动、配置字段、认证与排错

## 设计

面向理解实现：

- [架构](design/architecture.md) — 数据流、分层职责、目录约定、生成物
- [协议入口](design/protocols.md) — 三套入口、请求转换、SSE、鉴权现状
- [路由](design/routing.md) — 寻址方式、优先级、兜底、停用开关
- [不可用模型的阶梯式冷却](design/unavailable-cooldown.md) — 设计：连续失败升档 1m→5m→10m→30m，连续恢复降档，Retry-After 直接用
- [多厂商 Prompt Caching 适配](design/prompt-caching.md) — 各家缓存协议差异、内部表示、上游注入策略、优先级
- [滑动窗口死循环熔断](design/loop-breaker.md) — 会话识别、轮次签名、判定规则、合成拦截响应
- [执行轨迹结构化沉淀](design/trajectory-store.md) — 旁路抓取、trajectory/step_event/rule 三表、solved_by 图边
- [知识库查询与主动注入](design/knowledge-query.md) — 查询 API、主动注入、和熔断协同

## 开发

面向参与开发与发版：

- [开发](dev/development.md) — 工具链、构建、加路由、代码规范
- [流程](dev/workflow.md) — Issue → 分支 → PR → 合并 → 发版
- [发布](dev/release.md) — 版本号、tag 流程、发布正文
- [执行轨迹](dev/traces/README.md) — 一次任务怎么找到答案的、哪里绕了路，供下次同类任务复用

## English

- [README](en/README.md)
- [Changelog](en/CHANGELOG.md)
