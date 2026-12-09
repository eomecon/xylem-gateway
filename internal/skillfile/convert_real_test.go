package skillfile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// TestConvertRealToolkit runs the format against every skill the repository
// actually ships. It skips when the toolkit directory is absent (the container
// image does not carry it), so this stays a local check rather than a CI
// dependency.
func TestConvertRealToolkit(t *testing.T) {
	root := filepath.Join("..", "..", "toolkit")
	catBytes, err := os.ReadFile(filepath.Join(root, "catalog.json"))
	if err != nil {
		t.Skipf("no toolkit checkout: %v", err)
	}
	var cat struct {
		Version string `json:"version"`
		Skills  []struct {
			Name     string   `json:"name"`
			Path     string   `json:"path"`
			Summary  string   `json:"description"`
			Triggers []string `json:"triggers"`
			Tier     string   `json:"tier"`
			Domain   string   `json:"domain"`
			Actions  []string `json:"actions"`
			Scope    string   `json:"scope"`
			Tags     []string `json:"tags"`
		} `json:"skills"`
	}
	if err := json.Unmarshal(catBytes, &cat); err != nil {
		t.Fatal(err)
	}
	if len(cat.Skills) == 0 {
		t.Skip("catalog is empty")
	}

	type occurrence struct{ skill, id string }
	seen := map[string]occurrence{}

	for _, entry := range cat.Skills {
		md, err := os.ReadFile(filepath.Join(root, entry.Path))
		if err != nil {
			t.Fatalf("%s: %v", entry.Name, err)
		}
		skill, err := ConvertLegacy(md, Meta{
			Name: entry.Name, Summary: entry.Summary, Triggers: entry.Triggers,
			Tier: entry.Tier, Domain: entry.Domain, Actions: entry.Actions,
			Scope: entry.Scope, Tags: entry.Tags, Version: cat.Version,
		})
		if err != nil {
			t.Fatalf("%s: convert: %v", entry.Name, err)
		}
		if err := Validate(skill); err != nil {
			t.Fatalf("%s: %v", entry.Name, err)
		}

		rendered, err := Render(skill)
		if err != nil {
			t.Fatalf("%s: render: %v", entry.Name, err)
		}
		back, err := Parse(rendered)
		if err != nil {
			t.Fatalf("%s: re-parse: %v", entry.Name, err)
		}
		if len(back.Sections) != len(skill.Sections) {
			t.Fatalf("%s: section count drift %d -> %d", entry.Name, len(skill.Sections), len(back.Sections))
		}

		whole := len(md)
		head := len(skill.Head)
		largest, largestID := 0, ""
		for _, sec := range skill.Sections {
			if sec.Bytes > largest {
				largest, largestID = sec.Bytes, sec.ID
			}
			// Identical text in two skills is a copy that should become an
			// include, not two documents drifting apart.
			if prev, ok := seen[sec.SHA256]; ok {
				t.Logf("DUPLICATE %s#%s == %s#%s (%dB) — candidate for include",
					entry.Name, sec.ID, prev.skill, prev.id, sec.Bytes)
			} else {
				seen[sec.SHA256] = occurrence{skill: entry.Name, id: sec.ID}
			}
		}
		t.Logf("%-12s %5dB whole | head %4dB | %2d sections | largest %-24s %4dB (%.0f%% of file)",
			entry.Name, whole, head, len(skill.Sections), largestID, largest,
			100*float64(head+largest)/float64(whole),
		)

		// The format has to earn its keep: one section plus the premise must be
		// meaningfully cheaper than the document.
		if len(skill.Sections) > 1 && head+largest >= whole {
			t.Errorf("%s: selecting one section is not cheaper than the whole file", entry.Name)
		}
	}
}
