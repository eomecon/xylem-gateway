# 开发流程：Issue → 分支 → PR → 合并 → 发布

本文是流程的**规范来源**。`AGENTS.md` 和 skill 里引用它，不重复写细节。

一页速查（你只需要出现三次）：[for-owner.md](./for-owner.md)

## 为什么要用 Issue 和 PR 管理

在 `main` 上直接提交的问题：

- **没法关联动机**。commit 说「做了什么」，说不了「为什么现在做」。半年后回看，
  只能从 diff 猜意图。
- **改动被切成一条线**。三个不相关的改动挤在同一串 commit 里，任何一个要回滚都要
  连带回滚别的。
- **没有审阅点**。别人（和未来的你）只能看到最终结果，看不到中间是怎么想的。
- **长任务没有落点**。「把协议层重写一遍」这种活儿，做了一半停了，仓库里看不出
  进度。

Issue 记「要解决什么」，PR 记「怎么解决的、怎么验的」，commit 记「每一步改了什么」。
三层各管一件事，不互相替代。

## 单人项目的形态

这个仓库基本是 e 个人维护的，所以流程按**单人也能跑得动**设计 —— 评审人那一环用
「自己过一遍 + CI 兜底」代替，不要求别人审批：

| 环节 | 谁做 |
|---|---|
| 开 Issue | 你说要做的事，我开 |
| 认领 Issue | 我在 Issue 上留言认领并写实现计划 |
| 写代码 | 分支上，commit 粒度按 AGENTS.md 的规则 |
| 自审 | 开 PR 前我自己过一遍 diff（下面「自审清单」） |
| 提 PR | 我开，描述写清动机、验法、影响面 |
| CI | GitHub Actions 兜底（只跑确定的那层，见下） |
| 合并 | 你确认后我合（squash 或 merge 由 PR 描述里说明） |
| 发版 | 独立的一步，见 `docs/dev/release.md` |

**你不参与日常流程也能推进** —— 需要你决策的只有三处：Issue 定范围、PR 合并、发版。
其余我按本文执行。

## Issue

### 什么时候开

- 要做一件**有边界**的事：改一个协议行为、加一个配置项、修一个 bug、重构一块
- 有一个**可验收**的结果：能说清「做完之后什么会不一样」
- 超过一次提交能说完的活儿

不值得开 Issue 的：改个错别字、修一个明显的笔误、纯文档润色 —— 直接一个 commit 走
PR 流程就行（PR 描述里说明「无关联 issue」）。

### Issue 的形状

```markdown
## 现象
用户（或系统）看到什么。现在怎么复现。

## 期望
做完之后什么会不一样。要能被验证 —— 「更健壮」不是期望，
「重试三次仍失败时返回 502 而不是 500」才是。

## 范围
- 要做的
- 明确不做的

## 验收
- [ ] 可从外部观察到的行为
- [ ] 回归测试在哪
```

**「现象」和「期望」分开写**，因为 bug 的现象和它的修法常常不是一回事 —— 现象是
用户视角，期望是行为视角。

**范围里必须有「明确不做的」**。这是 Issue 最有价值的一段：它挡住了范围蔓延，
也让后来人知道某件事是故意没做的，不是漏了。

### Issue 标签

标签沿用 `.github/release.yml` 已有的那套（`feature` `bug` `refactor` `ci` `build`
`docs` `chore`），这样发版时自动分类能直接用上，不用再映射一遍。另外加两个流程用的：

| 标签 | 含义 |
|---|---|
| `feature` / `bug` / `refactor` | 与 `.github/release.yml` 的分类同名，发版时自动归类 |
| `ci` / `build` / `docs` / `chore` | 同上 |
| `needs-design` | 方案还没定，先讨论 |
| `skip-changelog` | 不进 CHANGELOG（跟 release.yml 的排除列表对齐） |

`needs-design` 是刻意的：有些事直接写代码会写错，先开 Issue 把方案讨论清楚。
标签不要自造新的 —— 自造的标签在发版自动分类时会落进「其他变更」。

### Issue 的生命周期

```
open → (认领留言) → in progress → (PR 关联) → closed
```

- **认领**：我在 Issue 下留言，写清楚打算怎么做、涉及哪些文件。目的是让你知道
  我要往哪走，你能在开工前纠偏。
- **关闭**：PR 合并后自动关闭（`Closes #N`）。如果做到一半发现范围需要变，
  改 Issue 而不是悄悄扩大改动。

## 分支

### 命名

```
<类型>/<短横线英文简述>
```

类型跟 commit type 一致：`feat/` `fix/` `refactor/` `docs/` `ci/` `chore/`。

例：`fix/stream-first-token-latency`、`feat/agent-in-container-e2e`

**一个 Issue 一个分支。** 两种情况要开新分支：新 Issue；或者当前分支的 Issue 范围
变了 —— 那就在 Issue 上说清楚，再开新分支，不要在一个分支里塞两件事。

### 分支上的 commit

按 AGENTS.md 的提交约定：**一个 commit 一个回滚的理由**。两件不相关的事不共用
一个 commit。

**PR 的标题取分支上第一个 commit 的标题**（或者最像那个主题的那个）—— PR 标题是
给人看的，不是给机器解析的。

## Pull Request

### 什么时候开

分支上的工作到了一个可以看整体的状态就开 —— 不必等到完美，PR 的价值之一就是
早暴露方向。**但合并前必须自己过一遍。**

### 标题与描述

```markdown
## 做了什么
一句话。对应 Issue #N。

## 为什么
diff 里看不到的：什么毛病、根因是什么、为什么这么修而不是那么修。

## 怎么验的
实际跑了什么，输出是什么。数字要有（ms、条数、版本号）。

## 影响面
- 行为变化（用户能看到的）
- 配置变化（新增/改名的字段）
- 不兼容变化（没有就是没有，明确写「无」）

Closes #N
```

**「怎么验的」要有真实输出**，不是「已测试」。写 `first frame 2006ms, whole answer
2609ms`，不写「测过了」。这是 AGENTS.md 里「定量主张要带证据」的同一条规则。

**「影响面」里「不兼容变化」必须明确写有或没有** —— 省略会让审阅的人以为你漏了。

### CHANGELOG 条目跟着功能 PR 走

**功能 PR 合并前就要把条目写进 `CHANGELOG.md` 的 `[未发布]` 段**（中英两份都要写）。
发版时只做「把 `[未发布]` 改名成版本段」，不写内容。

为什么在功能 PR 里写、不在发版时集中写：

- **发版时回头补会丢细节**。跨了几个 PR 之后，阶梯是 7 档还是 4 档、连续几次升档这类数字
  只能靠翻 diff 或抄 PR 标题回忆。写出来的条目会退化成标题复述。
- **在功能 PR 里直接写版本段是错的**。写的时候版本号还没定（要按 `release.md` 的四段规则
  算），写死了版本号就可能跟最终算出来的不一致。
- **`[未发布]` 段就是为这个设计的**：写的时候不知道版本号，但知道改了什么。

哪些要写、哪些不写：

| 改动 | 写不写 |
|---|---|
| 用户能看到的（新能力、行为变化、配置字段） | 写 |
| 修了原来给错结果的地方 | 写 |
| 纯文档、CI、测试基建、依赖升级 | 不写（带 `skip-changelog` 标签） |

`skip-changelog` 标签管的是 GitHub 按 `.github/release.yml` 自动生成的 Release Notes，
跟手写的 `CHANGELOG.md` 是两条独立的路 —— 纯文档 PR 带这个标签，两边都不用写。

### 自审清单

提 PR 前我自己过一遍：

- [ ] `make check` 过了（或者 body 里说明没跑什么、为什么）
- [ ] `git diff` 从头读一遍，没有 debug 残留（`fmt.Println`、注释掉的代码块、临时路径）
- [ ] 没有 `config.json`、没有 vendor key 进暂存区
- [ ] `app/routes_gen.go` 跟 `routes/routes.json` 对得上（改了路由就 `make gen`）
- [ ] 提交信息符合 AGENTS.md 的约定（`type(scope): 中文短句`，一个 commit 一个理由）
- [ ] PR 描述里的每个数字都能复现
- [ ] 新功能跑过 `E2E_AGENT=claude make e2e`（涉及网关行为时）
- [ ] 用户可见的改动已写进 `CHANGELOG.md` 和 `docs/en/CHANGELOG.md` 的 `[未发布]` 段

### CI 的作用

CI 只跑**确定的那层**：`make check`（routes --check / build / vet / test / gofmt）。
容器化 e2e 和 `make vuln` 不在 CI 里 —— 理由见 `AGENTS.md`「CI runs only the
deterministic layer」。

所以 **CI 绿不等于验完了**。涉及网关行为的改动，本机跑过 e2e 才算验过，
PR 描述里要写出来。

### 合并

- 默认 **squash merge**：一个 Issue 一个 commit 在 `main` 上，历史干净
- 除非某个 commit 本身值得单独留在历史里（比如版本号变更要单独成一个 commit）
- 合并前确认 PR 是绿的，且描述里的「怎么验的」是真实的

合并完：

```bash
git checkout main && git pull
git branch -d <分支>
```

## 发版

发版是**独立的步骤**，不跟功能 PR 混在一起：

1. 功能 PR 全部合并
2. `docs/dev/release.md` 的规则决定版本号（四个段，自上而下判断，一次只进一段）
3. 单独的 `chore(release): vX.Y.Z.W` commit
4. 打 tag、推送 tag、发 GitHub Release
5. Release 正文用 `.github/RELEASE_NOTES_TEMPLATE.md`

**功能 PR 里永远不做这些**：不打 tag、不改版本号、不推 tag。
CHANGELOG 条目要在功能 PR 里写（写进 `[未发布]` 段，见上文「CHANGELOG 条目跟着功能 PR 走」），
发版时只做 `[未发布]` → 版本段的改名。

### 版本号的四段

| 段 | 什么时候进 |
|---|---|
| MAJOR | 不兼容改动 |
| MINOR | 新的用户可见能力 |
| PATCH | 改了结果的修复 |
| BUILD | 前三段都不动（依赖升级、CI、文档、代码整理） |

本仓现在在 `v2.3.0.0`。测试基建、CI 配置、文档这类改动进 BUILD 段
（`v2.3.0.0` → `v2.3.0.1`）。

## 给 agent 的执行约定

我（agent）在这个流程里的动作：

| 情况 | 动作 |
|---|---|
| 你说了一件事，范围清楚 | 开 Issue（带现象/期望/范围/验收），留言认领，开分支 |
| 范围不清楚 | 先开 Issue 标 `needs-design`，把要定的问题列出来问你 |
| 改动到了可以看整体的状态 | 提 PR（描述按上面的模板），把「怎么验的」跑出来填进去 |
| 小改动（笔误、明显的文档润色） | 不开 Issue，直接分支 + PR，描述里写「无关联 issue」 |
| PR 需要你决策 | 停下来等你：合并、发版、以及 Issue 范围的任何变化 |
| 你明确说了「提交」 | 提交；没说就只留工作区改动，不提交 |

**不自动做的事**：不自动合并、不自动发版、不自动开 Issue 而不告诉你、不自动改
Issue 的范围。推送需要你说了才推 —— 或者在 PR 已开且 CI 绿的情况下，你说过
「提交并推送」那就推。

## 常用命令

```bash
# Issue
gh issue create --title "…" --body-file issue.md --label bug
gh issue list --label needs-design

# 分支
git switch -c fix/short-description

# PR
gh pr create --title "…" --body-file pr.md
gh pr view --web

# 合并后
git checkout main && git pull && git branch -d <分支>
```

**body 一律走文件**（`--body-file`），不内联 `-b "…"`：描述里要带代码块和缩进，
内联引号会踩坑。这跟提交信息用 `git commit -F` 是同一条理由。

## 推送

本机的 GitHub URL 全局解析成 SSH：

```
url.git@github.com:.insteadOf https://github.com/
```

所以 `git push`、`git pull`、`gh repo clone` 都走 SSH，**平常的命令就行**，不用记特殊
URL。改 `.github/workflows/` 也能正常推 —— 用 HTTPS 的 OAuth token 推会被拒（缺
`workflow` scope），SSH key 没有这个限制，而且它只能做 git 操作，比一个带 `repo`
scope 的 token 权限小。

万一规则没了（换机器、重装），恢复：

```bash
git config --global url.git@github.com:.insteadOf https://github.com/
```
