# xylem-skill v1：工具包技能的单文件分节格式

状态：设计已定稿，参考实现已落地（`internal/skillfile`），尚未接入 API。
日期：2026-12-10

## 一句话

一个技能 = 一个自包含文件：JSON 头放元数据，正文按 `:::section` 切成可单独寻址、单独哈希的小节。
目录接口只列小节，正文按小节取 —— 这是「按需加载」落到字节级的做法。

## 为什么不能再用 SKILL.md + catalog.json

现状是把一个技能写成两处：正文在 `toolkit/<name>/SKILL.md`，路由元数据（triggers / tier /
domain / actions / tags / sha256）在外置 `toolkit/catalog.json`。实测三个问题：

1. **双写会漂移**。加一个技能要同时改文件和 catalog，`scripts/update-catalog-hashes.py`
   就是为了擦这个屁股存在的。元数据天生属于这个技能，不该由另一个文件转述。
2. **只能整篇交付**。`code-review` 7158 字节，`repo-audit` 7318 字节，全部塞给 agent。
   但审查一个 Go 改动只需要 `<Go>` 那 2444 字节，审查一个 TS 改动只需要 586 字节。
3. **整篇一个哈希**。改一个错别字，整篇 sha256 变，所有客户端缓存一起失效。

第 2 条是腾讯点：现在 `catalog.json` 里一个技能只有一个 `sha256`，API 也只能返回整篇。

## 格式

```
--- xylem-skill v1 ---
{
  "name": "code-review",
  "version": "1.2.0",
  "summary": "Review a change and report only what breaks",
  "triggers": ["review", "审查"],
  "tier": "work",
  "domain": "coding",
  "actions": ["review"],
  "tags": ["quality"],
  "requires": ["read_file", "git_diff"],
  "verify": "make check",
  "include": ["_shared/quality#tool-discipline"]
}
--- body ---

You review changes. Report findings, not praise.

:::section id=what-to-review title="What to review"
Read the diff first. Then its callers.
:::

:::section id=language-rules--go title="Go (*.go)" when="*.go"
Check error wrapping and defer ordering.
:::

:::section id=output always title="Output format"
One line per finding: file:line — what breaks.
:::
```

三条硬规则：

- **头是 JSON，不是 YAML**。仓里已经有 JSON 解析器，没有 YAML 依赖；字段名拼错直接报错
  （`DisallowUnknownFields`），而 YAML 会静默忽略 —— 一个拼成 `triigers` 的触发词永远不命中，
  这种 bug 要查一周。
- **`--- body ---` 之后一直到底**，不再需要闭合标记，文件被打断一眼能看出来。
- **`:section` 围栏不依赖标题层级**。用 `:::` 而不是 `## [id] title`，因为正文里本来就有
  `##` 标题，嵌套层级会被 markdown 规则绑架；`:::` 围栏下 `##` 只是普通内容。

### 头字段

| 字段 | 必填 | 用途 |
|---|---|---|
| `name` | ✅ | 目录 id，`^[a-z0-9][a-z0-9-]*$` |
| `summary` | ✅ | 一句话说明，列表和路由都用 |
| `tier` | ✅ | `light`（路由/轻活）或 `work`（真正干活），两档模型的分派依据 |
| `triggers` | | 命中即 +3.0 分，中英混写 |
| `domain` `actions` `tags` `scope` | | 路由打分的其余维度，语义与现状一致 |
| `version` | | 语义化版本，导入时可比较 |
| `requires` | | 需要的工具（`read_file`、`git_diff`…）；缺工具的技能不该被选中 |
| `verify` | | 证明输出正确的命令，review 时不用猜「怎么验的」 |
| `include` | | 引用别的技能里的小节，见下 |

小节的数量、字节数、哈希**不写进头**，全部由解析正文得到。这是刻意的：写了就会和正文不一致，
而现状的漂移正是这么来的。

### 小节

```
:::section id=<id> [title="..."] [when="*.go, *.ts"] [always]
正文 markdown
:::
```

- `id` 必填，同一技能内唯一（重复直接报错，否则 `?section=rules` 会静默返回第一个）。
- `when` 是适用条件（扩展名、子命令）。路由和导入方都用它跳过不可能命中的小节 —— 这就是
  7158 字节变成 2444 字节的地方。
- `always` 表示无论请求哪一节都要带上（输出格式、纪律条款）。
- **头段（第一个 `:::` 之前）永远随任意小节一起发送**，因为它是技能的前提。只发一节不带前提，
  是让 agent 断章取义的最快方式。

每个小节独立算 `sha256(id + "\x00" + text)`：改一节只让那一节失效。

## 按需加载分三层

1. **列表**（`GET /api/toolkit`）：只返回 `CatalogEntry`，含每个小节的 `id / title / when /
   bytes / sha256`，不含正文。现在一个有 9 节的技能，列表只多几百字节。
2. **取一节**（`GET /api/toolkit/{name}?section=language-rules--go`）：返回头段 + 该节 + 所有
   `always` 节，带该节的 ETag；`If-None-Match` 命中直接 304。
3. **整篇**（`GET /api/toolkit/{name}`）：不带参数时保持现状，向后兼容。

`Skill.Select(ids...)` 就是第 2 步的实现，输出是干净的 markdown（围栏标记不外泄）。

## include：消灭复制

实测 `code-review` 和 `repo-audit` 有四个小节完全相同：

```
repo-audit#language-rules--default            == code-review#language-rules--default   (406B)
repo-audit#language-rules--go                 == code-review#language-rules--go        (2444B)
repo-audit#language-rules--typescript-javascript == code-review#…                       (586B)
repo-audit#language-rules                    == code-review#language-rules            (100B)
```

合计 3536 字节纯复制。`include: ["code-review#language-rules--go"]` 让一处维护、两处引用。

语法 `[source!]skill#section`：

```
code-review#language-rules--go                  同目录
xylem-toolkit!code-review#language-rules--go    另一个仓库 / 来源
https://git.example/r.git!code-review#go        直接写 URL
```

`!` 选作来源分隔符，因为它不可能出现在技能名、小节 id 或 git URL 里——写错哪一段都不会
产生歧义。解析只做语法校验，取内容交给 `Resolver`（`Resolve(source, skill)`），
所以「从哪拿」是调用方的事，格式层不含网络代码。这就是跨仓 include 的实现方式。

展开规则（`Skill.Expand`）：

- 只展开一层，不递归——被引用的技能自己的 `include` 不跟进；因此环不可能出现。
- 展开出的节标 `Derived`，`Render` 拒绝写回文件；标 `Source`，能追到出处。
- 同 id 已存在且内容相同 → 跳过；内容不同 → 报错，不静默覆盖。
- 引用自己 → 报错。

## 迁移状态

仓库内 `toolkit/` 已整体迁移完成：`catalog.json` + 8 个 `<name>/SKILL.md` 已删除，
替换为 8 个 `<name>.xskill`（64 个分节，33520 B → 39006 B，+16% 是围栏与头部元数据的
成本）。`toolkit/router/`（含 `{{catalog}}` 占位的路由模板）和 `toolkit/scripts/`
不是技能，不在 catalog 里，按原样保留。

`xylem toolkit convert <dir> [--write] [--prune]` 是迁移入口：默认干跑，`--write` 落盘，
`--prune` 顺带删掉旧目录与 `catalog.json`。幂等——已转换且内容一致的文件计为 unchanged。

`?section=` 端点尚未上线（拍板：有需要再上线）。格式层已经支持（`Select(ids...)`），
等接口需要时再接，不必先改文件。

## 与现有系统怎么接

参考实现：`internal/skillfile`（`Parse` / `Render` / `Validate` / `Select` / `Catalog` /
`ConvertLegacy`），零新依赖。

| 位置 | 改动 |
|---|---|
| `internal/core/toolkit.go` | `ToolkitSkill` 增加 `Sections []SectionRef`；`Body` 语义不变 |
| `internal/store/toolkit.go` | 表是 `SCHEMALESS`，加 `sections` 字段即可，无需迁移 |
| `internal/httpapi/toolkit.go` | 已接：目录读 `.xskill`、单条返回渲染后的 markdown、导入时转换。待接：`?section=` / `?sections=a,b`、列表带 sections、节级 ETag |
| `internal/httpapi/toolkit_rank.go` | 打分维度不变；可加「按 `when` 过滤不可能命中的小节」 |
| 导入/同步 | 已接：优先读 `.xskill`；只给 `SKILL.md` 时走 `ConvertLegacy` 并在落盘前转换 |

`ConvertLegacy` 已经实现并跑通仓库内全部 8 个技能，转换后 `Validate` + `Render` + 重新
`Parse` 往返一致。

## 转换实测（`go test ./internal/skillfile -run TestConvertRealToolkit -v`）

```
lazy-coding   2711B whole | head  257B |  2 sections | largest the-smallest-complete-change 2032B (84%)
code-review   7158B whole | head  234B |  9 sections | largest language-rules--go           2444B (37%)
repo-audit    7318B whole | head  283B |  8 sections | largest language-rules--go           2444B (37%)
debt-harvest  1892B whole | head  202B |  4 sections | largest output-format                 610B (43%)
mutex-check   5639B whole | head  262B | 14 sections | largest output-format                1373B (29%)
debug         3013B whole | head  128B | 10 sections | largest examples                      346B (16%)
test-write    3011B whole | head  104B |  9 sections | largest output-format                 639B (25%)
doc-write     2778B whole | head  106B |  8 sections | largest the-reader-s-questions        514B (22%)
```

`debug` 最典型：3013 字节的文档，取一节（前提 128B + 最大节 346B）只要 474 字节，省 84%。
`lazy-coding` 只有两节且最大节占 84%，这种短技能按节取收益有限 —— 格式不假装对所有技能
都是 5 倍收益。

## 明确不做

- **多文件技能包**。`GET /api/toolkit/{name}` 返回一份东西，支持文件和目录只会让导入、
  哈希、同步都变复杂。需要附件就放进小节正文。
- **精确 token 计数**。`Tokens` 是 4 字符/token 的估算。精确计数要绑定具体模型，
  而技能要服务多个厂商。
- **递归 include**。一层够用，两层以上就要处理环、顺序、覆盖（谁赢？），收益不值这个复杂度。
- **把 `when` 变成自动执行**。它只是提示，路由仍由 `toolkit_rank.go` 的确定性打分决定。

## 拍板结果（已执行）

1. **`toolkit/` 整体迁成 `.xskill`** —— 已完成。仓库里看到的就是格式本身，运行时不再转换。
   `SKILL.md` 只在导入口被接受（`POST /api/toolkit/import`），落盘前转成 `.xskill`，
   所以目录永远只有一种形状。
2. **`?section=` 暂不上线** —— 格式与 `Select` 就位，接口按需再接。控制台不必先做小节树。
3. **`include` 允许跨仓** —— 语法 `[source!]skill#section`，取内容走 `Resolver` 接口，
   格式层无网络代码；只展开一层，不递归。
