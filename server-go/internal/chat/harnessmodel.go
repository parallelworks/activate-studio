package chat

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/apierr"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonobj"
	"github.com/parallelworks/activate-studio/server-go/internal/llm"
	"github.com/parallelworks/activate-studio/server-go/internal/modelkeys"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// The model relay: an OpenAI-compatible endpoint on this Studio, one for
// each chat an outside harness is answering, which passes its model calls
// on with the credential, the model and the allocation the person's message
// came with. So a harness, and the code it runs, holds no key of the
// person's; a sign-in that is renewed while it works is the one used; and
// the tools it calls, which its model's answers name, show in the chat as
// they run, whatever the harness itself reports.
//
// It answers only while the Studio follows a turn in that chat, and only to
// the key the harness was started with.

// harnessKeyKind marks a relay key, so that no other of the Studio's sealed
// tokens opens the relay, nor this one anything else.
const (
	harnessKeyKind = "harness-model"
	harnessKeyTTL  = 30 * 24 * time.Hour
	// harnessBodyLimit bounds one call's request.
	harnessBodyLimit = 64 << 20
)

// issueHarnessKey is the key harness id's model calls are made with.
func (m *Module) issueHarnessKey(id string) (string, error) {
	return m.sealToken(chatToken{Kind: harnessKeyKind, Harness: id, Exp: time.Now().Add(harnessKeyTTL).Unix()})
}

// harnessModel is one model call of an outside harness's.
func (m *Module) harnessModel(w http.ResponseWriter, r *http.Request) error {
	refuse := func(status int, msg string) error {
		return reqbody.JSON(w, status, reqbody.O("error", reqbody.O("message", msg, "type", "studio")))
	}
	key, ok := m.unsealToken(taskBearer(r), harnessKeyKind)
	if !ok {
		return refuse(401, "this key does not open the Studio's model relay")
	}
	t := m.harnessTurns.get(r.PathValue("id"))
	if t == nil || t.info.ID != key.Harness {
		return refuse(409, "no reply is being written in this chat")
	}
	if why := m.harnessBars(user(t.r), t.info.Name); why != "" {
		return refuse(403, why)
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, harnessBodyLimit))
	if err != nil {
		return apierr.New(413, "the model call is too large")
	}
	body, err := jsonobj.Parse(raw)
	if err != nil {
		return refuse(400, "the model call is not JSON")
	}
	t.sawResults(raw)
	// The chat's model, whatever the call asks for.
	_ = body.SetValue("model", t.model)
	kwargs, effort := withEffort(m.templateKwargsFor(t.model), t.effort)
	if kwargs != nil && jsonobj.IsNullish(body.Get("chat_template_kwargs")) {
		body.Set("chat_template_kwargs", kwargs)
	}
	if effort != "" && jsonobj.IsNullish(body.Get("reasoning_effort")) {
		_ = body.SetValue("reasoning_effort", effort)
	}
	payload, err := jsonobj.Marshal(body)
	if err != nil {
		return err
	}

	var apiKey, base string
	var ep *modelkeys.Endpoint
	if m.LLM.IsSidecarModel(t.model) {
		apiKey, base = m.LLM.SidecarKey, m.LLM.SidecarBase
	} else {
		// The person's, as it is now.
		cred := m.cred(t.r)
		if cred == nil {
			m.refreshAccess(t.r, 15000)
			cred = m.cred(t.r)
		}
		if cred != nil {
			apiKey, base, ep = cred.Key, cred.Base(), cred.Endpoint
		} else if m.personalRequired(nil) {
			return refuse(403, m.signInFirstFor(t.r))
		} else {
			apiKey = m.deploymentModelsKey()
		}
	}
	if base == "" {
		base = m.gatewayBase()
	}
	// Stop ends the call too.
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	defer context.AfterFunc(t.r.Context(), cancel)()
	req, err := http.NewRequestWithContext(ctx, "POST", llm.WithQuery(base+"/chat/completions", ep), bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header = llm.Headers(apiKey, ep)
	req.Header.Set("Content-Type", "application/json")
	if t.allocation != "" {
		req.Header.Set("X-Allocation", t.allocation)
	}
	up, err := m.LLM.Do(req, ep)
	if err != nil {
		m.A.Log.Warn("an outside harness's model call failed", "harness", t.info.ID, "model", t.model, "err", err.Error())
		return refuse(502, "the model could not be reached: "+err.Error())
	}
	defer up.Body.Close()
	ct := up.Header.Get("Content-Type")
	if ct == "" {
		ct = "application/json"
	}
	if v := up.Header.Get("Retry-After"); v != "" {
		w.Header().Set("Retry-After", v)
	}
	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(up.StatusCode)
	if up.StatusCode < 200 || up.StatusCode > 299 {
		m.A.Log.Warn("an outside harness's model call was refused", "harness", t.info.ID, "model", t.model, "status", up.StatusCode)
		_, _ = io.Copy(w, up.Body)
		return nil
	}
	var out io.Writer = flushWriter{w}
	if !choosesTools(body.Get("tool_choice")) {
		_, _ = io.Copy(out, up.Body)
		return nil
	}
	var said relayed
	if strings.HasPrefix(ct, "text/event-stream") {
		said.readStream(io.TeeReader(up.Body, out))
	} else {
		b, _ := io.ReadAll(up.Body)
		_, _ = out.Write(b)
		said.readAnswer(b)
	}
	t.sawAnswer(said)
	return nil
}

// choosesTools: the call leaves it to the model which tools to call, as
// against one that must call a given tool, which is how an answer in a set
// form is asked for.
func choosesTools(choice json.RawMessage) bool {
	if jsonobj.IsNullish(choice) {
		return true
	}
	s, ok := jsonobj.String(choice)
	return ok && s == "auto"
}

// flushWriter passes a stream on as it comes.
type flushWriter struct{ w http.ResponseWriter }

func (f flushWriter) Write(b []byte) (int, error) {
	n, err := f.w.Write(b)
	if fl, ok := f.w.(http.Flusher); ok {
		fl.Flush()
	}
	return n, err
}

// relayedCall is a tool call in a model's answer.
type relayedCall struct {
	Index    int    `json:"index"`
	ID       string `json:"id"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

// relayedWords is a message's content: a string, or a list of parts.
type relayedWords string

func (c *relayedWords) UnmarshalJSON(b []byte) error {
	var s string
	if json.Unmarshal(b, &s) == nil {
		*c = relayedWords(s)
		return nil
	}
	var parts []struct {
		Text string `json:"text"`
	}
	if json.Unmarshal(b, &parts) == nil {
		for _, p := range parts {
			s += p.Text
		}
		*c = relayedWords(s)
	}
	return nil
}

// relayed is what a model answered.
type relayed struct {
	text  string
	calls []relayedCall
}

func (a *relayed) readAnswer(b []byte) {
	var v struct {
		Choices []struct {
			Message struct {
				Content relayedWords  `json:"content"`
				Calls   []relayedCall `json:"tool_calls"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(b, &v) != nil || len(v.Choices) == 0 {
		return
	}
	a.text, a.calls = string(v.Choices[0].Message.Content), v.Choices[0].Message.Calls
}

// readStream reads the answer out of a streamed one, to its end.
func (a *relayed) readStream(r io.Reader) {
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 16<<20)
	at := map[int]int{}
	for sc.Scan() {
		data, ok := strings.CutPrefix(sc.Text(), "data:")
		if !ok {
			continue
		}
		var v struct {
			Choices []struct {
				Delta struct {
					Content relayedWords  `json:"content"`
					Calls   []relayedCall `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(strings.TrimSpace(data)), &v) != nil || len(v.Choices) == 0 {
			continue
		}
		d := v.Choices[0].Delta
		a.text += string(d.Content)
		for _, c := range d.Calls {
			i, ok := at[c.Index]
			if !ok {
				i = len(a.calls)
				at[c.Index] = i
				a.calls = append(a.calls, c)
				continue
			}
			have := &a.calls[i]
			if c.ID != "" {
				have.ID = c.ID
			}
			have.Function.Name += c.Function.Name
			have.Function.Arguments += c.Function.Arguments
		}
	}
	// What is left of one the scanner could not read still goes on.
	_, _ = io.Copy(io.Discard, r)
}

// sawAnswer shows the tools a model's answer calls, after what it said
// before calling them.
func (t *harnessTurn) sawAnswer(a relayed) {
	if len(a.calls) == 0 {
		return
	}
	if s := strings.TrimSpace(a.text); s != "" {
		t.progress(s)
	}
	for _, c := range a.calls {
		t.call(c.ID, c.Function.Name, c.Function.Arguments)
	}
}

// toolFailedRe is how the result of a tool that failed begins: the endpoint's
// messages do not say whether it did.
var toolFailedRe = regexp.MustCompile(`^(?:Error\b|Tool error\b|\[UNSAFE\]|The text search cannot be read)`)

// sawResults settles the calls whose results a model call carries.
func (t *harnessTurn) sawResults(body []byte) {
	var v struct {
		Messages []struct {
			Role    string       `json:"role"`
			ID      string       `json:"tool_call_id"`
			Content relayedWords `json:"content"`
		} `json:"messages"`
	}
	if json.Unmarshal(body, &v) != nil {
		return
	}
	for _, mm := range v.Messages {
		if mm.Role == "tool" {
			s := string(mm.Content)
			t.result(mm.ID, s, toolFailedRe.MatchString(s))
		}
	}
}
