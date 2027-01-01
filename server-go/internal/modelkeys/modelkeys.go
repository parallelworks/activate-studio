// Package modelkeys is server/src/credentials.ts: the personal model
// credentials of each verified user, the key one user shares for the
// deployment, and the one user's key on a Studio with sign-in off.
//
// Storage is Node's: INDEX_BASE/user-credentials.json (the vault, written
// 0600 with JSON.stringify(v, null, 1)) holds the shared key and, with
// sign-in off, the one user's; its blobs are sealed with
// INDEX_BASE/.credentials-secret (internal/keycookie). A signed-in user's
// key lives in memory for 12 hours, and its durable copy is the sealed
// browser cookie (ade_mk, ade_mkp), which hydrates the memory copy on a
// request. Keys and header values are never logged and never sent to the
// browser.
//
// A person has two slots: their ACTIVATE key (no base URL), which the
// platform and chat use, and their own OpenAI-compatible endpoint (a base
// URL), which only chat uses. Saving or removing one leaves the other
// alone. Where one value is kept, as in every earlier build (the ade_mk
// cookie, the one owner's vault entry, the copy Node is sent), it is the
// ACTIVATE key, or the endpoint when there is no key; the endpoint beside
// a key goes in ade_me and in the vault entry's "endpoint" field.
package modelkeys

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/keycookie"
	"github.com/parallelworks/activate-studio/server-go/internal/unread"
)

// SingleOwner is the one user of a Studio with sign-in off.
const SingleOwner = "single"

// SignInFirst is the refusal of a model call for a person without a
// credential of their own where REQUIRE_PERSONAL_KEY asks for one: the
// Assistant's words, for every call made for a person.
const SignInFirst = "Sign in with ACTIVATE first, under Settings, Accounts. The models here need an account of your own."

// SignInAgain is what it says instead to a person whose kept ACTIVATE
// sign-in stopped working.
const SignInAgain = "Your ACTIVATE sign-in stopped working: the platform no longer accepts it. Sign in again under Settings, Accounts."

// sharedSub is the vault subject of the key a user shares for everyone.
const sharedSub = "__shared__"

const sessionTTL = 12 * time.Hour

// Header is one extra header an endpoint takes.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// Endpoint is EndpointOptions: what an endpoint needs beyond its base URL
// and key. Field order is Node's.
type Endpoint struct {
	Auth    string   `json:"auth,omitempty"`
	Headers []Header `json:"headers,omitempty"`
	Models  []string `json:"models,omitempty"`
	Query   string   `json:"query,omitempty"`
	// Protocol is "anthropic" for Anthropic's Messages API, "" for the
	// OpenAI chat completions shape.
	Protocol string `json:"protocol,omitempty"`
}

// AuthOr is the header the key goes in, bearer when unset.
func (e *Endpoint) AuthOr() string {
	if e == nil || e.Auth == "" {
		return "bearer"
	}
	return e.Auth
}

// Summary is endpointSummary: header names, never values.
type Summary struct {
	Auth     string   `json:"auth"`
	Headers  []string `json:"headers"`
	Models   []string `json:"models"`
	Query    string   `json:"query"`
	Protocol string   `json:"protocol"`
}

// SummaryOf is endpointSummary(o), nil for no options.
func SummaryOf(o *Endpoint) *Summary {
	if o == nil {
		return nil
	}
	s := &Summary{Auth: o.AuthOr(), Headers: []string{}, Models: o.Models, Query: o.Query, Protocol: o.Protocol}
	if s.Protocol == "" {
		s.Protocol = "openai"
	}
	for _, h := range o.Headers {
		s.Headers = append(s.Headers, h.Name)
	}
	if s.Models == nil {
		s.Models = []string{}
	}
	return s
}

// Cred is UserCred: the caller's own key, where it goes, and its options.
type Cred struct {
	Key      string
	BaseURL  *string
	Endpoint *Endpoint
}

// Base is the base URL, "" for the platform gateway.
func (c *Cred) Base() string {
	if c == nil || c.BaseURL == nil {
		return ""
	}
	return *c.BaseURL
}

// Store is the module: one per server.
type Store struct {
	indexBase   string
	vaultFile   string
	sealer      *keycookie.Sealer
	authEnabled func() bool
	disabled    func() bool
	now         func() time.Time
	// onKey, under mu: OnKey's.
	onKey []func(sub string)

	// SignIn is the person's own platform sign-in token, "" for none
	// (ResolveOrSignIn).
	SignIn func(sub string) string

	mu sync.Mutex
	// sessions holds each person's ACTIVATE key, endpoints their own
	// model endpoint: two slots, so saving or removing one leaves the
	// other alone.
	sessions  map[string]*session
	endpoints map[string]*session
	vaultMu   sync.Mutex
}

type session struct {
	key        string
	expiresAt  time.Time
	addedAt    string
	last4      string
	kind       string
	credExpiry *string
	baseURL    *string
	endpoint   *Endpoint
	// persist: kept in the person's browser cookie (false when they chose
	// not to keep it there).
	persist bool
}

// New is the store beside indexBase. authEnabled is authEnabled(); a
// Studio with sign-in off keeps its one user's key in the vault.
func New(indexBase string, authEnabled func() bool) *Store {
	return &Store{
		indexBase:   indexBase,
		vaultFile:   filepath.Join(indexBase, "user-credentials.json"),
		sealer:      keycookie.New(indexBase),
		authEnabled: authEnabled,
		disabled:    func() bool { return os.Getenv("DISABLE_PERSONAL_KEYS") == "1" },
		now:         time.Now,
		sessions:    map[string]*session{},
		endpoints:   map[string]*session{},
	}
}

// Sealer is the cookie sealer the store uses.
func (s *Store) Sealer() *keycookie.Sealer { return s.sealer }

// Disabled is personalKeysDisabled().
func (s *Store) Disabled() bool { return s.disabled() }

func (s *Store) onDisk(sub string) bool { return sub == SingleOwner && !s.authEnabled() }

// KeepsOnDisk reports whether sub's keys are kept on this computer (sealed,
// in the Studio's folder), not only held while the Studio runs.
func (s *Store) KeepsOnDisk(sub string) bool { return s.onDisk(sub) }

func iso(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func expired(isoTime *string, now time.Time) bool {
	if isoTime == nil || *isoTime == "" {
		return false
	}
	t, err := time.Parse(time.RFC3339Nano, *isoTime)
	if err != nil {
		return false // Date.parse NaN < now is false
	}
	return t.Before(now)
}

// inspect: a JWT-shaped key is a token with its expiry.
func inspect(key string) (kind string, expiresAt *string) {
	parts := strings.Split(key, ".")
	if len(parts) == 3 {
		p := strings.NewReplacer("-", "+", "_", "/").Replace(parts[1])
		raw, err := base64.StdEncoding.DecodeString(padB64(p))
		if err != nil {
			raw, err = base64.RawStdEncoding.DecodeString(strings.TrimRight(p, "="))
		}
		if err == nil {
			var payload map[string]any
			if json.Unmarshal(raw, &payload) == nil {
				if exp, ok := payload["exp"].(float64); ok {
					v := iso(time.UnixMilli(int64(exp * 1000)))
					return "token", &v
				}
				return "token", nil
			}
		}
	}
	return "api-key", nil
}

func padB64(s string) string {
	if m := len(s) % 4; m != 0 {
		return s + strings.Repeat("=", 4-m)
	}
	return s
}

// NoKey is the key the Settings page and the setup wizard save for an
// endpoint that takes none (a model server on this computer): no key of
// the person's is sent with it, only this marker as the bearer token.
const NoKey = "none"

func last4Of(key string) string {
	t := strings.TrimRight(key, "=")
	r := []rune(t)
	if len(r) > 4 {
		r = r[len(r)-4:]
	}
	return string(r)
}

/* ---- endpoint options ---- */

var (
	auths       = []string{"bearer", "api-key", "x-api-key", "none"}
	authHeader  = map[string]string{"bearer": "authorization", "api-key": "api-key", "x-api-key": "x-api-key"}
	reserved    = map[string]bool{"host": true, "content-type": true, "content-length": true, "connection": true, "transfer-encoding": true, "accept-encoding": true, "x-allocation": true}
	tokenRe     = regexp.MustCompile("^[!#$%&'*+.^_`|~0-9A-Za-z-]+$")
	badValueRe  = regexp.MustCompile("[\r\n\x00]")
	splitModels = regexp.MustCompile(`[\n,]`)
)

// NormalizeBaseURL is normalizeBaseUrl: trimmed, no trailing slash, nil
// when empty.
func NormalizeBaseURL(v any) *string {
	s := strings.TrimSpace(jsString(v))
	s = strings.TrimRight(s, "/")
	if s == "" {
		return nil
	}
	return &s
}

func jsString(v any) string {
	switch x := v.(type) {
	case nil:
		return ""
	case string:
		return x
	case json.Number:
		return x.String()
	case bool:
		if x {
			return "true"
		}
		return "false"
	case float64:
		b, _ := json.Marshal(x)
		return string(b)
	default:
		b, _ := json.Marshal(x)
		return string(b)
	}
}

// Problem is a validation message, for a 400.
type Problem struct{ Msg string }

func (p *Problem) Error() string { return p.Msg }

func problem(f string, a ...any) error { return &Problem{fmt.Sprintf(f, a...)} }

// NormalizeEndpoint is normalizeEndpointOptions(raw, stored): raw is the
// decoded JSON value (nil for null or absent).
func NormalizeEndpoint(raw any, stored *Endpoint) (*Endpoint, error) {
	if raw == nil {
		return nil, nil
	}
	r, ok := raw.(map[string]any)
	if !ok {
		return nil, problem("endpoint options must be an object")
	}
	auth := "bearer"
	if a, has := r["auth"]; has && a != nil && a != "" {
		auth = jsString(a)
	}
	if !contains(auths, auth) {
		return nil, problem("unknown key header %q", jsString(r["auth"]))
	}
	var headers []Header
	var rows []any
	if h, has := r["headers"]; has && h != nil {
		list, ok := h.([]any)
		if !ok {
			return nil, problem("headers must be a list")
		}
		rows = list
	}
	if len(rows) > 20 {
		return nil, problem("at most 20 extra headers")
	}
	for _, row := range rows {
		m, _ := row.(map[string]any)
		name := strings.TrimSpace(jsString(m["name"]))
		value := ""
		if g, has := m["value"]; has && g != nil {
			value = strings.TrimSpace(jsString(g))
		}
		if name == "" && value == "" {
			continue
		}
		if name == "" || len([]rune(name)) > 100 || !tokenRe.MatchString(name) {
			return nil, problem("%q is not a valid header name", firstRunes(name, 100))
		}
		lower := strings.ToLower(name)
		if reserved[lower] {
			return nil, problem("the Studio sets %s itself", name)
		}
		if authHeader[auth] == lower {
			return nil, problem("the key is already sent as %s; choose None as the key header to set %s yourself", name, name)
		}
		for _, h := range headers {
			if strings.ToLower(h.Name) == lower {
				return nil, problem("%s is listed twice", name)
			}
		}
		if value == "" && stored != nil {
			for _, h := range stored.Headers {
				if strings.ToLower(h.Name) == lower {
					value = h.Value
					break
				}
			}
		}
		if value == "" {
			return nil, problem("header %s needs a value", name)
		}
		if len([]rune(value)) > 4096 || badValueRe.MatchString(value) {
			return nil, problem("the value of %s is not a valid header value", name)
		}
		headers = append(headers, Header{name, value})
	}
	var list []string
	switch m := r["models"].(type) {
	case nil:
	case []any:
		for _, x := range m {
			list = append(list, jsString(x))
		}
	default:
		list = splitModels.Split(jsString(m), -1)
	}
	var models []string
	seen := map[string]bool{}
	for _, x := range list {
		x = strings.TrimSpace(x)
		if x == "" || seen[x] {
			continue
		}
		seen[x] = true
		models = append(models, x)
	}
	if len(models) > 100 {
		return nil, problem("at most 100 model names")
	}
	for _, m := range models {
		if len([]rune(m)) > 200 || strings.ContainsAny(m, " \t\n\r\f\v") {
			return nil, problem("a model name is one word, at most 200 characters")
		}
	}
	query := strings.TrimLeft(strings.TrimSpace(jsString(r["query"])), "?")
	if len([]rune(query)) > 2000 || strings.ContainsAny(query, " \t\n\r\f\v#") {
		return nil, problem("the query string has spaces or a #, or is too long")
	}
	protocol := "openai"
	if p, has := r["protocol"]; has && p != nil && p != "" {
		protocol = jsString(p)
	}
	if protocol != "openai" && protocol != "anthropic" {
		return nil, problem("unknown protocol %q", jsString(r["protocol"]))
	}
	if auth == "bearer" && len(headers) == 0 && len(models) == 0 && query == "" && protocol == "openai" {
		return nil, nil
	}
	o := &Endpoint{Headers: headers, Models: models, Query: query}
	if protocol != "openai" {
		o.Protocol = protocol
	}
	if auth != "bearer" {
		o.Auth = auth
	}
	return o, nil
}

func firstRunes(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		r = r[:n]
	}
	return string(r)
}

func contains(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

/* ---- the vault ---- */

type vaultEntry struct {
	Blob        string  `json:"blob"`
	Last4       string  `json:"last4"`
	AddedAt     string  `json:"addedAt"`
	Kind        string  `json:"kind,omitempty"`
	ExpiresAt   *string `json:"expiresAt"`
	BaseURL     *string `json:"baseUrl"`
	SharedBy    string  `json:"sharedBy,omitempty"`
	SharedBySub string  `json:"sharedBySub,omitempty"`
	Opts        string  `json:"opts,omitempty"`
	// Endpoint is the one owner's endpoint beside the ACTIVATE key this
	// entry holds; earlier builds ignore it and read the key.
	Endpoint *vaultEntry `json:"endpoint,omitempty"`
}

// loadVault is the vault, empty where it cannot be read: for what reads a
// key. A removal reads it with vaultRead, a save with vaultForChange.
func (s *Store) loadVault() *jsonobj.Object {
	b, _ := unread.Read(s.indexBase, s.vaultFile, false, unread.Object)
	return parseVault(b)
}

func parseVault(b []byte) *jsonobj.Object {
	if b == nil {
		return jsonobj.New()
	}
	o, err := jsonobj.Parse(b)
	if err != nil {
		return jsonobj.New()
	}
	return o
}

// vaultRead is the vault, with the fault where it cannot be read or is
// not JSON (internal/unread's Read); the file is left where it is. A
// removal answers the fault (stillSaved), since the key is still in there.
func (s *Store) vaultRead() (*jsonobj.Object, error) {
	b, err := unread.Read(s.indexBase, s.vaultFile, false, unread.Object)
	return parseVault(b), err
}

// vaultForChange is the vault for a key about to be saved into it, or the
// refusal where it cannot be read: a change made to what was not read is
// never saved over the keys in it. A file that is not JSON is moved aside
// (internal/unread), since the save follows.
func (s *Store) vaultForChange() (*jsonobj.Object, error) {
	b, err := unread.ForChange(s.indexBase, s.vaultFile, unread.Object)
	return parseVault(b), err
}

func entryOf(v *jsonobj.Object, sub string) *vaultEntry {
	raw := v.Get(sub)
	if raw == nil {
		return nil
	}
	var e vaultEntry
	if json.Unmarshal(raw, &e) != nil {
		return nil
	}
	return &e
}

func (s *Store) saveVault(v *jsonobj.Object) error {
	compact, err := jsonobj.Marshal(v)
	if err != nil {
		return err
	}
	out, err := jsonobj.IndentJS(compact, " ")
	if err != nil {
		return err
	}
	tmp := fmt.Sprintf("%s.%d.tmp", s.vaultFile, os.Getpid())
	if err := os.WriteFile(tmp, out, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.vaultFile)
}

func setEntry(v *jsonobj.Object, sub string, e vaultEntry) {
	b, _ := jsonobj.Marshal(e)
	v.Set(sub, b)
}

func (s *Store) open(blob string) (string, bool) {
	b, err := s.sealer.Decrypt(blob)
	if err != nil {
		return "", false
	}
	return string(b), true
}

func (s *Store) openOptions(blob string) *Endpoint {
	if blob == "" {
		return nil
	}
	plain, ok := s.open(blob)
	if !ok {
		return nil
	}
	var e Endpoint
	if json.Unmarshal([]byte(plain), &e) != nil {
		return nil
	}
	return &e
}

/* ---- keys ---- */

func (s *Store) slot(endpoint bool) map[string]*session {
	if endpoint {
		return s.endpoints
	}
	return s.sessions
}

func (s *Store) liveIn(m map[string]*session, sub string) *session {
	x := m[sub]
	if x == nil {
		return nil
	}
	if s.now().After(x.expiresAt) {
		delete(m, sub)
		return nil
	}
	return x
}

// live is the person's chat-facing session: their endpoint, else their
// key.
func (s *Store) live(sub string) *session {
	if x := s.liveIn(s.endpoints, sub); x != nil {
		return x
	}
	return s.liveIn(s.sessions, sub)
}

// split is the one owner's vault entry as its two slots.
func split(e *vaultEntry) (key, endpoint *vaultEntry) {
	if e == nil {
		return nil, nil
	}
	if e.BaseURL != nil {
		c := *e
		c.Endpoint = nil
		return nil, &c
	}
	c := *e
	c.Endpoint = nil
	if e.Endpoint != nil && e.Endpoint.BaseURL != nil {
		ep := *e.Endpoint
		ep.Endpoint = nil
		return &c, &ep
	}
	return &c, nil
}

// joined is the vault entry for the two slots: the key, carrying the
// endpoint beside it, else the endpoint, as earlier builds wrote it.
func joined(key, endpoint *vaultEntry) *vaultEntry {
	if key == nil {
		return endpoint
	}
	c := *key
	c.Endpoint = endpoint
	return &c
}

// Set is setUserKey(sub, key, persist, baseUrl, endpoint): a key with no
// base URL fills the ACTIVATE slot, one with a base URL the endpoint
// slot; the other slot is left alone.
func (s *Store) Set(sub, key string, baseURL *string, endpoint any) error {
	return s.SetPersist(sub, key, baseURL, endpoint, true)
}

// SetPersist is Set, saying whether the person's cookie keeps it.
func (s *Store) SetPersist(sub, key string, baseURL *string, endpoint any, persist bool) error {
	if s.Disabled() {
		return problem("personal keys are disabled on this deployment")
	}
	if sub == sharedSub {
		return problem("reserved subject")
	}
	trimmed := strings.TrimSpace(key)
	if trimmed == "" || len([]rune(trimmed)) > 8192 {
		return problem("invalid key")
	}
	u := NormalizeBaseURL(ptrString(baseURL))
	if u != nil {
		pu, err := url.Parse(*u)
		if err != nil || pu.Scheme == "" {
			return problem("invalid provider base URL")
		}
		if !strings.HasPrefix(*u, "http://") && !strings.HasPrefix(*u, "https://") {
			return problem("provider base URL must be http(s)")
		}
	}
	var opts *Endpoint
	if u != nil {
		var err error
		switch e := endpoint.(type) {
		case *Endpoint:
			opts, err = NormalizeEndpoint(endpointValue(e), nil)
		default:
			opts, err = NormalizeEndpoint(endpoint, nil)
		}
		if err != nil {
			return err
		}
	}
	last4 := last4Of(trimmed)
	addedAt := iso(s.now())
	kind, exp := inspect(trimmed)
	if s.onDisk(sub) {
		s.vaultMu.Lock()
		defer s.vaultMu.Unlock()
		v, err := s.vaultForChange()
		if err != nil {
			return err
		}
		blob, err := s.sealer.Encrypt([]byte(trimmed))
		if err != nil {
			return err
		}
		e := vaultEntry{Blob: blob, Last4: last4, AddedAt: addedAt, Kind: kind, ExpiresAt: exp, BaseURL: u}
		if opts != nil {
			b, _ := json.Marshal(opts)
			e.Opts, _ = s.sealer.Encrypt(b)
		}
		k, ep := split(entryOf(v, sub))
		if u == nil {
			k = &e
		} else {
			ep = &e
		}
		setEntry(v, sub, *joined(k, ep))
		return s.saveVault(v)
	}
	s.mu.Lock()
	s.slot(u != nil)[sub] = &session{key: trimmed, expiresAt: s.now().Add(sessionTTL), addedAt: addedAt, last4: last4, kind: kind, credExpiry: exp, baseURL: u, endpoint: opts, persist: persist}
	hooks := s.onKey
	s.mu.Unlock()
	if u == nil {
		for _, fn := range hooks {
			fn(sub)
		}
	}
	// The person's own key is not kept in the vault: an old entry of theirs
	// is taken out where it can be read, and a vault that cannot be read
	// (said in the log by unread.Read) does not decide.
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()
	v, err := s.vaultRead()
	if err != nil {
		return nil
	}
	if v.Has(sub) {
		v.Delete(sub)
		return s.saveVault(v)
	}
	return nil
}

// OnKey calls fn with the person each time their own ACTIVATE key is set
// in memory: saved by them, or back from their browser's cookie with a
// request after a restart (Hydrate). fn runs on the caller's goroutine and
// must not wait.
func (s *Store) OnKey(fn func(sub string)) {
	s.mu.Lock()
	s.onKey = append(s.onKey, fn)
	s.mu.Unlock()
}

// endpointValue turns stored options back into the decoded-JSON shape
// NormalizeEndpoint reads.
func endpointValue(e *Endpoint) any {
	if e == nil {
		return nil
	}
	b, _ := json.Marshal(e)
	var v any
	_ = json.Unmarshal(b, &v)
	return v
}

func ptrString(p *string) any {
	if p == nil {
		return nil
	}
	return *p
}

// ScrubPersonal is scrubPersonalVaultEntries: personal entries leave the
// vault so nothing personal stays at rest. A vault that cannot be read,
// or is not JSON, is left as it is.
func (s *Store) ScrubPersonal() int {
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()
	v, err := s.vaultRead()
	if err != nil {
		return 0
	}
	n := 0
	for _, k := range v.Keys() {
		if k != sharedSub && !s.onDisk(k) {
			v.Delete(k)
			n++
		}
	}
	if n > 0 {
		_ = s.saveVault(v)
	}
	return n
}

// KeyStillSaved is the answer to a key removed while the vault cannot be
// read, or is not JSON: it went from memory, but not from the file, and
// once the file reads it would be used again.
const KeyStillSaved = "The key is not used now, but it is still saved in user-credentials.json in the Studio's data folder, which the Studio could not read. Once an administrator has made that file readable or repaired it, remove the key again, or it is used again."

// stillSaved is the refusal of a removal of sub's key from a vault not
// read; nil for a person whose keys are not kept in it (onDisk), whom it
// is never read for. sub is sharedSub for the shared key.
func (s *Store) stillSaved(sub string, err error) error {
	if err == nil || (sub != sharedSub && !s.onDisk(sub)) {
		return nil
	}
	return apierr.New(http.StatusConflict, "%s", KeyStillSaved)
}

// Clear is clearUserKey(sub): both of the person's keys. Where the vault
// cannot be read, or is not JSON, they go from memory, the file is left as
// it is, and the refusal is answered (KeyStillSaved).
func (s *Store) Clear(sub string) error {
	s.mu.Lock()
	delete(s.sessions, sub)
	delete(s.endpoints, sub)
	s.mu.Unlock()
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()
	v, err := s.vaultRead()
	if err != nil {
		return s.stillSaved(sub, err)
	}
	if v.Has(sub) {
		v.Delete(sub)
		return s.saveVault(v)
	}
	return nil
}

// ClearOne removes one of the person's keys, their endpoint or their
// ACTIVATE key, and leaves the other; as Clear where the vault cannot be
// read.
func (s *Store) ClearOne(sub string, endpoint bool) error {
	s.mu.Lock()
	delete(s.slot(endpoint), sub)
	s.mu.Unlock()
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()
	v, err := s.vaultRead()
	if err != nil {
		return s.stillSaved(sub, err)
	}
	if !v.Has(sub) {
		return nil
	}
	k, ep := split(entryOf(v, sub))
	if endpoint {
		ep = nil
	} else {
		k = nil
	}
	if e := joined(k, ep); e != nil {
		setEntry(v, sub, *e)
	} else {
		v.Delete(sub)
	}
	return s.saveVault(v)
}

// Share is shareUserKey(sub, sharedBy).
func (s *Store) Share(sub, sharedBy string) error {
	cred := s.ResolveKey(sub)
	if cred == nil {
		return problem("add your own key first, then share it")
	}
	if cred.BaseURL != nil {
		return problem("a key bound to a custom provider cannot be shared; the deployment credential always calls this deployment's gateway")
	}
	st := s.KeyStatus(sub)
	blob, err := s.sealer.Encrypt([]byte(cred.Key))
	if err != nil {
		return err
	}
	last4 := st.Last4
	if last4 == "" {
		last4 = last4Of(cred.Key)
	}
	kind := st.Kind
	if kind == "" {
		kind = "api-key"
	}
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()
	v, err := s.vaultForChange()
	if err != nil {
		return err
	}
	setEntry(v, sharedSub, vaultEntry{Blob: blob, Last4: last4, AddedAt: iso(s.now()), Kind: kind, ExpiresAt: st.CredExpiresAt, BaseURL: nil, SharedBy: sharedBy, SharedBySub: sub})
	return s.saveVault(v)
}

// ClearShared is clearSharedKey(); as Clear where the vault cannot be read.
func (s *Store) ClearShared() error {
	s.vaultMu.Lock()
	defer s.vaultMu.Unlock()
	v, err := s.vaultRead()
	if err != nil {
		return s.stillSaved(sharedSub, err)
	}
	if v.Has(sharedSub) {
		v.Delete(sharedSub)
		return s.saveVault(v)
	}
	return nil
}

// SharedStatus is SharedKeyStatus, in Node's key order.
type SharedStatus struct {
	Active        bool    `json:"active"`
	Last4         string  `json:"last4,omitempty"`
	SharedBy      *string `json:"sharedBy,omitempty"`
	SharedAt      string  `json:"sharedAt,omitempty"`
	Kind          string  `json:"kind,omitempty"`
	CredExpiresAt *string `json:"credExpiresAt,omitempty"`
	CredExpired   *bool   `json:"credExpired,omitempty"`
	Mine          *bool   `json:"mine,omitempty"`
}

// MarshalJSON writes credExpiresAt as null when active and unset.
func (st SharedStatus) MarshalJSON() ([]byte, error) {
	if !st.Active {
		return []byte(`{"active":false}`), nil
	}
	o := jsonobj.New()
	_ = o.SetValue("active", true)
	_ = o.SetValue("last4", st.Last4)
	if st.SharedBy != nil {
		_ = o.SetValue("sharedBy", *st.SharedBy)
	}
	_ = o.SetValue("sharedAt", st.SharedAt)
	_ = o.SetValue("kind", st.Kind)
	_ = o.SetValue("credExpiresAt", st.CredExpiresAt)
	_ = o.SetValue("credExpired", st.CredExpired != nil && *st.CredExpired)
	_ = o.SetValue("mine", st.Mine != nil && *st.Mine)
	return jsonobj.Marshal(o)
}

// Shared is getSharedKeyStatus(sub).
func (s *Store) Shared(sub string) SharedStatus {
	e := entryOf(s.loadVault(), sharedSub)
	if e == nil {
		return SharedStatus{}
	}
	kind := e.Kind
	if kind == "" {
		kind = "api-key"
	}
	ex := expired(e.ExpiresAt, s.now())
	mine := sub != "" && e.SharedBySub == sub
	var by *string
	if e.SharedBy != "" {
		by = &e.SharedBy
	}
	return SharedStatus{Active: true, Last4: e.Last4, SharedBy: by, SharedAt: e.AddedAt, Kind: kind, CredExpiresAt: e.ExpiresAt, CredExpired: &ex, Mine: &mine}
}

// SharedKey is resolveSharedKey(): the promoted key, if active and valid.
func (s *Store) SharedKey() string {
	e := entryOf(s.loadVault(), sharedSub)
	if e == nil || expired(e.ExpiresAt, s.now()) {
		return ""
	}
	k, _ := s.open(e.Blob)
	return k
}

// Status is UserKeyStatus, written in Node's key order by MarshalJSON.
type Status struct {
	Mode             string
	Last4            string
	AddedAt          string
	SessionExpiresAt string
	Kind             string
	CredExpiresAt    *string
	CredExpired      bool
	BaseURL          *string
	Endpoint         *Summary
}

// Fields are the status's keys and values in order, for merging into a
// payload.
func (st Status) Fields() [][2]any {
	if st.Mode == "none" || st.Mode == "" {
		return [][2]any{{"mode", "none"}}
	}
	out := [][2]any{{"mode", st.Mode}, {"last4", st.Last4}, {"addedAt", st.AddedAt}}
	if st.Mode == "session" {
		out = append(out, [2]any{"sessionExpiresAt", st.SessionExpiresAt})
	}
	out = append(out, [2]any{"kind", st.Kind}, [2]any{"credExpiresAt", st.CredExpiresAt}, [2]any{"credExpired", st.CredExpired}, [2]any{"baseUrl", st.BaseURL}, [2]any{"endpoint", st.Endpoint})
	return out
}

// Status is getUserKeyStatus(sub): the key chat uses, the person's
// endpoint, else their ACTIVATE key.
func (s *Store) Status(sub string) Status { return s.statusOf(sub, true) }

// KeyStatus is the status of the person's ACTIVATE key alone.
func (s *Store) KeyStatus(sub string) Status { return s.statusOf(sub, false) }

func (s *Store) statusOf(sub string, endpointFirst bool) Status {
	if s.onDisk(sub) {
		k, ep := split(entryOf(s.loadVault(), sub))
		e := k
		if endpointFirst && ep != nil {
			e = ep
		}
		if e == nil {
			return Status{Mode: "none"}
		}
		kind := e.Kind
		if kind == "" {
			kind = "api-key"
		}
		return Status{Mode: "stored", Last4: e.Last4, AddedAt: e.AddedAt, Kind: kind, CredExpiresAt: e.ExpiresAt, CredExpired: expired(e.ExpiresAt, s.now()), BaseURL: e.BaseURL, Endpoint: SummaryOf(s.openOptions(e.Opts))}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.liveIn(s.sessions, sub)
	if endpointFirst {
		x = s.live(sub)
	}
	if x == nil {
		return Status{Mode: "none"}
	}
	return Status{Mode: "session", Last4: x.last4, AddedAt: x.addedAt, SessionExpiresAt: iso(x.expiresAt), Kind: x.kind, CredExpiresAt: x.credExpiry, CredExpired: expired(x.credExpiry, s.now()), BaseURL: x.baseURL, Endpoint: SummaryOf(x.endpoint)}
}

// ResolveOrSignIn is the credential for a person's model calls: an
// OpenAI-compatible endpoint they chose, else their own platform sign-in
// (SignIn), else their ACTIVATE key. The sign-in comes before a pasted
// ACTIVATE key, as it does for the platform (ResolvePlatform), since it
// renews itself. A one-person Studio and a deployment without personal
// keys never use one.
func (s *Store) ResolveOrSignIn(sub string) *Cred {
	if c := s.ResolveEndpoint(sub); c != nil {
		return c
	}
	if k := s.signIn(sub); k != "" {
		return &Cred{Key: k}
	}
	return s.ResolveKey(sub)
}

// ResolvePlatform is the credential for a person's work on the platform:
// their own platform sign-in, else their ACTIVATE key; never their
// endpoint's key.
func (s *Store) ResolvePlatform(sub string) *Cred {
	if k := s.signIn(sub); k != "" {
		return &Cred{Key: k}
	}
	return s.ResolveKey(sub)
}

func (s *Store) signIn(sub string) string {
	if s.SignIn != nil && sub != "" && sub != SingleOwner && sub != sharedSub && !s.Disabled() && s.authEnabled() {
		return s.SignIn(sub)
	}
	return ""
}

// Resolve is resolveUserCred(sub): the caller's own credential for chat,
// their endpoint, else their ACTIVATE key, or nil. With sign-in off, a
// request without a user is the one user's.
func (s *Store) Resolve(sub string) *Cred {
	if c := s.ResolveEndpoint(sub); c != nil {
		return c
	}
	return s.ResolveKey(sub)
}

// ResolveKey is the person's ACTIVATE key (no base URL), or nil.
func (s *Store) ResolveKey(sub string) *Cred { return s.resolve(sub, false) }

// ResolveEndpoint is the person's own endpoint, or nil.
func (s *Store) ResolveEndpoint(sub string) *Cred { return s.resolve(sub, true) }

func (s *Store) resolve(sub string, endpoint bool) *Cred {
	if sub == "" && !s.authEnabled() {
		sub = SingleOwner
	}
	if sub == "" || sub == sharedSub || s.Disabled() {
		return nil
	}
	if s.onDisk(sub) {
		k, ep := split(entryOf(s.loadVault(), sub))
		e := k
		if endpoint {
			e = ep
		}
		if e == nil || expired(e.ExpiresAt, s.now()) {
			return nil
		}
		key, ok := s.open(e.Blob)
		if !ok || key == "" {
			return nil
		}
		c := &Cred{Key: key, BaseURL: e.BaseURL}
		if e.BaseURL != nil {
			c.Endpoint = s.openOptions(e.Opts)
		}
		return c
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	x := s.liveIn(s.slot(endpoint), sub)
	if x == nil || expired(x.credExpiry, s.now()) {
		return nil
	}
	return &Cred{Key: x.key, BaseURL: x.baseURL, Endpoint: x.endpoint}
}

func cookieKey(sub string, x *session) keycookie.Key {
	k := keycookie.Key{Sub: sub, Key: x.key, BaseURL: x.baseURL}
	if x.endpoint != nil {
		k.Options, _ = json.Marshal(x.endpoint)
	}
	return k
}

// layout is what the two cookies hold for sub: ade_mk the ACTIVATE key,
// else the endpoint (as every earlier build wrote it); ade_me the endpoint
// beside a key. kept limits it to what the person chose to keep in their
// browser.
func (s *Store) layout(sub string, kept bool) (main, beside *keycookie.Key) {
	s.mu.Lock()
	defer s.mu.Unlock()
	pick := func(m map[string]*session) *keycookie.Key {
		x := s.liveIn(m, sub)
		if x == nil || (kept && !x.persist) {
			return nil
		}
		k := cookieKey(sub, x)
		return &k
	}
	key, ep := pick(s.sessions), pick(s.endpoints)
	if key == nil {
		return ep, nil
	}
	return key, ep
}

func (s *Store) chunks(k *keycookie.Key) []string {
	if k == nil {
		return nil
	}
	c, err := s.sealer.Seal(*k)
	if err != nil {
		return nil
	}
	return c
}

// Seal is sealKeyCookie(sub): the ade_mk value, sealed with its subject,
// in cookie-sized chunks; nil when the person keeps no key in their
// browser.
func (s *Store) Seal(sub string) []string {
	main, _ := s.layout(sub, true)
	return s.chunks(main)
}

// SealEndpoint is the ade_me value: the endpoint kept beside an ACTIVATE
// key in ade_mk, sealed with its subject; nil otherwise.
func (s *Store) SealEndpoint(sub string) []string {
	_, beside := s.layout(sub, true)
	return s.chunks(beside)
}

// Hydrate is hydrateFromCookie(sub, cookieHeader): each of a signed-in
// user's keys that is not live is taken from their cookies, if sealed for
// them.
func (s *Store) Hydrate(sub, cookieHeader string) {
	if sub == "" || cookieHeader == "" || s.Disabled() {
		return
	}
	s.mu.Lock()
	hasKey, hasEndpoint := s.liveIn(s.sessions, sub) != nil, s.liveIn(s.endpoints, sub) != nil
	s.mu.Unlock()
	if hasKey && hasEndpoint {
		return
	}
	key, ep := s.sealer.Both(sub, cookieHeader)
	for _, x := range []struct {
		k   *keycookie.Key
		has bool
	}{{key, hasKey}, {ep, hasEndpoint}} {
		if x.k == nil || x.has || strings.TrimSpace(x.k.Key) == "" {
			continue
		}
		var opts any
		if len(bytes.TrimSpace(x.k.Options)) > 0 {
			_ = json.Unmarshal(x.k.Options, &opts)
		}
		_ = s.Set(sub, x.k.Key, x.k.BaseURL, opts)
	}
}

// IsProblem reports whether err is a validation message (a 400).
func IsProblem(err error) bool {
	var p *Problem
	return errors.As(err, &p)
}

// SealedSession is the person's key sealed for sub as one value (the
// header Node mirrors it from): their ACTIVATE key, else their endpoint,
// as earlier builds sent it, since Node's routes that remain are the
// platform's; "" without one.
func (s *Store) SealedSession(sub string) string {
	main, _ := s.layout(sub, false)
	return strings.Join(s.chunks(main), "")
}
