package chat

import (
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

// keptIDs is the ids a listing gives, with " (not answering)" after each
// marked so.
func keptIDs(out map[string]any) []string {
	ids := []string{}
	ms, _ := out["models"].([]any)
	for _, x := range ms {
		m, _ := x.(map[string]any)
		id, _ := m["id"].(string)
		if m["notAnswering"] == true {
			id += " (not answering)"
		}
		ids = append(ids, id)
	}
	return ids
}

func setModels(gw *fakeGateway, body string) {
	gw.mu.Lock()
	gw.models = body
	gw.mu.Unlock()
}

func setDown(gw *fakeGateway, down bool) {
	gw.mu.Lock()
	gw.down = down
	gw.mu.Unlock()
}

// A session the gateway names as not answering keeps its models in the
// list, marked so, and the list is not called partial; once it answers its
// models are listed as before, and a model gone from a session that
// answers is gone.
func TestASessionNotAnsweringKeepsItsModels(t *testing.T) {
	_, srv, gw, _ := newTestModule(t, nil)
	setModels(gw, `{"data":[{"id":"session:ada:lab/coder"},{"id":"session:ada:lab/writer"},{"id":"local-big"}]}`)
	if got := strings.Join(keptIDs(get(t, srv.URL+"/api/chat/models")), ","); got != "session:ada:lab/coder,session:ada:lab/writer,local-big" {
		t.Fatalf("first: %s", got)
	}
	setModels(gw, `{"data":[{"id":"local-big"}],"unreachable_sessions":[{"owner":"ada","name":"lab"}]}`)
	out := get(t, srv.URL+"/api/chat/models?refresh=1")
	if got := strings.Join(keptIDs(out), ","); got != "local-big,session:ada:lab/coder (not answering),session:ada:lab/writer (not answering)" || out["partial"] != nil {
		t.Fatalf("session down: %s %v", got, out["partial"])
	}
	// Still down at the next listing: still kept.
	if got := strings.Join(keptIDs(get(t, srv.URL+"/api/chat/models?refresh=1")), ","); !strings.Contains(got, "session:ada:lab/coder (not answering)") {
		t.Fatalf("down again: %s", got)
	}
	// Back, without writer: coder listed as before, writer gone.
	setModels(gw, `{"data":[{"id":"session:ada:lab/coder"},{"id":"local-big"}]}`)
	if got := strings.Join(keptIDs(get(t, srv.URL+"/api/chat/models?refresh=1")), ","); got != "session:ada:lab/coder,local-big" {
		t.Fatalf("back: %s", got)
	}
}

// A gateway that does not answer: what was listed is kept, marked as not
// answering, and the listing says partial; it is kept a short while and
// not asked again by every request, and a listing read in full replaces it.
// With nothing listed before, the failure is said as before.
func TestAListThatCannotBeReadKeepsWhatWasListed(t *testing.T) {
	was, wasKeep := partialFresh, partialKeep
	partialFresh, partialKeep = 300*time.Millisecond, 2*time.Second
	t.Cleanup(func() { partialFresh, partialKeep = was, wasKeep })
	_, srv, gw, listings := newTestModule(t, nil)
	setDown(gw, true)
	out := get(t, srv.URL+"/api/chat/models")
	if len(keptIDs(out)) != 0 || out["error"] == nil {
		t.Fatalf("down, nothing known: %v", out)
	}
	setDown(gw, false)
	setModels(gw, `{"data":[{"id":"bed-coder"}]}`)
	if got := strings.Join(keptIDs(get(t, srv.URL+"/api/chat/models?refresh=1")), ","); got != "bed-coder" {
		t.Fatalf("up: %s", got)
	}
	setDown(gw, true)
	out = get(t, srv.URL+"/api/chat/models?refresh=1")
	if got := strings.Join(keptIDs(out), ","); got != "bed-coder (not answering)" || out["partial"] == nil || out["error"] != nil {
		t.Fatalf("down: %s %v", got, out)
	}
	n := atomic.LoadInt32(listings)
	for i := 0; i < 5; i++ {
		get(t, srv.URL+"/api/chat/models")
	}
	if k := atomic.LoadInt32(listings); k != n {
		t.Fatalf("asked %d more times within its short while", k-n)
	}
	// Back: the next listing after the short while asks again behind the
	// answer, and the one after has it in full.
	setDown(gw, false)
	time.Sleep(400 * time.Millisecond)
	get(t, srv.URL+"/api/chat/models")
	deadline := time.Now().Add(3 * time.Second)
	for {
		out = get(t, srv.URL+"/api/chat/models")
		if strings.Join(keptIDs(out), ",") == "bed-coder" && out["partial"] == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("not replaced: %v", out)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A message to the chat's model while it is kept as not answering is sent,
// and fails in words that name the model, with Retry.
func TestAMessageToAModelNotAnsweringSaysSoByName(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	setModels(gw, `{"data":[{"id":"bed-coder"}]}`)
	get(t, srv.URL+"/api/chat/models")
	setDown(gw, true)
	get(t, srv.URL+"/api/chat/models?refresh=1")
	c := m.Conv.Create(nil, "")
	sse := post(t, srv.URL, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "model": "bed-coder", "messages": []any{map[string]any{"role": "user", "content": "Hello"}}})
	if !strings.Contains(sse, `"message":"bed-coder is not answering now (the connection closed before it answered). Retry sends the message again."`) {
		t.Fatalf("%s", sse)
	}
}

// piko's model check reads the same: a session not answering keeps its
// model offered, and a list not read in full changes nothing.
func TestPikosModelCheckKeepsAModelNotAnswering(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	setModels(gw, `{"data":[{"id":"session:ada:lab/coder"},{"id":"local-big"}]}`)
	get(t, srv.URL+"/api/chat/models")
	setModels(gw, `{"data":[{"id":"local-big"}],"unreachable_sessions":[{"owner":"ada","name":"lab"}]}`)
	get(t, srv.URL+"/api/chat/models?refresh=1")
	enabled, _, ok := m.enabledModels(viewerReq())
	if !ok || pickPWCodeModel("session:ada:lab/coder", "", enabled, nil) != "" {
		t.Fatalf("session down: %v %v", ok, enabled)
	}
	setDown(gw, true)
	get(t, srv.URL+"/api/chat/models?refresh=1")
	if _, _, ok := m.enabledModels(viewerReq()); ok {
		t.Fatal("a list not read in full was read as what is offered")
	}
}

// viewerReq is a request of the Studio's one viewer.
func viewerReq() *http.Request {
	r, _ := http.NewRequest("GET", "http://studio.test/", nil)
	return r
}

// A model kept as not answering that answers again, with a failure of its
// own (here a 400), is said in that failure's words, not as one that is
// not answering: the listing is not read again first.
func TestAModelKeptAsNotAnsweringThatAnswersKeepsItsWords(t *testing.T) {
	m, srv, gw, _ := newTestModule(t, nil)
	setModels(gw, `{"data":[{"id":"bed-coder"}]}`)
	get(t, srv.URL+"/api/chat/models")
	setDown(gw, true)
	get(t, srv.URL+"/api/chat/models?refresh=1")
	setDown(gw, false)
	body := map[string]any{"error": map[string]any{"message": "the prompt is too long for this model"}}
	gw.mu.Lock()
	gw.queue = append(gw.queue, reply{status: 400, body: body})
	gw.mu.Unlock()
	c := m.Conv.Create(nil, "")
	sse := post(t, srv.URL, map[string]any{"conversationId": c.ID, "userMessageId": "u1", "model": "bed-coder", "messages": []any{map[string]any{"role": "user", "content": "Hello"}}})
	if strings.Contains(sse, "not answering now") {
		t.Fatalf("a 400 was said as no answer: %s", sse)
	}
	if !strings.Contains(sse, "the prompt is too long for this model") {
		t.Fatalf("the gateway's words are lost: %s", sse)
	}
}

// With nothing known (a Studio started while the endpoint is down), a list
// that could not be read is not served past its short while: the person
// starts their server and reloads the page once, and that one ask, after
// partialFresh, gives the models.
func TestNothingKnownAListThatComesUpIsReadAtTheNextAsk(t *testing.T) {
	was, wasKeep := partialFresh, partialKeep
	partialFresh, partialKeep = 300*time.Millisecond, 10*time.Second
	t.Cleanup(func() { partialFresh, partialKeep = was, wasKeep })
	_, srv, gw, _ := newTestModule(t, nil)
	setDown(gw, true)
	if out := get(t, srv.URL+"/api/chat/models"); len(keptIDs(out)) != 0 || out["error"] == nil {
		t.Fatalf("down, nothing known: %v", out)
	}
	setDown(gw, false)
	setModels(gw, `{"data":[{"id":"bed-coder"}]}`)
	time.Sleep(400 * time.Millisecond)
	if out := get(t, srv.URL+"/api/chat/models"); strings.Join(keptIDs(out), ",") != "bed-coder" || out["error"] != nil {
		t.Fatalf("up, one ask after the short while: %v", out)
	}
}
