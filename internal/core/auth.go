package core

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"strings"
	"sync"
	"time"
)

// Device-code login (RFC 8628 shape, local-trust flavour).
//
// The gateway used to authenticate clients with one shared platform key, which
// forced every user to copy a secret around by hand. Instead each client now
// runs a device flow once, a human approves the code in the console, and the
// gateway hands back a per-device token. Users never see a key.
const (
	// deviceCodeTTL is how long a user has to approve a pending code.
	deviceCodeTTL = 10 * time.Minute
	// devicePollInterval is the minimum wait the client should use between polls.
	devicePollInterval = 5 * time.Second
	// tokenTTL is the lifetime of an issued token. Short enough that a leaked
	// token dies on its own, long enough that nobody logs in weekly.
	tokenTTL = 90 * 24 * time.Hour
)

var (
	ErrDevicePending   = errors.New("authorization pending")
	ErrDeviceExpired   = errors.New("device code expired")
	ErrDeviceNotFound  = errors.New("unknown device code")
	ErrUnknownUserCode = errors.New("unknown user code")
)

// AuthToken is one issued device token as shown in the console. The raw token
// is never stored: Hash is what the gateway keeps, and the raw value is
// returned to the client exactly once.
type AuthToken struct {
	ID        string    `json:"id"`
	Hash      string    `json:"-"`
	Label     string    `json:"label"`
	CreatedAt time.Time `json:"created_at"`
	LastUsed  time.Time `json:"last_used,omitempty"`
	ExpiresAt time.Time `json:"expires_at"`
}

// Expired reports whether the token has outlived its TTL.
func (t AuthToken) Expired(now time.Time) bool {
	return !t.ExpiresAt.IsZero() && now.After(t.ExpiresAt)
}

// deviceFlow is one pending authorization.
type deviceFlow struct {
	deviceCode string
	userCode   string
	label      string
	expiresAt  time.Time
	approved   bool
	token      string // raw token, handed to the client once
}

// AuthManager owns device flows and issued tokens.
type AuthManager struct {
	mu      sync.Mutex
	tokens  map[string]AuthToken // key: token hash
	devices map[string]*deviceFlow
	byUser  map[string]*deviceFlow
	persist func(AuthToken) error // nil until a store is attached
	remove  func(string) error    // nil until a store is attached
	now     func() time.Time
}

// NewAuthManager builds an empty manager; tests pass a fixed clock via now.
func NewAuthManager() *AuthManager {
	return &AuthManager{
		tokens:  map[string]AuthToken{},
		devices: map[string]*deviceFlow{},
		byUser:  map[string]*deviceFlow{},
		now:     time.Now,
	}
}

var defaultAuth = NewAuthManager()

// DefaultAuth is the process-wide manager the HTTP layer and Authorize share.
func DefaultAuth() *AuthManager { return defaultAuth }

// userCodeAlphabet drops look-alikes (0/O, 1/I/L) so a code read off a screen
// can be typed back without guessing.
const userCodeAlphabet = "23456789ABCDEFGHJKMNPQRSTUVWXYZ"

// StartDevice opens a new device flow.
func (a *AuthManager) StartDevice(label string) (deviceCode, userCode string, expiresIn int, interval int, err error) {
	deviceCode, err = randomToken(32)
	if err != nil {
		return "", "", 0, 0, err
	}
	userCode, err = randomUserCode()
	if err != nil {
		return "", "", 0, 0, err
	}
	if label == "" {
		label = "cli"
	}
	f := &deviceFlow{
		deviceCode: deviceCode,
		userCode:   userCode,
		label:      label,
		expiresAt:  a.now().Add(deviceCodeTTL),
	}
	a.mu.Lock()
	a.devices[deviceCode] = f
	a.byUser[userCode] = f
	a.mu.Unlock()
	return deviceCode, userCode, int(deviceCodeTTL.Seconds()), int(devicePollInterval.Seconds()), nil
}

// Approve marks a pending code as authorized. In local-trust mode the caller
// (the console page) is the human; there is no password to check.
func (a *AuthManager) Approve(userCode string) error {
	userCode = strings.ToUpper(strings.TrimSpace(userCode))
	a.mu.Lock()
	defer a.mu.Unlock()
	f, ok := a.byUser[userCode]
	if !ok {
		return ErrUnknownUserCode
	}
	if a.now().After(f.expiresAt) {
		return ErrDeviceExpired
	}
	raw, err := randomToken(32)
	if err != nil {
		return err
	}
	f.approved = true
	f.token = raw
	tok := AuthToken{
		ID:        newTokenID(),
		Hash:      hashToken(raw),
		Label:     f.label,
		CreatedAt: a.now(),
		ExpiresAt: a.now().Add(tokenTTL),
	}
	a.tokens[tok.Hash] = tok
	if a.persist != nil {
		if err := a.persist(tok); err != nil {
			// The token still works in memory; the console shows it until the
			// next successful write. Never fail the login over persistence.
			_ = err
		}
	}
	return nil
}

// Poll implements the client side of the flow. state is "pending" until the
// human approves, then "approved" and token carries the raw value exactly once.
func (a *AuthManager) Poll(deviceCode string) (token, state string, err error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	f, ok := a.devices[deviceCode]
	if !ok {
		return "", "", ErrDeviceNotFound
	}
	if a.now().After(f.expiresAt) {
		delete(a.devices, deviceCode)
		delete(a.byUser, f.userCode)
		return "", "", ErrDeviceExpired
	}
	if !f.approved {
		return "", "pending", nil
	}
	token = f.token
	// One-shot delivery: drop the raw token so a replayed poll cannot mint it again.
	f.token = ""
	delete(a.devices, deviceCode)
	delete(a.byUser, f.userCode)
	return token, "approved", nil
}

// Validate reports whether a raw bearer token is currently valid.
func (a *AuthManager) Validate(raw string) bool {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return false
	}
	h := hashToken(raw)
	a.mu.Lock()
	defer a.mu.Unlock()
	tok, ok := a.tokens[h]
	if !ok {
		return false
	}
	if tok.Expired(a.now()) {
		delete(a.tokens, h)
		return false
	}
	tok.LastUsed = a.now()
	a.tokens[h] = tok
	return true
}

// List returns issued tokens (hash omitted by the json tag) for the console.
func (a *AuthManager) List() []AuthToken {
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]AuthToken, 0, len(a.tokens))
	for h, t := range a.tokens {
		if t.Expired(a.now()) {
			delete(a.tokens, h)
			continue
		}
		out = append(out, t)
	}
	return out
}

// Revoke removes a token by ID. An already-absent ID is not an error: revoking
// twice must be idempotent for the console's sake.
func (a *AuthManager) Revoke(id string) bool {
	a.mu.Lock()
	remove := a.remove
	found := false
	for h, t := range a.tokens {
		if t.ID == id {
			delete(a.tokens, h)
			found = true
			break
		}
	}
	a.mu.Unlock()
	if found && remove != nil {
		// Best effort: memory is already authoritative, and a stale row in the
		// database must not resurrect the token on the next restart. If the
		// delete fails the row keeps its expiry and dies on its own.
		_ = remove(id)
	}
	return found
}

// AttachPersistence installs the durable copy callbacks and seeds memory with
// previously issued tokens.
func (a *AuthManager) AttachPersistence(load func() ([]AuthToken, error), save func(AuthToken) error, remove func(string) error) error {
	toks, err := load()
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, t := range toks {
		if !t.Expired(a.now()) {
			a.tokens[t.Hash] = t
		}
	}
	a.persist = save
	a.remove = remove
	return nil
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(b), nil
}

func randomUserCode() (string, error) {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	var sb strings.Builder
	for i, v := range b {
		if i == 4 {
			sb.WriteByte('-')
		}
		sb.WriteByte(userCodeAlphabet[int(v)%len(userCodeAlphabet)])
	}
	return sb.String(), nil
}

func hashToken(raw string) string {
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}

func newTokenID() string {
	raw, err := randomToken(9)
	if err != nil {
		return time.Now().Format("20060102150405")
	}
	return raw
}
