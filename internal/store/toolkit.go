package store

import (
	"context"
	"fmt"

	surrealdb "github.com/surrealdb/surrealdb.go/v2"

	"github.com/eomecon/xylem-gateway/internal/core"
)

// toolkitSkillRecord is the row behind `toolkit_skill`, keyed by skill name so a
// re-import overwrites instead of duplicating.
type toolkitSkillRecord struct {
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	Description string   `json:"description"`
	Triggers    []string `json:"triggers"`
	Tier        string   `json:"tier"`
	Domain      string   `json:"domain"`
	Actions     []string `json:"actions"`
	Scope       string   `json:"scope"`
	Tags        []string `json:"tags"`
	SHA256      string   `json:"sha256"`
	Status      string   `json:"status"`
	Body        string   `json:"body"`
}

func (r toolkitSkillRecord) toCore() core.ToolkitSkill {
	return core.ToolkitSkill{
		Name:        r.Name,
		Path:        r.Path,
		Description: r.Description,
		Triggers:    r.Triggers,
		Tier:        r.Tier,
		Domain:      r.Domain,
		Actions:     r.Actions,
		Scope:       r.Scope,
		Tags:        r.Tags,
		SHA256:      r.SHA256,
		Status:      r.Status,
		Body:        r.Body,
	}
}

// SaveToolkitSkills implements the durable toolkit. One UPSERT per skill: the
// batch is small (tens), and per-row statements keep a single bad row from
// failing the whole import.
func (s *surrealSink) SaveToolkitSkills(ctx context.Context, skills []core.ToolkitSkill) error {
	for _, k := range skills {
		res, err := surrealdb.Query[any](ctx, s.db,
			`UPSERT type::record('toolkit_skill', $id) SET
				name = $name, path = $path, description = $description,
				triggers = $triggers, tier = $tier, domain = $domain,
				actions = $actions, scope = $scope, tags = $tags,
				sha256 = $sha256, status = $status, body = $body,
				updated_at = time::now()`,
			map[string]any{
				"id":          k.Name,
				"name":        k.Name,
				"path":        k.Path,
				"description": k.Description,
				"triggers":    k.Triggers,
				"tier":        k.Tier,
				"domain":      k.Domain,
				"actions":     k.Actions,
				"scope":       k.Scope,
				"tags":        k.Tags,
				"sha256":      k.SHA256,
				"status":      k.Status,
				"body":        k.Body,
			})
		if err != nil {
			return err
		}
		if err := firstQueryError(res, "upsert toolkit skill "+k.Name); err != nil {
			return err
		}
	}
	return nil
}

// LoadToolkitSkills returns the catalog. withBody=false is the normal path: the
// console and the router only need metadata, and SKILL.md documents are large.
func (s *surrealSink) LoadToolkitSkills(ctx context.Context, withBody bool) ([]core.ToolkitSkill, error) {
	q := "SELECT name, path, description, triggers, tier, domain, actions, scope, tags, sha256, status FROM toolkit_skill ORDER BY name"
	if withBody {
		q = "SELECT * FROM toolkit_skill ORDER BY name"
	}
	res, err := surrealdb.Query[[]toolkitSkillRecord](ctx, s.db, q, map[string]any{})
	if err != nil {
		return nil, err
	}
	if res == nil || len(*res) == 0 {
		return nil, nil
	}
	first := (*res)[0]
	if first.Error != nil {
		return nil, fmt.Errorf("select toolkit skills: %w", first.Error)
	}
	out := make([]core.ToolkitSkill, 0, len(first.Result))
	for _, row := range first.Result {
		out = append(out, row.toCore())
	}
	return out, nil
}

// LoadToolkitSkill fetches one skill including its body — the "on demand" read
// behind GET /api/toolkit/{name}.
func (s *surrealSink) LoadToolkitSkill(ctx context.Context, name string) (core.ToolkitSkill, bool, error) {
	res, err := surrealdb.Query[[]toolkitSkillRecord](ctx, s.db,
		"SELECT * FROM type::record('toolkit_skill', $id)",
		map[string]any{"id": name})
	if err != nil {
		return core.ToolkitSkill{}, false, err
	}
	if res == nil || len(*res) == 0 {
		return core.ToolkitSkill{}, false, nil
	}
	first := (*res)[0]
	if first.Error != nil {
		return core.ToolkitSkill{}, false, fmt.Errorf("select toolkit skill %s: %w", name, first.Error)
	}
	if len(first.Result) == 0 {
		return core.ToolkitSkill{}, false, nil
	}
	return first.Result[0].toCore(), true, nil
}
