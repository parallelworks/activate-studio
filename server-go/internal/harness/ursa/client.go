package ursa

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/harness"
)

// client speaks the dashboard's API at base, with its bearer.
type client struct {
	base   string
	bearer string
	http   *http.Client
}

// refusedError is an answer of the dashboard's that is not a success.
type refusedError struct {
	status int
	detail string
}

func (e *refusedError) Error() string {
	if e.detail != "" {
		return e.detail
	}
	return fmt.Sprintf("URSA answered HTTP %d", e.status)
}

func isStatus(err error, status int) bool {
	var re *refusedError
	return errors.As(err, &re) && re.status == status
}

func (c *client) request(ctx context.Context, method, path string, body any) (*http.Response, error) {
	var rd io.Reader
	if body != nil {
		b, err := json.Marshal(body)
		if err != nil {
			return nil, err
		}
		rd = bytes.NewReader(b)
	}
	req, err := http.NewRequestWithContext(ctx, method, c.base+path, rd)
	if err != nil {
		return nil, err
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if c.bearer != "" {
		req.Header.Set("Authorization", "Bearer "+c.bearer)
	}
	res, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if res.StatusCode < 200 || res.StatusCode > 299 {
		defer res.Body.Close()
		b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<10))
		return nil, &refusedError{status: res.StatusCode, detail: detailOf(b)}
	}
	return res, nil
}

// detailOf is what a refusal says: FastAPI's detail, a string or a list of
// what was wrong with the request.
func detailOf(b []byte) string {
	var d struct {
		Detail json.RawMessage `json:"detail"`
	}
	if json.Unmarshal(b, &d) != nil || len(d.Detail) == 0 {
		return ""
	}
	var s string
	if json.Unmarshal(d.Detail, &s) == nil {
		return s
	}
	return string(d.Detail)
}

// call is one request whose answer is read into out (nil for none).
func (c *client) call(ctx context.Context, method, path string, body, out any) error {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	res, err := c.request(ctx, method, path, body)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	if out == nil {
		_, err = io.Copy(io.Discard, res.Body)
		return err
	}
	return json.NewDecoder(res.Body).Decode(out)
}

// agents are the ids of the agents it has.
func (c *client) agents(ctx context.Context) ([]string, error) {
	var out struct {
		Agents []struct {
			ID string `json:"agent_id"`
		} `json:"agents"`
	}
	if err := c.call(ctx, "GET", "/agents", nil, &out); err != nil {
		return nil, err
	}
	ids := make([]string, 0, len(out.Agents))
	for _, a := range out.Agents {
		ids = append(ids, a.ID)
	}
	return ids, nil
}

type sessionRec struct {
	ID string `json:"session_id"`
}

// open is a session of id, made where it is "" or the dashboard no longer
// has it.
func (c *client) open(ctx context.Context, id, agent, title, workspace string) (string, error) {
	var out struct {
		Session sessionRec `json:"session"`
	}
	if id != "" {
		err := c.call(ctx, "GET", "/sessions/"+url.PathEscape(id), nil, &out)
		if err == nil && out.Session.ID != "" {
			return out.Session.ID, nil
		}
		if err != nil && !isStatus(err, 404) {
			return "", err
		}
	}
	err := c.call(ctx, "POST", "/sessions", map[string]any{
		"agent_id": agent, "title": title, "workspace_mode": "folder", "workspace_path": workspace,
	}, &out)
	if err != nil {
		return "", err
	}
	if out.Session.ID == "" {
		return "", errors.New("URSA made no session")
	}
	return out.Session.ID, nil
}

func (c *client) patch(ctx context.Context, id string, patch map[string]any) error {
	return c.call(ctx, "PATCH", "/sessions/"+url.PathEscape(id), patch, nil)
}

// send starts a run with the message, and returns its id.
func (c *client) send(ctx context.Context, id, text, agent string, init map[string]any) (string, error) {
	var out struct {
		Run struct {
			ID string `json:"run_id"`
		} `json:"run"`
	}
	body := map[string]any{"text": text, "agent_id": agent}
	if len(init) > 0 {
		body["agent_init"] = init
	}
	if err := c.call(ctx, "POST", "/sessions/"+url.PathEscape(id)+"/message", body, &out); err != nil {
		return "", err
	}
	if out.Run.ID == "" {
		return "", errors.New("URSA started no run")
	}
	return out.Run.ID, nil
}

func (c *client) cancel(ctx context.Context, run string) error {
	return c.call(ctx, "POST", "/runs/"+url.PathEscape(run)+"/cancel", map[string]any{"reason": "user_request"}, nil)
}

// runError is why a run failed, "" when it does not say.
func (c *client) runError(ctx context.Context, run string) string {
	var out struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if c.call(ctx, "GET", "/runs/"+url.PathEscape(run), nil, &out) != nil {
		return ""
	}
	return out.Error.Message
}

// files are the files in a session's workspace. The dashboard leaves out
// hidden ones.
func (c *client) files(ctx context.Context, id string) ([]harness.File, error) {
	var out struct {
		Files []struct {
			Path  string  `json:"rel_path"`
			Size  int64   `json:"size_bytes"`
			MTime float64 `json:"mtime"`
		} `json:"files"`
	}
	if err := c.call(ctx, "GET", "/sessions/"+url.PathEscape(id)+"/workspace", nil, &out); err != nil {
		return nil, err
	}
	fs := make([]harness.File, 0, len(out.Files))
	for _, f := range out.Files {
		if f.Path == "" || own(f.Path) {
			continue
		}
		fs = append(fs, harness.File{Path: f.Path, Size: f.Size, Version: fmt.Sprintf("%d %.6f", f.Size, f.MTime)})
	}
	return fs, nil
}

// own: a file URSA keeps for itself in a workspace.
func own(path string) bool {
	top, _, _ := strings.Cut(path, "/")
	switch top {
	case "ursa_metrics", "checkpoints", "node_modules", "venv",
		// The pages Research read, and its notes on them and on the papers
		// it downloaded.
		"web_downloads", "web_summaries", "arxiv_summaries", "osti_summaries":
		return true
	}
	return strings.HasPrefix(top, "graph_store.sqlite")
}

// event is one of a run's events.
type event struct {
	Seq     int64           `json:"seq"`
	Type    string          `json:"type"`
	Level   string          `json:"level"`
	Payload json.RawMessage `json:"payload"`
}

// follow reads a run's events after seq until the stream ends, and returns
// the last one's seq. The dashboard ends the stream once the run has.
func (c *client) follow(ctx context.Context, run string, seq int64, on func(event)) (int64, error) {
	res, err := c.request(ctx, "GET", fmt.Sprintf("/runs/%s/stream?after_seq=%d", url.PathEscape(run), seq), nil)
	if err != nil {
		return seq, err
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), 32<<20)
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue
		}
		var ev event
		if json.Unmarshal([]byte(data), &ev) != nil || ev.Seq <= seq {
			continue
		}
		seq = ev.Seq
		on(ev)
	}
	return seq, sc.Err()
}
