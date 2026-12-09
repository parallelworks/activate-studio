package outbound

import (
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/parallelworks/activate-studio/server-go/internal/app"
	"github.com/parallelworks/activate-studio/server-go/internal/keycookie"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/platform"
	"github.com/parallelworks/activate-studio/server-go/internal/route"
)

// StoreName is the store's file in INDEX_BASE.
const StoreName = "service-credentials.json"

// Store keeps the header an administrator stored for a service, by the
// service's origin, so a changed address never gets the one before it.
// Values are sealed with the server's secret, as personal keys are
// (keycookie), and never sent back or logged.
type Store struct {
	file   string
	sealer *keycookie.Sealer
}

type stored struct {
	Header string `json:"header"`
	Value  string `json:"value"` // sealed
}

// storeMu is for every Store of the process: they are one file.
var storeMu sync.Mutex

// NewStore is indexBase's store.
func NewStore(indexBase string) *Store {
	return &Store{file: filepath.Join(indexBase, StoreName), sealer: keycookie.New(indexBase)}
}

// origin is what target's header is kept under, or "" where none may be:
// a header is a secret, so it goes over https only, and a service on this
// computer needs none.
func origin(target *url.URL) string {
	if target == nil || target.Host == "" || target.Scheme != "https" || Loopback(target.Host) {
		return ""
	}
	return "https://" + strings.TrimSuffix(strings.ToLower(target.Host), ":443")
}

func (s *Store) read() (map[string]stored, error) {
	all := map[string]stored{}
	b, err := os.ReadFile(s.file)
	if errors.Is(err, fs.ErrNotExist) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	return all, json.Unmarshal(b, &all)
}

// Header is the name of the header stored for target, or "".
func (s *Store) Header(target *url.URL) string {
	storeMu.Lock()
	defer storeMu.Unlock()
	all, _ := s.read()
	return all[origin(target)].Header
}

// Get is the header stored for target.
func (s *Store) Get(target *url.URL) (header, value string, ok bool) {
	storeMu.Lock()
	defer storeMu.Unlock()
	all, err := s.read()
	e, have := all[origin(target)]
	if err != nil || !have {
		return "", "", false
	}
	v, err := s.sealer.Decrypt(e.Value)
	if err != nil {
		return "", "", false
	}
	return e.Header, string(v), true
}

var (
	headerForm = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9-]{0,63}):\s+(\S.*)$`)
	visible    = regexp.MustCompile(`^[\x20-\x7e]+$`)
	// notSet are headers that are the request's own, not a credential.
	notSet = regexp.MustCompile(`(?i)^(host|origin|connection|upgrade|cookie|content-.*|transfer-encoding|te|trailer|user-agent|sec-.*|proxy-.*|x-pw-.*|x-forwarded-.*|forwarded)$`)
)

// ParseHeader reads what a person types as a service's credential: a
// token, sent as a bearer, or "Name: value", sent as that header.
func ParseHeader(typed string) (header, value string, err error) {
	typed = strings.TrimSpace(typed)
	if len(typed) > 4096 || !visible.MatchString(typed) {
		return "", "", platform.KbError(400, "An access token is one line of plain characters.")
	}
	if m := headerForm.FindStringSubmatch(typed); m != nil {
		if notSet.MatchString(m[1]) {
			return "", "", platform.KbError(400, "The header "+m[1]+" is not one to sign in with.")
		}
		return http.CanonicalHeaderKey(m[1]), m[2], nil
	}
	if strings.ContainsAny(typed, " \t") {
		if f := strings.Fields(typed); len(f) != 2 || !strings.EqualFold(f[0], "bearer") {
			return "", "", platform.KbError(400, "Enter a token, or a header as Name: value.")
		}
		return "Authorization", "Bearer " + strings.Fields(typed)[1], nil
	}
	return "Authorization", "Bearer " + typed, nil
}

// Put stores typed (ParseHeader) for target, or with "" forgets it.
func (s *Store) Put(target *url.URL, typed string) error {
	at := origin(target)
	if at == "" {
		return platform.KbError(400, "An access token is stored only for an https address on another computer.")
	}
	var e stored
	if typed != "" {
		h, v, err := ParseHeader(typed)
		if err != nil {
			return err
		}
		e.Header = h
		if e.Value, err = s.sealer.Encrypt([]byte(v)); err != nil {
			return err
		}
	}
	storeMu.Lock()
	defer storeMu.Unlock()
	all, err := s.read()
	if err != nil {
		return err
	}
	if typed == "" {
		delete(all, at)
	} else {
		all[at] = e
	}
	b, err := json.MarshalIndent(all, "", " ")
	if err != nil {
		return err
	}
	tmp := s.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.file)
}

// Register adds the routes Settings stores a service's credential with:
//
//	GET /api/service-credential?url=  {stored, header}
//	PUT /api/service-credential       {url, value}; "" forgets it
//
// Administrators only, and the value is never sent back.
func Register(mux route.Mux, a *app.App) {
	routes(mux, a, NewStore(a.Cfg.IndexBase), func(r *http.Request) (bool, string) { return mainlib.Administers(mainlib.Of(a, r)) })
}

func routes(mux route.Mux, a *app.App, s *Store, administers func(*http.Request) (bool, string)) {
	h := func(f func(r *http.Request) (string, error)) http.HandlerFunc {
		return platform.Handler(a.Log, func(_ http.ResponseWriter, r *http.Request) (any, error) {
			if ok, why := administers(r); !ok {
				return nil, platform.KbError(403, why)
			}
			at, err := f(r)
			if err != nil {
				return nil, err
			}
			u, err := url.Parse(at)
			if err != nil {
				return nil, platform.KbError(400, "That is not an address.")
			}
			header := s.Header(u)
			return map[string]any{"stored": header != "", "header": header}, nil
		})
	}
	mux.HandleFunc("GET /api/service-credential", h(func(r *http.Request) (string, error) { return r.URL.Query().Get("url"), nil }))
	mux.HandleFunc("PUT /api/service-credential", h(func(r *http.Request) (string, error) {
		var body struct{ URL, Value string }
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			return "", platform.KbError(400, "That is not a request this takes.")
		}
		u, err := url.Parse(strings.TrimSpace(body.URL))
		if err != nil {
			return "", platform.KbError(400, "That is not an address.")
		}
		return u.String(), s.Put(u, strings.TrimSpace(body.Value))
	}))
}
