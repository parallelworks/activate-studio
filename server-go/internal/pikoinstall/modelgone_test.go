package pikoinstall

import (
	"os"
	"strings"
	"testing"
)

// piko's error for a reply whose model call the endpoint answered with
// status and body, as pw v8.6.0 writes it.
func pikoSaid(status, body string) string { return "stream error: API error " + status + ": " + body }

// The answers of the servers piko is used with, read from their source
// (25 December 2026): vLLM's OpenAI server (_check_model; flat before
// v0.10.1, under "error" after), Ollama's OpenAI middleware (ChatHandler,
// openai.NewError), llama.cpp's server in router mode
// (router_validate_model), LiteLLM's proxy (ProxyModelNotFoundError), and
// OpenAI's own. A 404 for a wrong path in the address is each one's own.
func TestModelGoneIsToldFromEachServersAnswer(t *testing.T) {
	gone := []struct{ name, text string }{
		{"vLLM before v0.10.1", pikoSaid("404 Not Found", `{"object": "error", "message": "The model `+"`bed-coder`"+` does not exist.", "type": "NotFoundError", "param": null, "code": 404}`)},
		{"vLLM", pikoSaid("404 Not Found", `{"error": {"message": "The model `+"`bed-coder`"+` does not exist. Valid aliases: other-coder.", "type": "NotFoundError", "param": "model", "code": 404}}`)},
		{"Ollama", pikoSaid("404 Not Found", `{"error": {"message": "model 'bed-coder' not found", "type": "not_found_error", "param": null, "code": null}}`)},
		{"llama.cpp router", pikoSaid("400 Bad Request", `{"error": {"code": 400, "message": "model 'bed-coder' not found", "type": "invalid_request_error"}}`)},
		{"LiteLLM", pikoSaid("400 Bad Request", `{"error": {"message": "/chat/completions: Invalid model name passed in model=bed-coder. Call `+"`/v1/models`"+` to view available models for your key.", "type": "invalid_request_error", "param": null, "code": "400", "provider_specific_fields": {"error": "x"}}}`)},
		{"OpenAI", pikoSaid("404 Not Found", `{"error": {"message": "The model `+"`bed-coder`"+` does not exist or you do not have access to it.", "type": "invalid_request_error", "param": null, "code": "model_not_found"}}`)},
		{"OpenAI as a 400", pikoSaid("400 Bad Request", `{"error": {"message": "The requested model is not available.", "code": "model_not_found"}}`)},
		{"a 404 that names no model but says one was not found", pikoSaid("404 Not Found", `{"error": "model not found"}`)},
	}
	for _, c := range gone {
		if !ModelGone(c.text, "bed-coder") {
			t.Errorf("%s: not told as the model not served: %s", c.name, c.text)
		}
	}
	kept := []struct{ name, text string }{
		{"vLLM, a wrong path", pikoSaid("404 Not Found", `{"detail":"Not Found"}`)},
		{"LiteLLM, a wrong path", pikoSaid("404 Not Found", `{"detail":"Not Found"}`)},
		{"Ollama, a wrong path", pikoSaid("404 Not Found", `404 page not found`)},
		{"llama.cpp, a wrong path", pikoSaid("404 Not Found", `{"error":{"message":"File Not Found","type":"not_found_error","code":404}}`)},
		{"llama.cpp, no model named", pikoSaid("400 Bad Request", `{"error": {"code": 400, "message": "model name is missing from the request", "type": "invalid_request_error"}}`)},
		{"a 400 naming the model for another reason", pikoSaid("400 Bad Request", `{"error": {"message": "bed-coder does not take tools", "code": "400"}}`)},
		{"a 400 saying another model was not found", pikoSaid("400 Bad Request", `{"error": {"message": "model 'bed-coder-2' not found", "code": 400}}`)},
		{"a 500 naming the model", pikoSaid("500 Internal Server Error", `{"error": {"message": "The model `+"`bed-coder`"+` does not exist."}}`)},
		{"no status", `stream error: {"error": {"message": "model 'bed-coder' not found"}}`},
		{"the endpoint not reached", "stream error: dial tcp 127.0.0.1:7790: connect: connection refused"},
		{"a key refused", pikoSaid("401 Unauthorized", `{"error": {"message": "Invalid key"}}`)},
	}
	for _, c := range kept {
		if ModelGone(c.text, "bed-coder") {
			t.Errorf("%s: told as the model not served: %s", c.name, c.text)
		}
	}
}

// piko's error for a reply whose endpoint answered 404 or 502 with a body
// it reads ({"error": {"message"}}, {"message"} or {"detail"}): the message
// with piko's advice after it, no status and no JSON (piko 0.9.0 in pw
// v8.3.0 to piko 0.17.0 in pw v8.6.0, agent.go). Recorded from the real pw
// v8.6.0 against vLLM's, Ollama's and OpenAI's answers.
func pikoRewrote(message string) string { return message + pikoAdvice }

// What pw v8.6.0 says for the servers that answer a model they do not
// serve with a body piko reads: told so where the words name the chat's
// own model and say it is not there; any other line stays as it is.
func TestModelGoneIsToldFromWhatPikoRewrote(t *testing.T) {
	gone := []struct{ name, text string }{
		{"vLLM since v0.10.1", pikoRewrote("The model `bed-coder` does not exist.")},
		{"Ollama", pikoRewrote("model 'bed-coder' not found")},
		{"OpenAI", pikoRewrote("The model `bed-coder` does not exist or you do not have access to it.")},
		{"Ollama before 0.4", pikoRewrote(`model "bed-coder" not found, try pulling it first`)},
		// A 400's message piko passes alone.
		{"llama.cpp router", "model 'bed-coder' not found"},
		{"LiteLLM", "/chat/completions: Invalid model name passed in model=bed-coder. Call `/v1/models` to view available models for your key."},
		{"a compaction on the model", "compaction failed: The model `bed-coder` does not exist."},
	}
	for _, c := range gone {
		if !ModelGone(c.text, "bed-coder") {
			t.Errorf("%s: not told as the model not served: %s", c.name, c.text)
		}
	}
	kept := []struct{ name, text string }{
		{"a wrong path", pikoRewrote("Not Found")},
		{"another model", pikoRewrote("model 'bed-coder-2' not found")},
		{"a longer name", pikoRewrote("The model `bed-coder.v2` does not exist.")},
		{"a model not named", pikoRewrote("model not found")},
		{"the model named for another reason", pikoRewrote("The model `bed-coder` is still loading")},
		{"a gateway that cannot reach the server", pikoRewrote("Connection error.")},
		{"a wrong key", "Inference server epa rejected its credential. Update its locally saved configuration on the session host with `pw piko inference-servers auth epa`, or update its configured environment variable or token file."},
		{"a full context", "This model's maximum context length is 4096 tokens. However, you requested 5000 tokens (4000 in the messages, 1000 in the completion). Please reduce the length of the messages or completion."},
		{"the endpoint not reached", "piko couldn't reach 127.0.0.1:7793. Check the network connection and try again."},
		{"a busy model", "The model bed-coder is overloaded; try again later."},
	}
	for _, c := range kept {
		if ModelGone(c.text, "bed-coder") {
			t.Errorf("%s: told as the model not served: %s", c.name, c.text)
		}
	}
	if ModelGone(pikoRewrote("The model `bed-coder` does not exist."), "") {
		t.Error("told for a reply of no endpoint's model")
	}
}

// The endpoint's answer under the reply's details is its own words, not
// piko's advice, which names a command this chat does not have.
func TestAsAnsweredDropsPikosAdvice(t *testing.T) {
	for in, want := range map[string]string{
		pikoRewrote("The model `bed-two` does not exist."): "The model `bed-two` does not exist.",
		pikoRewrote("model 'bed-two' not found"):           "model 'bed-two' not found",
		pikoSaid("404 Not Found", `{"object": "error"}`):   pikoSaid("404 Not Found", `{"object": "error"}`),
	} {
		if got := AsAnswered(in); got != want {
			t.Errorf("AsAnswered(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestModelGoneNamesTheModelAsAWordOfItsOwn(t *testing.T) {
	for _, c := range []struct {
		message string
		want    bool
	}{
		{"The model `bed-coder` does not exist.", true},
		{"model 'bed-coder' not found", true},
		{"Invalid model name passed in model=bed-coder. Call", true},
		{"bed-coder.", true},
		{"bed-coder-2 is not served", false},
		{"my-bed-coder is not served", false},
		{"bed-coder.v2 is not served", false},
	} {
		if got := names(c.message, "bed-coder"); got != c.want {
			t.Errorf("names(%q) = %v, want %v", c.message, got, c.want)
		}
	}
	if !names("model 'Qwen/Qwen3-8B' not found", "Qwen/Qwen3-8B") {
		t.Error("a model with a slash in its name is not named")
	}
}

func TestTheModelOfAnEndpointsModelID(t *testing.T) {
	if e, m := ModelName("inference-server/stand/bed-coder"); e != "stand" || m != "bed-coder" {
		t.Errorf("got %q %q", e, m)
	}
	if e, m := ModelName("inference-server/lab/Qwen/Qwen3-8B"); e != "lab" || m != "Qwen/Qwen3-8B" {
		t.Errorf("got %q %q", e, m)
	}
	for _, id := range []string{"stand/model-a", "inference-server/stand", "inference-server/stand/", ""} {
		if e, m := ModelName(id); e != "" || m != "" {
			t.Errorf("%q: got %q %q", id, e, m)
		}
	}
}

// The second line says where a fixed list is changed: the Studio's entry
// in Settings; an entry made in a terminal by piko's commands, with its
// own name and address, where its key is kept (never a key), the models
// that stay, and a --model for the new one.
func TestTheSecondLineOfAModelNotServed(t *testing.T) {
	const run = "Its model list is fixed in piko's entry. To change it, run pw piko inference-servers remove stand, then pw piko inference-servers add stand --url "
	const tail = " --model <model> (one --model for each model to add)."
	e := func(models ...string) Endpoint {
		return Endpoint{Name: "stand", URL: "http://h/v1", raw: "http://h/v1", Models: models}
	}
	if got := FixedLine(e(), "bed-coder"); got != "" {
		t.Errorf("an entry whose models are read from its endpoint has a line: %q", got)
	}
	ours := e("bed-coder")
	ours.Ours = true
	if got := FixedLine(ours, "bed-coder"); got != FixedOurs {
		t.Errorf("the Studio's entry: %q", got)
	}
	file := e("bed-coder", "big")
	file.keyFile = "/home/a b/key"
	if got, want := FixedLine(file, "bed-coder"), run+"http://h/v1 --api-key-file '/home/a b/key' --model big"+tail; got != want {
		t.Errorf("a key file, another model that stays:\n got %q\nwant %q", got, want)
	}
	env := e("bed-coder")
	env.keyEnv = "LAB_KEY"
	if got, want := FixedLine(env, "bed-coder"), run+"http://h/v1 --api-key-env LAB_KEY"+tail; got != want {
		t.Errorf("a key in a variable:\n got %q\nwant %q", got, want)
	}
	// A key piko keeps in the OS credential store (pw's --api-key): its
	// remove takes the key away and its add asks for it again.
	kept := e("bed-coder", "big", "small")
	kept.keychain = "inference-server-stand"
	if got, want := FixedLine(kept, "bed-coder"), run+"http://h/v1 --api-key --model big --model small"+tail+" piko asks for its key again as it adds it: have the key at hand before the remove."; got != want {
		t.Errorf("a key in the credential store:\n got %q\nwant %q", got, want)
	}
	if got, want := FixedLine(e("bed-coder"), "bed-coder"), run+"http://h/v1"+tail; got != want {
		t.Errorf("no key:\n got %q\nwant %q", got, want)
	}
	// The model not known: every model of the list stays.
	if got, want := FixedLine(e("bed-coder", "big"), ""), run+"http://h/v1 --model bed-coder --model big"+tail; got != want {
		t.Errorf("no model named:\n got %q\nwant %q", got, want)
	}
	withPassword := e("m")
	withPassword.raw = "http://user:secret@h/v1"
	if got := FixedLine(withPassword, "m"); got != FixedNotKnown {
		t.Errorf("an address with a password in it: %q", got)
	}
	if got := (&FixedList{Name: "stand"}).Line("m"); got != FixedNotKnown {
		t.Errorf("no add command: %q", got)
	}
}

// piko's list keeps a key saved with --api-key by its account in the OS
// credential store (keychainAccount, piko's internal/inference): read as
// such, so the line says --api-key.
func TestTheListReadsAKeyKeptInTheCredentialStore(t *testing.T) {
	dir := t.TempDir()
	m := &Module{Home: dir, Getenv: func(string) string { return "" }}
	os.MkdirAll(dir+"/.config/pw", 0o700)
	os.WriteFile(dir+"/.config/pw/inference-servers.json", []byte(`{"stand": {"url": "http://h/v1", "keychainAccount": "stand", "models": [{"id": "bed-coder"}]}}`), 0o600)
	list, err := m.Endpoints()
	if err != nil || len(list) != 1 {
		t.Fatalf("%v %v", list, err)
	}
	if f := fixedOf(list[0]); f == nil || !f.Asks || !strings.HasSuffix(f.Add, " --api-key") {
		t.Errorf("%+v", f)
	}
}

func TestNotesSayWhichListsWereRead(t *testing.T) {
	list := []Endpoint{
		{Name: "read", URL: "http://a/v1", raw: "http://a/v1"},
		{Name: "empty", URL: "http://b/v1", raw: "http://b/v1"},
		{Name: "failed", URL: "http://c/v1", raw: "http://c/v1"},
		{Name: "fixed", URL: "http://d/v1", raw: "http://d/v1", Models: []string{"m"}},
	}
	models := []EndpointModel{{ID: "inference-server/read/x", Model: "x", Endpoint: "read"}, {ID: "inference-server/fixed/m", Model: "m", Endpoint: "fixed"}}
	failed := []EndpointError{{Endpoint: "failed", Error: "did not list its models"}}
	got := map[string]EntryNote{}
	for _, n := range Notes(list, models, failed) {
		got[n.Endpoint] = n
	}
	if !got["read"].Read || got["empty"].Read || got["failed"].Read || got["fixed"].Read {
		t.Errorf("read: %+v", got)
	}
	if got["fixed"].Fixed == nil || got["read"].Fixed != nil {
		t.Errorf("fixed: %+v", got)
	}
}
