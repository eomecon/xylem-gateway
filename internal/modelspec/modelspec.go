package modelspec

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

// The catalog is not maintained in this repo. `xylem models sync` downloads
// models.dev's public catalog, picks one authoritative entry per model family
// (the lab's own provider entry when there is one, otherwise what most gateways
// publish) and stores a compact copy in ~/.xylem/models.json. Adding a model is
// an upstream data change: no edit here, no rebuild.

// DefaultSource is the public catalog.
const DefaultSource = "https://models.dev/api.json"

// Spec is one model family's published limits.
type Spec struct {
	ID      string   `json:"id"`
	Display string   `json:"display,omitempty"` // human name shown in UIs; defaults to ID
	Match   []string `json:"match,omitempty"`
	Input   int      `json:"input"`  // context window, tokens
	Output  int      `json:"output"` // max output tokens
	Image   bool     `json:"image"`  // accepts image input
}

// Meta says where the local table came from.
type Meta struct {
	Version   int    `json:"-"`
	Source    string `json:"source,omitempty"`
	FetchedAt string `json:"fetched_at,omitempty"`
	Count     int    `json:"-"`
}

type table struct {
	Version int    `json:"version"`
	Source  string `json:"source,omitempty"`
	Fetched string `json:"fetched_at,omitempty"`
	Models  []Spec `json:"models"`
}

// LocalPath is the synced copy. It mirrors core.ConfigDir's resolution so the
// model table and the config land in the same place; modelspec cannot import
// core (core imports it), hence the duplicated few lines.
func LocalPath() string {
	if d := strings.TrimSpace(os.Getenv("XYLEM_CONFIG_DIR")); d != "" {
		return filepath.Join(d, "models.json")
	}
	if d := strings.TrimSpace(os.Getenv("XYLEM_HOME")); d != "" {
		return filepath.Join(d, "models.json")
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" && home != "/" {
		return filepath.Join(home, ".xylem", "models.json")
	}
	return ".xylem/models.json"
}

var (
	mu       sync.Mutex
	cached   []Spec
	meta     Meta
	cacheKey string
)

// All returns the local table, re-read only when the file changed.
func All() []Spec {
	reload()
	return cached
}

// Info reports the table's provenance, for display next to the listing.
func Info() Meta {
	reload()
	return meta
}

func reload() {
	p := LocalPath()
	fi, err := os.Stat(p)
	if err != nil {
		mu.Lock()
		cached, meta, cacheKey = nil, Meta{}, ""
		mu.Unlock()
		return
	}
	key := fmt.Sprintf("%d:%d", fi.ModTime().UnixNano(), fi.Size())
	mu.Lock()
	defer mu.Unlock()
	if cacheKey == key {
		return
	}
	cacheKey = key
	raw, err := os.ReadFile(p)
	if err != nil {
		cached, meta = nil, Meta{}
		return
	}
	var t table
	if err := json.Unmarshal(raw, &t); err != nil {
		cached, meta = nil, Meta{}
		return
	}
	cached = usable(t.Models)
	meta = Meta{Version: t.Version, Source: t.Source, FetchedAt: t.Fetched, Count: len(cached)}
}

// usable drops entries that cannot answer anything, and sorts by ID.
func usable(list []Spec) []Spec {
	out := make([]Spec, 0, len(list))
	seen := map[string]bool{}
	for _, s := range list {
		id := strings.ToLower(strings.TrimSpace(s.ID))
		if id == "" || s.Input <= 0 || seen[id] {
			continue
		}
		s.ID = id
		seen[id] = true
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out
}

// Lookup resolves a model name: exact ID first, then the most specific glob.
// Provider-prefixed names ("coding-zhipu/glm-5.3") are also matched on the last
// path segment, because that is how multi-vendor gateways label the same model.
func Lookup(name string) (Spec, bool) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" {
		return Spec{}, false
	}
	candidates := []string{name}
	if i := strings.LastIndex(name, "/"); i >= 0 && i+1 < len(name) {
		candidates = append(candidates, name[i+1:])
	}
	all := All()
	for _, c := range candidates {
		for _, s := range all {
			if strings.ToLower(s.ID) == c {
				return s, true
			}
		}
	}
	// Wildcards only exist in hand-written tables; when several match, the
	// longest pattern wins so "glm-5.3-flash*" beats a broader "glm-5*".
	best, bestLen := Spec{}, 0
	found := false
	for _, c := range candidates {
		for _, s := range all {
			for _, pat := range s.Match {
				p := strings.ToLower(pat)
				if ok, _ := path.Match(p, c); !ok {
					continue
				}
				if len(p) > bestLen {
					best, bestLen, found = s, len(p), true
				}
			}
		}
	}
	if found {
		return best, true
	}
	return Spec{}, false
}

// NeedsSync reports that the local table is missing or predates the models.dev
// sync, so a fetch would change what the CLI reads.
func NeedsSync() bool {
	return len(All()) == 0 || legacy()
}

// EnsureLocal downloads the catalog once when nothing is synced yet, and
// upgrades a pre-v2 local table (the old hand-maintained list) to the synced
// format. Errors are informational: without a table the agents simply get no
// window numbers, and an upgraded failure keeps whatever is already there.
func EnsureLocal() (int, error) {
	if n := len(All()); n > 0 && !legacy() {
		return n, nil
	}
	_, n, err := Sync("")
	if err != nil && len(All()) > 0 {
		return len(All()), nil
	}
	return n, err
}

// legacy reports a table written before the models.dev sync existed: it has no
// source and no version, so its numbers are the old hand-typed ones.
func legacy() bool {
	reload()
	return meta.Version < 2 && meta.Source == ""
}

// Sync downloads (or reads) a catalog and writes the compact local table. src
// may be an http(s) URL or a local path; empty means XYLEM_MODELS_URL, then the
// public catalog. Both formats are accepted: models.dev's api.json, or a table
// already in this package's own shape.
func Sync(src string) (string, int, error) {
	if src == "" {
		src = strings.TrimSpace(os.Getenv("XYLEM_MODELS_URL"))
	}
	if src == "" {
		src = DefaultSource
	}
	raw, err := fetch(src)
	if err != nil {
		return "", 0, err
	}
	specs, err := convert(raw)
	if err != nil {
		return "", 0, fmt.Errorf("%s: %w", src, err)
	}
	dst := LocalPath()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return "", 0, err
	}
	out, err := render(specs, src)
	if err != nil {
		return "", 0, err
	}
	tmp := dst + ".tmp"
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return "", 0, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		return "", 0, err
	}
	mu.Lock()
	cacheKey = ""
	mu.Unlock()
	return dst, len(specs), nil
}

// render writes one model per line so the file stays diffable and small.
func render(specs []Spec, src string) ([]byte, error) {
	var b strings.Builder
	fmt.Fprintf(&b, "{\n  \"version\": 2,\n  \"source\": %s,\n  \"fetched_at\": %q,\n  \"models\": [\n",
		mustJSON(src), time.Now().UTC().Format(time.RFC3339))
	for i, s := range specs {
		line, err := json.Marshal(s)
		if err != nil {
			return nil, err
		}
		b.WriteString("    ")
		b.Write(line)
		if i < len(specs)-1 {
			b.WriteString(",")
		}
		b.WriteString("\n")
	}
	b.WriteString("  ]\n}\n")
	return []byte(b.String()), nil
}

func mustJSON(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return `""`
	}
	return string(b)
}

// convert turns either supported source format into specs.
func convert(raw []byte) ([]Spec, error) {
	var own table
	if err := json.Unmarshal(raw, &own); err == nil && len(own.Models) > 0 {
		if specs := usable(own.Models); len(specs) > 0 {
			return specs, nil
		}
		return nil, fmt.Errorf("no usable models")
	}
	var up map[string]upstreamProvider
	if err := json.Unmarshal(raw, &up); err != nil || len(up) == 0 {
		return nil, fmt.Errorf("unrecognized catalog")
	}
	specs := fromUpstream(up)
	if len(specs) == 0 {
		return nil, fmt.Errorf("no usable models")
	}
	return specs, nil
}

// upstreamProvider is one models.dev provider; the map key is its ID.
type upstreamProvider struct {
	Models map[string]upstreamModel `json:"models"`
}

type upstreamModel struct {
	ID         string `json:"id"`
	Name       string `json:"name"`
	Attachment bool   `json:"attachment"`
	Modalities struct {
		Input []string `json:"input"`
	} `json:"modalities"`
	Limit struct {
		Context int `json:"context"`
		Output  int `json:"output"`
	} `json:"limit"`
}

// labs are the providers that publish a model's own limits. Resellers often cap
// context or output lower, so their numbers must not win.
var labs = []string{
	"anthropic", "openai", "google", "deepseek", "moonshotai",
	"minimax", "zhipuai", "zai", "alibaba", "xai", "mistral", "meta",
}

func labRank(provider string) int {
	for i, lab := range labs {
		if provider == lab || strings.HasPrefix(provider, lab+"-") {
			return i
		}
	}
	return -1
}

type candidate struct {
	provider string
	spec     Spec
}

// fromUpstream collapses the per-provider catalog into one entry per model ID.
func fromUpstream(providers map[string]upstreamProvider) []Spec {
	groups := map[string][]candidate{}
	for pid, p := range providers {
		for key, m := range p.Models {
			ctx, out := m.Limit.Context, m.Limit.Output
			if ctx <= 0 || out <= 0 {
				continue
			}
			id := family(key)
			if id == "" {
				continue
			}
			name := strings.TrimSpace(m.Name)
			if name == "" {
				name = id
			}
			groups[id] = append(groups[id], candidate{provider: pid, spec: Spec{
				ID:      id,
				Display: name,
				Input:   ctx,
				Output:  out,
				Image:   m.Attachment || hasImage(m.Modalities.Input),
			}})
		}
	}
	specs := make([]Spec, 0, len(groups))
	for _, cands := range groups {
		// A single non-vendor listing is almost always one gateway's own alias
		// ("abliterated-model", reseller-prefixed copies). Keeping them would
		// bloat the table with names nobody else uses.
		if distinctProviders(cands) == 1 && labRank(cands[0].provider) < 0 {
			continue
		}
		specs = append(specs, pick(cands))
	}
	return usable(specs)
}

func distinctProviders(cands []candidate) int {
	seen := map[string]bool{}
	for _, c := range cands {
		seen[c.provider] = true
	}
	return len(seen)
}

func pick(cands []candidate) Spec {
	best, bestRank, bestProv := cands[0], -1, cands[0].provider
	for _, c := range cands {
		r := labRank(c.provider)
		if r < 0 {
			continue
		}
		// Same lab under several endpoints (alibaba / alibaba-cn): prefer the
		// plain name, then the shorter one, so the choice is deterministic.
		if bestRank < 0 || r < bestRank ||
			(r == bestRank && (len(c.provider) < len(bestProv) ||
				(len(c.provider) == len(bestProv) && c.provider < bestProv))) {
			best, bestRank, bestProv = c, r, c.provider
		}
	}
	if bestRank >= 0 {
		return best.spec
	}
	// No vendor entry: take what most gateways publish, so one outlier cannot
	// skew the answer.
	type triple struct {
		in, out int
		image   bool
	}
	counts := map[triple]int{}
	for _, c := range cands {
		counts[triple{c.spec.Input, c.spec.Output, c.spec.Image}]++
	}
	bestCount := -1
	for _, c := range cands {
		t := triple{c.spec.Input, c.spec.Output, c.spec.Image}
		n := counts[t]
		better := n > bestCount ||
			(n == bestCount && (c.spec.Input > best.spec.Input ||
				(c.spec.Input == best.spec.Input && c.spec.Output > best.spec.Output)))
		if bestCount < 0 || better {
			best, bestCount = c, n
		}
	}
	return best.spec
}

// family reduces a provider-specific model name to the family ID:
// "coding-zhipu/glm-5.3", "DeepSeek-V4.1-Flash", "gpt-5:free" -> one key each.
func family(name string) string {
	s := strings.ToLower(strings.TrimSpace(name))
	if i := strings.LastIndex(s, "/"); i >= 0 && i+1 < len(s) {
		s = s[i+1:]
	}
	for _, sep := range []string{":", "@"} {
		if i := strings.Index(s, sep); i > 0 {
			s = s[:i]
		}
	}
	return strings.TrimSpace(s)
}

func hasImage(modalities []string) bool {
	for _, m := range modalities {
		if strings.EqualFold(m, "image") {
			return true
		}
	}
	return false
}

func fetch(src string) ([]byte, error) {
	if !strings.HasPrefix(src, "http://") && !strings.HasPrefix(src, "https://") {
		return os.ReadFile(src)
	}
	c := &http.Client{Timeout: 30 * time.Second}
	req, err := http.NewRequest(http.MethodGet, src, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "xylem-gateway")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GET %s: %s", src, resp.Status)
	}
	return io.ReadAll(io.LimitReader(resp.Body, 32<<20))
}
