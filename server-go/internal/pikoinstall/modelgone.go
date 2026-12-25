package pikoinstall

import (
	"encoding/json"
	"regexp"
	"strconv"
	"strings"
)

// A reply on an endpoint's model that failed because the endpoint does not
// serve that model (taken off its list, renamed): the chat says so first,
// with the endpoint's answer under it as it came. The page tells it the
// same way (web/src/pwcode/modelGone.ts), from the same answers.

// statusIn is the HTTP status piko's error names: "API error 404 Not
// Found: {...}", as pw v8.6.0 says it, or a status written out.
var statusIn = regexp.MustCompile(`(?i)\b(?:API error|status(?: code)?|HTTP)[ :=]*([1-5]\d\d)\b`)

// notFound is a message that says a model was not found, in the words the
// servers piko is used with give it (ModelGone's test has each).
var notFound = regexp.MustCompile("(?i)\\bmodel\\b.*?\\b(?:not found|does not exist|doesn't exist|not exist)\\b|\\bmodel[_ ]not[_ ]found\\b|\\binvalid model name\\b|\\bunknown model\\b|\\bno such model\\b")

// answerOf is the status and the message and code of the body piko's error
// carries, the endpoint's JSON as it answered: {"message", "code"} (vLLM),
// {"error": {"message", "code"}} (OpenAI, Ollama, llama.cpp's server,
// LiteLLM), {"error": "..."} or {"detail": "..."}.
func answerOf(text string) (status int, message, code string) {
	if m := statusIn.FindStringSubmatch(text); m != nil {
		status, _ = strconv.Atoi(m[1])
	}
	i := strings.IndexByte(text, '{')
	if i < 0 {
		return status, "", ""
	}
	var body map[string]any
	if err := json.NewDecoder(strings.NewReader(text[i:])).Decode(&body); err != nil {
		return status, "", ""
	}
	message, code = str(body["message"]), str(body["code"])
	switch e := body["error"].(type) {
	case map[string]any:
		message, code = firstOf(str(e["message"]), message), firstOf(str(e["code"]), code)
	case string:
		message = firstOf(message, e)
	}
	message = firstOf(message, str(body["detail"]))
	return status, message, code
}

func str(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	}
	return ""
}

func firstOf(s ...string) string {
	for _, x := range s {
		if x != "" {
			return x
		}
	}
	return ""
}

// ModelName is the model of an endpoint's model id
// (inference-server/<entry>/<model>), "" for one of no endpoint.
func ModelName(id string) (entry, model string) {
	rest, ok := strings.CutPrefix(id, "inference-server/")
	if !ok {
		return "", ""
	}
	entry, model, ok = strings.Cut(rest, "/")
	if !ok || entry == "" || model == "" {
		return "", ""
	}
	return entry, model
}

// ModelGone is whether text, piko's error for a reply on model (the
// model's name on its endpoint), is the endpoint saying it does not serve
// that model. A 404 whose message names the model or says a model was not
// found: vLLM's "The model `x` does not exist.", Ollama's "model 'x' not
// found", OpenAI's code model_not_found. A 400 with code model_not_found,
// or whose message both names the model and says it was not found:
// llama.cpp's server in router mode ("model 'x' not found") and LiteLLM's
// proxy ("Invalid model name passed in model=x") answer 400 with code 400.
// A 404 for anything else (a wrong path in the address: {"detail": "Not
// Found"}, llama.cpp's "File Not Found") is not.
func ModelGone(text, model string) bool {
	status, message, code := answerOf(text)
	if message == "" {
		return false
	}
	switch status {
	case 404:
		return code == "model_not_found" || names(message, model) || notFound.MatchString(message)
	case 400:
		return code == "model_not_found" || names(message, model) && notFound.MatchString(message)
	}
	return false
}

// names is whether message names model as a word of its own: not inside
// a longer name.
func names(message, model string) bool {
	if model == "" {
		return false
	}
	part := func(b byte) bool {
		return b >= 'a' && b <= 'z' || b >= 'A' && b <= 'Z' || b >= '0' && b <= '9' || strings.IndexByte("-_./:", b) >= 0
	}
	for from := 0; ; {
		i := strings.Index(message[from:], model)
		if i < 0 {
			return false
		}
		i += from
		end := i + len(model)
		before := i == 0 || !part(message[i-1])
		// A sentence's full stop after the name ends it.
		after := end == len(message) || !part(message[end]) || (message[end] == '.' && (end+1 == len(message) || message[end+1] == ' '))
		if before && after {
			return true
		}
		from = i + 1
	}
}

// ModelGoneSaid is what a chat says first for a reply on model of entry
// that the endpoint does not serve.
func ModelGoneSaid(model, entry string) string {
	return model + " is no longer served by " + entry + ". Pick another model under the message box, then send your message again."
}

// FixedNotKnown is the second line for an entry with a fixed list of
// models where the Studio cannot tell who made it.
const FixedNotKnown = "Its model list is fixed; change it where the endpoint was added."

// FixedOurs is the second line for the Studio's own entry, whose list of
// models is its endpoint's Model names in Settings: the Studio gives piko
// the new list as it is saved.
const FixedOurs = "Its model list is fixed by Model names under Settings, Accounts, OpenAI-compatible endpoint, Advanced: change it there, and piko is given the new list."

// FixedLine is the second line of a chat whose model the endpoint of entry
// e does not serve, "" where e's models are read from its endpoint (Refresh
// models finds the new ones): where its list is fixed, the Studio's place
// for it, or for an entry made in a terminal piko's commands to make it
// again with e's own name and address and where its key is kept, never
// the key.
func FixedLine(e Endpoint) string {
	if len(e.Models) == 0 {
		return ""
	}
	if e.Ours {
		return FixedOurs
	}
	if e.raw != e.URL || e.URL == "" {
		// A name and password in its address, which the line does not show.
		return FixedNotKnown
	}
	key := ""
	switch {
	case e.keyFile != "":
		key = " --api-key-file " + quoted(e.keyFile)
	case e.keyEnv != "":
		key = " --api-key-env " + quoted(e.keyEnv)
	}
	return "Its model list is fixed in piko's entry. To change it, run pw piko inference-servers remove " + quoted(e.Name) +
		", then pw piko inference-servers add " + quoted(e.Name) + " --url " + quoted(e.URL) + key + " --model <model>"
}

// quoted is s as a shell word.
func quoted(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./:=@%+,") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// EntryNote is what the page needs of an entry of piko's list beside its
// models: read, its models were read from its endpoint just now and it
// listed some, so a model of it missing from them is not served; fixed,
// the second line of a reply on a model it does not serve (FixedLine).
type EntryNote struct {
	Endpoint string `json:"endpoint"`
	Read     bool   `json:"read,omitempty"`
	Fixed    string `json:"fixed,omitempty"`
}

// Notes is an EntryNote for each entry of list, from the models and the
// failures piko's list gave (Models).
func Notes(list []Endpoint, models []EndpointModel, failed []EndpointError) []EntryNote {
	listed, bad := map[string]bool{}, map[string]bool{}
	for _, md := range models {
		listed[md.Endpoint] = true
	}
	for _, f := range failed {
		bad[f.Endpoint] = true
	}
	out := make([]EntryNote, 0, len(list))
	for _, e := range list {
		out = append(out, EntryNote{Endpoint: e.Name, Read: len(e.Models) == 0 && listed[e.Name] && !bad[e.Name], Fixed: FixedLine(e)})
	}
	return out
}
