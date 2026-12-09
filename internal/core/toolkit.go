package core

import "context"

// ToolkitSkill is one skill as stored in the database.
//
// Body carries the SKILL.md text and is deliberately separate from the metadata
// fields: the catalog endpoint needs names, triggers and hashes only, so a
// console page or a router call never drags every document out of the database.
// Body is filled solely by the single-skill lookup ("on demand" loading).
type ToolkitSkill struct {
	Name        string   `json:"name"`
	Path        string   `json:"path"`
	Description string   `json:"description"`
	Triggers    []string `json:"triggers"`
	Tier        string   `json:"tier"`
	Domain      string   `json:"domain,omitempty"`
	Actions     []string `json:"actions,omitempty"`
	Scope       string   `json:"scope,omitempty"`
	Tags        []string `json:"tags,omitempty"`
	SHA256      string   `json:"sha256"`
	Status      string   `json:"status,omitempty"`
	Body        string   `json:"body,omitempty"`
}

// ToolkitStore is the durable home for the toolkit. Files stay as the import
// source and as a mirror, but the database is what the API reads from: a wiped
// working tree or a redeployed container must not lose the skills.
type ToolkitStore interface {
	// SaveToolkitSkills upserts a batch, keyed by skill name.
	SaveToolkitSkills(ctx context.Context, skills []ToolkitSkill) error
	// LoadToolkitSkills returns every skill; withBody=false omits SKILL.md text
	// so listing stays cheap.
	LoadToolkitSkills(ctx context.Context, withBody bool) ([]ToolkitSkill, error)
	// LoadToolkitSkill returns one skill including its body.
	LoadToolkitSkill(ctx context.Context, name string) (ToolkitSkill, bool, error)
}

var toolkitStore ToolkitStore

// AttachToolkitStore wires the database-backed toolkit. Without it the handlers
// fall back to reading the repository checkout, which keeps a database-less
// deployment working exactly as before.
func AttachToolkitStore(s ToolkitStore) { toolkitStore = s }

// ToolkitPersistence reports the attached store, nil when running file-only.
func ToolkitPersistence() ToolkitStore { return toolkitStore }
