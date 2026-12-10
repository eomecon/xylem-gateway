# superagent 知识库 P0.5：规范、决策、经验

> 目标不是"能检索"，而是**让所有 agent 和人都写出同一套风格的代码**。
> 与 ops 知识库无关：不复用 `ops/kb` 的库与语料，只复用底座（SurrealDB 实例、bge-small-zh 嵌入、RRF 融合参数）。

状态：草案，配合 `superagent-p0.md` 评审（Issue #23 / PR #24）。

---

## 1. 要解决的问题

编排层能跑任务之后，第二个问题会立刻出现：**每个 agent 写出来的代码风格都不一样**。规范写在 wiki 里没人看，写在 prompt 里会漂，靠 review 抓又太晚。

所以知识库的定位是：**执行期的上下文供给**，不是给人搜的文档站。

---

## 2. 三类内容，三种通道（这是本文最重要的一节）

把规范也丢进向量检索，是最常见的失败方式——agent 想不起来查，查了也可能排在后面。

| 类型 | 内容 | 到 agent 的方式 | 预算 |
|---|---|---|---|
| **规范 norm** | 命名、错误处理、目录结构、依赖边界、日志口径 | **每次任务全量注入**（不检索） | ≤ 3k tokens |
| **决策 adr** | 为什么这么做（选型、架构、取舍） | 检索，按需 | top 5 |
| **经验 lesson** | 踩过的坑、事故结论、调优记录 | 检索，按需 | top 5 |

硬规则：
- 规范超预算时**说明规范写太长了**，要拆，不是靠削减注入
- 检索没命中就不注入，不做"兜底塞几条"
- 每次注入的结果写进 trace，事后能回答"这次为什么这么写"

---

## 3. 唯一真相在 git，KB 只做索引

正文一律放仓内 `docs/kb/`，KB 只建索引与分发，**不反向写入、不允许只有 KB 里才有的内容**。

```
docs/kb/
  norms/      NORM-001-*.md  NORM-002-*.md
  adr/        ADR-001-*.md
  lessons/    LSN-001-*.md
```

理由：否则半年后会出现"KB 说 A、仓库写 B"，没人知道哪个对。索引可以重建，真相不能再造。

### front-matter（缺一不可）

```yaml
---
id: NORM-002
type: norm | adr | lesson
scope: global | proj/xylem-gateway
status: draft | active | deprecated
owner: e
updated: 2026-12-09
applies_to: ["**/*.go"]        # 可选，norm 用
enforced_by: lint:revive/xxx    # 可选，见第 5 节
---
```

`id` 不是装饰：review 要能说"违反 NORM-002"，agent 要能引用它，统计要能按它聚合。**没有编号的规范等于没有规范。**

`status` 只有三种：`draft`（还没想清楚/还没落地检查）、`active`（生效，可被引用）、`deprecated`（作废，检索默认不返回，但保留链接可追溯）。

---

## 4. 工具接口（MCP）

```
kb.norms(project)                 -> 该 scope 下所有 active 规范全文（带预算裁剪）
kb.search(q, scope, type?, k=5)   -> 决策/经验条目：id、标题、片段、出处路径
kb.get(id)                        -> 单条全文（追引用用）
```

刻意**没有** `kb.write`：写入走 git 提交，不走工具。P0 不做自动沉淀。

返回格式固定带上 `id` + `path` + `updated`，方便 agent 在报告里写"依据 ADR-007"。

---

## 5. 规范必须能落到检查上

光有知识库达不到"统一风格"，规范不落到检查上，三个月就烂。每条 `active` 规范必须至少对应一个可执行项：

| 落地形式 | 例子 |
|---|---|
| lint / CI 规则 | `revive` 规则、`golangci-lint` 配置、自定义 check 脚本 |
| review checklist | `docs/kb/checklists/` 下一条，PR 模板里勾选 |
| 代码模板 / 脚手架 | `xylem new` 生成的骨架必须符合 |

做不到的规范，`status` 只能是 `draft`。**允许有 draft，不允许有不起作用的 active。**

---

## 6. 索引管线（复用底座，另起库）

- 存储：同一台 SurrealDB，**独立库** `superagent_kb`（不复用 `ops/kb`）
- 切片：按 markdown 的 H2/H3 切，标题拼进块内容
- 向量：`BAAI/bge-small-zh-v1.5`（512 维，ONNX CPU），查询加 bge 指令前缀
- 关键词：标识符 BM25 ngram(2,4)（代码标识符用中文分词没意义）
- 融合：RRF，k=60、w=0.5（沿用已验证参数）
- 增量：按 git commit 触发，只重建变更文件的块；删除即失效（`status: deprecated` 保留记录）
- 表：`kb_doc{id,type,scope,status,owner,updated,path}`、`kb_chunk{doc,heading,text,embedding,tokens}`

**代码本身不进这个库。** 代码定位用 ripgrep + 符号索引（ctags/LSP），那个又准又快，还不用维护嵌入。向量只装语义层内容。

---

## 7. 验收（硬指标）

1. **零提示测试**：不告诉 agent 任何规范，让它在 `xylem-gateway` 里写一个 PR，事后统计它的改动能对上多少条 `active` 规范 id（目标：至少命中 3 条，且无违反）
2. **规范可执行**：把 3 条规范做成 lint/checklist，提交前自动跑，违规能被拦下
3. **检索质量**：10 条真实提问（"为什么网关不做重排""日志该用什么字段"），hit@3 ≥ 8/10
4. **注入成本**：单次任务注入的规范 ≤ 3k tokens，可被 trace 验证
5. **单一真相**：随机抽 5 条规范，KB 内容与仓内文件逐字一致

---

## 8. P0.5 明确不做

- 自动抓取（wiki / 网页 / 聊天记录）——语料必须人工策展
- LLM 自动沉淀"这次学到什么"——噪音大于价值，等规范稳定后再看
- 代码符号索引 / AST 检索
- 多用户权限、私有/公开可见性
- 跨项目推荐（"别的项目怎么做"）
- 规范自动改写或合并

---

## 9. 与其它部件的关系

| 部件 | 关系 |
|---|---|
| `toolkit` | 能力目录（加载哪个技能）；KB 是**状态**，在 catalog 里作为内置 MCP server 登记，不写成 skill |
| `gateway` | 只做模型路由，不承载存储 |
| `memory`（下阶段） | KB 是共享的项目知识；memory 是 agent 自己的事实与偏好，按 agent/用户分区、可遗忘。两者表结构独立 |
| `ops/kb` | 无关。只复用同一套嵌入模型与融合参数 |
