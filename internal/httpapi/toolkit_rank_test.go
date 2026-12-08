package httpapi

import (
	"testing"
)

func testCatalog() *toolkitCatalog {
	return &toolkitCatalog{
		Version: "test",
		Skills: []toolkitCatalogRow{
			{Name: "debug", Description: "Systematic debugging — reproduce, isolate, fix",
				Triggers: []string{"debug", "bug", "调试", "报错", "不工作", "为什么"},
				Domain:   "coding", Actions: []string{"analyze", "fix"}, Scope: "task",
				Tags: []string{"troubleshooting", "root-cause"}},
			{Name: "test-write", Description: "Write tests that actually catch bugs",
				Triggers: []string{"test", "写测试", "覆盖率"},
				Domain:   "coding", Actions: []string{"write"}, Scope: "task"},
			{Name: "mutex-check", Description: "Mutual exclusion and conflict detection",
				Triggers: []string{"mutex", "冲突", "互斥"},
				Domain:   "review", Actions: []string{"analyze"}, Scope: "task"},
			{Name: "old-skill", Description: "Retired",
				Triggers: []string{"debug"}, Domain: "coding", Status: "deprecated"},
		},
	}
}

func TestRankSkillsTriggerHit(t *testing.T) {
	ranked := rankSkills("帮我调试这个 bug", testCatalog())
	if len(ranked) == 0 || ranked[0].row.Name != "debug" {
		t.Fatalf("top = %v, want debug", ranked[0].row.Name)
	}
	// two trigger hits (调试 + bug) => 2 * scoreTrigger
	if ranked[0].score != 2*scoreTrigger {
		t.Fatalf("score = %v, want %v (reasons %v)", ranked[0].score, 2*scoreTrigger, ranked[0].reason)
	}
}

func TestRankSkillsDeprecatedExcluded(t *testing.T) {
	for _, s := range rankSkills("debug", testCatalog()) {
		if s.row.Name == "old-skill" {
			t.Fatal("deprecated skill must not appear in candidates")
		}
	}
}

func TestRankSkillsTotalMissKeepsOrder(t *testing.T) {
	// No trigger anywhere: every score is 0, order must fall back to name sort and
	// must be identical across two calls — an agent caching by input must not see
	// the order drift between requests.
	a := rankSkills("今天天气怎么样", testCatalog())
	b := rankSkills("今天天气怎么样", testCatalog())
	if len(a) != len(b) {
		t.Fatalf("candidate count differs: %d vs %d", len(a), len(b))
	}
	for i := range a {
		if a[i].row.Name != b[i].row.Name {
			t.Fatalf("order drifted at %d: %s vs %s", i, a[i].row.Name, b[i].row.Name)
		}
		if a[i].score != 0 {
			t.Fatalf("irrelevant input must score 0, %s got %v (%v)", a[i].row.Name, a[i].score, a[i].reason)
		}
	}
}

func TestRankSkillsNameHit(t *testing.T) {
	ranked := rankSkills("run mutex-check on this", testCatalog())
	if ranked[0].row.Name != "mutex-check" {
		t.Fatalf("top = %v, want mutex-check", ranked[0].row.Name)
	}
}

func TestContainsWordBoundaries(t *testing.T) {
	cases := []struct {
		hay, needle string
		want        bool
	}{
		{"fix the bug", "fix", true},
		{"this fixture is broken", "fix", false}, // fix inside fixture
		{"add a prefix", "fix", false},
		{"why fails", "why", true},
		{"anywhere", "any", false},
		{"这段为什么跑不起来", "为什么", true}, // CJK: substring match
	}
	for _, c := range cases {
		if got := containsWord(c.hay, c.needle); got != c.want {
			t.Errorf("containsWord(%q, %q) = %v, want %v", c.hay, c.needle, got, c.want)
		}
	}
}

func TestSignificantWords(t *testing.T) {
	words := significantWords("Systematic debugging — reproduce, isolate, fix the bug")
	for _, w := range words {
		if len(w) < 4 {
			t.Fatalf("short word %q must be filtered", w)
		}
	}
	found := false
	for _, w := range words {
		if w == "systematic" {
			found = true
		}
	}
	if !found {
		t.Fatalf("long word missing: %v", words)
	}
	// "fix" (3 letters) must not appear — too short to be a meaningful signal.
	for _, w := range words {
		if w == "fix" {
			t.Fatal("3-letter word must be filtered")
		}
	}
}
