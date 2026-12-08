## 做了什么

一句话。对应 Issue #<!-- 例：#12 -->（没有就写「无关联 issue」）。

## 为什么

diff 里看不到的：什么毛病、根因是什么、为什么这么修而不是那么修。
这段是 PR 的主要价值 —— diff 已经说了「改了什么」。

## 怎么验的

实际跑了什么，输出是什么。**写真实输出，不要写「已测试」。**

```
$ make check
ok  	github.com/eomecon/xylem-gateway/internal/web	0.008s
...

$ E2E_AGENT=claude make e2e
==> first-token latency
    first frame 2006ms, whole answer 2609ms
  ok first frame arrives before the answer is complete
```

## 影响面

- 行为变化（用户能看到的）：
- 配置变化（新增/改名的字段）：
- 不兼容变化：<!-- 必须明确写「无」，省略会被当成漏了 -->

## 自检

- [ ] `make check` 过了（或上面写明了没跑什么、为什么）
- [ ] 改过路由的话 `make gen` 跑过，`app/routes_gen.go` 跟 `routes/routes.json` 对得上
- [ ] 没有 `config.json`、没有 vendor key 进暂存区
- [ ] 没有 debug 残留（`fmt.Println`、注释掉的代码块、临时路径）
- [ ] 涉及网关行为的改动，本机跑过 `E2E_AGENT=claude make e2e`（上面有输出）

Closes #<!-- 例：#12 -->
