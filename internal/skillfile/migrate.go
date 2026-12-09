package skillfile

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Ext is the file extension of a skill file.
const Ext = ".xskill"

// LoadDir reads every *.xskill in a directory, sorted by name.
//
// A directory holding both .xskill files and the old catalog.json + <name>/
// SKILL.md layout is fine: only the new files are returned, and the caller
// decides whether to keep accepting the old shape.
func LoadDir(root string) ([]*Skill, error) {
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []*Skill
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), Ext) {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, e.Name()))
		if err != nil {
			return nil, fmt.Errorf("skillfile: %s: %w", e.Name(), err)
		}
		s, err := Parse(raw)
		if err != nil {
			return nil, fmt.Errorf("skillfile: %s: %w", e.Name(), err)
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Meta.Name < out[j].Meta.Name })
	return out, nil
}

// MigrateOptions controls a directory migration.
type MigrateOptions struct {
	// Write performs the conversion. False is a dry run that only reports.
	Write bool
	// Prune removes the converted SKILL.md directories and catalog.json.
	// Refused unless Write is set.
	Prune bool
}

// MigrateReport is what a migration did, or would do.
type MigrateReport struct {
	Converted   []string
	Unchanged   []string
	BytesBefore int
	BytesAfter  int
	Pruned      []string
}

// MigrateDir converts a toolkit directory from catalog.json + <name>/SKILL.md
// to one <name>.xskill per skill.
//
// It is written as library code rather than a shell script because the same
// conversion runs from the CLI, from tests, and from whatever imports a toolkit
// next; a script would be a fourth copy of the splitter.
func MigrateDir(root string, opts MigrateOptions) (MigrateReport, error) {
	var rep MigrateReport
	if opts.Prune && !opts.Write {
		return rep, fmt.Errorf("skillfile: prune requires write")
	}

	entries, err := legacyEntries(root)
	if err != nil {
		return rep, err
	}
	if len(entries) == 0 {
		return rep, fmt.Errorf("skillfile: %s has no catalog.json and no */SKILL.md to convert", root)
	}

	type job struct {
		entry legacyEntry
		skill *Skill
		out   []byte
	}
	jobs := make([]job, 0, len(entries))
	for _, e := range entries {
		md, err := os.ReadFile(filepath.Join(root, e.path))
		if err != nil {
			return rep, fmt.Errorf("skillfile: %s: %w", e.name, err)
		}
		skill, err := ConvertLegacy(md, e.meta())
		if err != nil {
			return rep, fmt.Errorf("skillfile: %s: %w", e.name, err)
		}
		if err := Validate(skill); err != nil {
			return rep, err
		}
		out, err := Render(skill)
		if err != nil {
			return rep, fmt.Errorf("skillfile: %s: %w", e.name, err)
		}
		jobs = append(jobs, job{entry: e, skill: skill, out: out})
		rep.BytesBefore += len(md)
		rep.BytesAfter += len(out)
	}

	for _, j := range jobs {
		dest := filepath.Join(root, j.skill.Meta.Name+Ext)
		if existing, err := os.ReadFile(dest); err == nil && string(existing) == string(j.out) {
			rep.Unchanged = append(rep.Unchanged, j.skill.Meta.Name)
			continue
		}
		rep.Converted = append(rep.Converted, j.skill.Meta.Name)
		if !opts.Write {
			continue
		}
		if err := os.WriteFile(dest, j.out, 0o644); err != nil {
			return rep, fmt.Errorf("skillfile: write %s: %w", dest, err)
		}
	}

	if opts.Prune && opts.Write {
		for _, j := range jobs {
			dir := filepath.Join(root, filepath.Dir(j.entry.path))
			if filepath.Clean(dir) == filepath.Clean(root) {
				continue // SKILL.md sat at the root; leave it alone
			}
			if err := os.RemoveAll(dir); err != nil {
				return rep, fmt.Errorf("skillfile: prune %s: %w", dir, err)
			}
			rep.Pruned = append(rep.Pruned, filepath.Base(dir)+"/")
		}
		catalog := filepath.Join(root, "catalog.json")
		if err := os.Remove(catalog); err == nil {
			rep.Pruned = append(rep.Pruned, "catalog.json")
		}
	}
	return rep, nil
}

// legacyEntry is one SKILL.md to convert, with whatever metadata the old
// catalog supplied.
type legacyEntry struct {
	name     string
	path     string
	summary  string
	version  string
	triggers []string
	tier     string
	domain   string
	actions  []string
	scope    string
	tags     []string
	includes []string
}

func (e legacyEntry) meta() Meta {
	tier := e.tier
	if tier == "" {
		tier = "work"
	}
	return Meta{
		Name: e.name, Version: e.version, Summary: e.summary,
		Triggers: e.triggers, Tier: tier, Domain: e.domain,
		Actions: e.actions, Scope: e.scope, Tags: e.tags,
		Include: e.includes,
	}
}

// legacyEntries reads catalog.json when present and falls back to scanning
// */SKILL.md, so a directory that was hand-maintained still converts.
func legacyEntries(root string) ([]legacyEntry, error) {
	if raw, err := os.ReadFile(filepath.Join(root, "catalog.json")); err == nil {
		var cat struct {
			Version string `json:"version"`
			Skills  []struct {
				Name        string   `json:"name"`
				Path        string   `json:"path"`
				Description string   `json:"description"`
				Triggers    []string `json:"triggers"`
				Tier        string   `json:"tier"`
				Domain      string   `json:"domain"`
				Actions     []string `json:"actions"`
				Scope       string   `json:"scope"`
				Tags        []string `json:"tags"`
				Include     []string `json:"include"`
			} `json:"skills"`
		}
		if err := json.Unmarshal(raw, &cat); err != nil {
			return nil, fmt.Errorf("skillfile: catalog.json is not valid JSON: %w", err)
		}
		out := make([]legacyEntry, 0, len(cat.Skills))
		for _, s := range cat.Skills {
			p := s.Path
			if p == "" {
				p = filepath.Join(s.Name, "SKILL.md")
			}
			out = append(out, legacyEntry{
				name: s.Name, path: p, summary: s.Description, version: cat.Version,
				triggers: s.Triggers, tier: s.Tier, domain: s.Domain,
				actions: s.Actions, scope: s.Scope, tags: s.Tags, includes: s.Include,
			})
		}
		return out, nil
	}

	dirs, err := os.ReadDir(root)
	if err != nil {
		return nil, err
	}
	var out []legacyEntry
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		p := filepath.Join(d.Name(), "SKILL.md")
		if _, err := os.Stat(filepath.Join(root, p)); err != nil {
			continue
		}
		out = append(out, legacyEntry{name: d.Name(), path: p})
	}
	return out, nil
}
