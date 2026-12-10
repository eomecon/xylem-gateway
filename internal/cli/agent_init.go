package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/eomecon/xylem-gateway/internal/fsx"
	"github.com/eomecon/xylem-gateway/internal/i18n"
	"gopkg.in/yaml.v3"
)

// AgentConfig is what `xylem agent init` leaves behind: where the gateway is
// and the device token the gateway issued. There is deliberately no field for a
// vendor credential — an agent that holds one is a bug, not a configuration
// (see scanVendorCredentials).
type AgentConfig struct {
	Gateway   string    `yaml:"gateway"`
	Token     string    `yaml:"token"`
	Model     string    `yaml:"model"`
	CreatedAt time.Time `yaml:"created_at"`
}

var (
	// ErrAgentConfigExists is returned instead of overwriting an existing agent.yaml.
	ErrAgentConfigExists = errors.New("agent config already exists")
	// ErrVendorCredential marks a config that carries a vendor key. Callers can
	// errors.Is it to tell "this file must not be loaded" from a parse failure.
	ErrVendorCredential = errors.New("vendor credential in agent config")
	// errAgentInitTimeout ends the polling loop; the caller prints the message.
	errAgentInitTimeout = errors.New("authorization timed out")
)

// DefaultAgentInitTimeout bounds the wait for the human approval. The gateway's
// device code lives for 10 minutes; waiting the whole time in a terminal with no
// feedback is worse than failing and letting the user rerun.
const DefaultAgentInitTimeout = 5 * time.Minute

// AgentConfigPath is ~/.xylem/agent.yaml, next to config.json and
// credentials.json. XYLEM_AGENT_CONFIG overrides it (tests, sandboxes).
func AgentConfigPath() string {
	if v := strings.TrimSpace(os.Getenv("XYLEM_AGENT_CONFIG")); v != "" {
		return v
	}
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".xylem", "agent.yaml")
	}
	return "agent.yaml"
}

// VendorCredentialError says which field tripped the guard and why.
type VendorCredentialError struct {
	Path  string
	Field string
	Why   string
}

func (e *VendorCredentialError) Error() string {
	return i18n.Tf("agent.vendor_key", e.Path, e.Field, e.Why)
}

func (e *VendorCredentialError) Unwrap() error { return ErrVendorCredential }

// SaveAgentConfig writes the config with owner-only permissions.
//
// An existing file is never replaced silently: without force the call fails with
// ErrAgentConfigExists and the file on disk is untouched. The token is a bearer
// secret, so the mode is forced to 0600 after the atomic write — a permissive
// umask must not widen it.
func SaveAgentConfig(path string, cfg *AgentConfig, force bool) error {
	if !force {
		if _, err := os.Stat(path); err == nil {
			return fmt.Errorf("%w: %s", ErrAgentConfigExists, path)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	data, err := yaml.Marshal(cfg)
	if err != nil {
		return err
	}
	header := "# xylem agent 配置（xylem agent init 生成）\n" +
		"# 只放网关地址与网关签发的设备 token；不要写入任何厂商密钥。\n"
	if err := fsx.WriteFileAtomic(path, append([]byte(header), data...), 0o600); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}

// LoadAgentConfig reads ~/.xylem/agent.yaml.
func LoadAgentConfig() (*AgentConfig, error) { return LoadAgentConfigFrom(AgentConfigPath()) }

// LoadAgentConfigFrom parses the config after the vendor-key guard has passed.
// The guard runs on the raw document, so a key nested under an unknown field is
// caught even though the struct would ignore it.
func LoadAgentConfigFrom(path string) (*AgentConfig, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err // os.ErrNotExist stays intact for callers
	}
	var raw any
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return nil, fmt.Errorf(i18n.T("agent.parse_failed"), path, err)
	}
	if verr := scanVendorCredentials(path, raw, ""); verr != nil {
		return nil, verr
	}
	var cfg AgentConfig
	if err := yaml.Unmarshal(data, &cfg); err != nil {
		return nil, fmt.Errorf(i18n.T("agent.parse_failed"), path, err)
	}
	if strings.TrimSpace(cfg.Gateway) == "" || strings.TrimSpace(cfg.Token) == "" {
		return nil, fmt.Errorf(i18n.T("agent.incomplete"), path)
	}
	return &cfg, nil
}

// scanVendorCredentials walks the decoded document and returns the first field
// that looks like a vendor credential. Two rules:
//
//   - field names: any token equal to key / secret / apikey / credential /
//     password (api_key, apiKey, openai_key, client_secret, …)
//   - values: a scalar that starts with "sk-", the vendor key prefix
//
// The value rule is anchored at the start on purpose: a gateway device token is
// random base64url and may contain "sk-" by chance, while a real vendor key
// always begins with it.
func scanVendorCredentials(path string, v any, trail string) *VendorCredentialError {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if tok, bad := credentialToken(k); bad {
				return &VendorCredentialError{Path: path, Field: joinField(trail, k), Why: i18n.Tf("agent.vendor_field", tok)}
			}
			if err := scanVendorCredentials(path, val, joinField(trail, k)); err != nil {
				return err
			}
		}
	case map[any]any: // non-string keys decode into this shape
		for k, val := range t {
			name := fmt.Sprint(k)
			if tok, bad := credentialToken(name); bad {
				return &VendorCredentialError{Path: path, Field: joinField(trail, name), Why: i18n.Tf("agent.vendor_field", tok)}
			}
			if err := scanVendorCredentials(path, val, joinField(trail, name)); err != nil {
				return err
			}
		}
	case []any:
		for i, val := range t {
			if err := scanVendorCredentials(path, val, fmt.Sprintf("%s[%d]", trail, i)); err != nil {
				return err
			}
		}
	case string:
		if looksLikeVendorKey(t) {
			return &VendorCredentialError{Path: path, Field: trail, Why: i18n.T("agent.vendor_value")}
		}
	}
	return nil
}

func joinField(trail, key string) string {
	if trail == "" {
		return key
	}
	return trail + "." + key
}

// credentialToken reports whether a field name names a credential. The name is
// split on separators and camelCase boundaries, so "apiKey", "API_KEY" and
// "openai-key" all yield the token "key", while "monkey" stays a single token
// and is left alone.
func credentialToken(name string) (string, bool) {
	for _, tok := range splitFieldTokens(name) {
		switch tok {
		case "key", "keys", "apikey", "secret", "secrets", "credential", "credentials", "password", "passwd":
			return tok, true
		}
	}
	return "", false
}

func splitFieldTokens(s string) []string {
	var out []string
	var cur strings.Builder
	flush := func() {
		if cur.Len() > 0 {
			out = append(out, strings.ToLower(cur.String()))
			cur.Reset()
		}
	}
	rs := []rune(s)
	for i, r := range rs {
		switch {
		case isASCIILetter(r) || (r >= '0' && r <= '9'):
			if i > 0 && isUpper(r) && !isUpper(rs[i-1]) {
				flush() // camelCase boundary: apiKey -> api | key
			}
			cur.WriteRune(r)
		default:
			flush()
		}
	}
	flush()
	return out
}

func isASCIILetter(r rune) bool { return (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') }

func isUpper(r rune) bool { return r >= 'A' && r <= 'Z' }

func looksLikeVendorKey(v string) bool {
	return strings.HasPrefix(strings.ToLower(strings.TrimSpace(v)), "sk-")
}

// AgentInitOptions are the flags of `xylem agent init`.
type AgentInitOptions struct {
	Gateway   string
	Model     string
	Force     bool
	Timeout   time.Duration
	NoBrowser bool
}

// RunAgentInit runs the device flow against the gateway and writes agent.yaml.
// It returns a process exit code; nothing is printed as a token.
func RunAgentInit(opts AgentInitOptions) int {
	path := AgentConfigPath()
	if !opts.Force {
		if _, err := os.Stat(path); err == nil {
			// Fail before the human is asked to approve anything.
			fmt.Fprintf(os.Stderr, i18n.T("agent.init.exists")+"\n", path)
			return 1
		}
	}

	gw := strings.TrimRight(strings.TrimSpace(opts.Gateway), "/")
	if gw == "" {
		gw = DefaultGatewayURL()
	}
	label, _ := os.Hostname()
	if label == "" {
		label = "agent"
	}

	start, err := startDevice(gw, label)
	if err != nil {
		fmt.Fprintf(os.Stderr, i18n.T("agent.init.start_failed")+"\n", err)
		fmt.Fprintln(os.Stderr, i18n.T("agent.init.gateway_hint"))
		return 1
	}

	fmt.Println(i18n.T("agent.init.approve"))
	fmt.Printf("  %s\n", start.VerificationURI)
	fmt.Printf(i18n.T("agent.init.user_code")+"\n", start.UserCode)
	if !opts.NoBrowser {
		openBrowser(start.VerificationURI)
	}

	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultAgentInitTimeout
	}
	deadline := time.Now().Add(timeout)
	if exp := time.Duration(start.ExpiresIn) * time.Second; exp > 0 && time.Now().Add(exp).Before(deadline) {
		deadline = time.Now().Add(exp) // never outlive the device code itself
	}
	interval := time.Duration(start.Interval) * time.Second
	if interval <= 0 {
		interval = 5 * time.Second
	}
	fmt.Printf(i18n.T("agent.init.waiting")+"\n", time.Until(deadline).Round(time.Second))

	token, err := pollUntilApproved(gw, start.DeviceCode, interval, deadline)
	if err != nil {
		if errors.Is(err, errAgentInitTimeout) {
			fmt.Fprintln(os.Stderr, i18n.T("agent.init.timeout"))
		} else {
			fmt.Fprintf(os.Stderr, i18n.T("agent.init.token_failed")+"\n", err)
		}
		return 1
	}

	cfg := &AgentConfig{
		Gateway:   gw,
		Token:     token,
		Model:     strings.TrimSpace(opts.Model),
		CreatedAt: time.Now().UTC(),
	}
	if err := SaveAgentConfig(path, cfg, opts.Force); err != nil {
		fmt.Fprintf(os.Stderr, i18n.T("agent.init.save_failed")+"\n", err)
		return 1
	}
	// Read it back through the guard: a config that cannot be loaded is not done.
	if _, err := LoadAgentConfigFrom(path); err != nil {
		fmt.Fprintf(os.Stderr, i18n.T("agent.init.verify_failed")+"\n", err)
		return 1
	}

	model := cfg.Model
	if model == "" {
		model = i18n.T("agent.init.model_auto")
	}
	fmt.Printf(i18n.T("agent.init.written")+"\n", path, cfg.Gateway, model, len(cfg.Token))
	return 0
}

// pollUntilApproved polls the token endpoint until the human approves or the
// deadline passes. It always waits at most `interval` between polls and never
// loops past the deadline.
func pollUntilApproved(gw, deviceCode string, interval time.Duration, deadline time.Time) (string, error) {
	for {
		token, state, err := pollDevice(gw, deviceCode)
		if err != nil {
			return "", err
		}
		if state == "approved" {
			if strings.TrimSpace(token) == "" {
				return "", errors.New("gateway returned an empty token")
			}
			return token, nil
		}
		remaining := time.Until(deadline)
		if remaining <= 0 {
			return "", errAgentInitTimeout
		}
		wait := interval
		if remaining < wait {
			wait = remaining
		}
		time.Sleep(wait)
	}
}
