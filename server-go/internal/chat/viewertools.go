package chat

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/conversations"
	"github.com/parallelworks/activate-studio/server-go/internal/kb"
	"github.com/parallelworks/activate-studio/server-go/internal/libapi"
	"github.com/parallelworks/activate-studio/server-go/internal/mainlib"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// apply_labels and show_in_viewer (tools.ts), and the pw CLI as tools.ts
// runs it.

func init() {
	goExecutors["apply_labels"] = (*Module).toolApplyLabels
	goExecutors["show_in_viewer"] = (*Module).toolShowInViewer
}

// errNotHere is a tool's answer where the part of the Studio it runs on is
// not registered in this server (a test's server, say).
var errNotHere error = &toolError{"the part of the Studio this tool runs on is not running in this server"}

func csvList(args map[string]any, k string) []string {
	out := []string{}
	for _, x := range strings.Split(argString(args, k), ",") {
		if x = jsTrim(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func (m *Module) toolApplyLabels(r *http.Request, args map[string]any, ctx ToolCtx) (*Outcome, error) {
	if kb.Default == nil {
		return nil, errNotHere
	}
	paths := csvList(args, "paths")
	add, remove := csvList(args, "add"), csvList(args, "remove")
	named := jsTrim(argString(args, "library"))
	want := named
	if want == "" && len(ctx.Library) > 0 {
		// The chat's one library, or the main one among all or several.
		scoped, err := defaultLibrary(ctx)
		if err != nil {
			return nil, err
		}
		want = scoped
	}
	if strings.ToLower(jsTrim(want)) == "all" {
		return nil, &toolError{errOneLibrary}
	}
	rels := make([]string, len(paths))
	for i, p := range paths {
		rels[i] = edgeSlashes.ReplaceAllString(p, "")
	}
	if id := strings.ToLower(jsTrim(want)); id == "" || id == kb.PrimaryID {
		// Labels in the main library are a change to it (mainLibraryWritable).
		if err := mainLibraryWritable(r); err != nil {
			return nil, err
		}
	}
	var lib kb.Library
	keys, updated, stored, label, known, err := kb.Default.ApplyLabelsIn(r.Context(), want, rels, add, remove)
	if !known && err == nil {
		// A library Libs does not hold: the viewer's own, on another system.
		l, err := m.namedLibrary(want, ctx)
		if err != nil {
			return nil, err
		}
		lib, label = libapi.ToKB(l), l.Label
		keys, updated, stored, err = kb.Default.ApplyLabelsInLibrary(r.Context(), lib, rels, add, remove)
	}
	if err != nil {
		return nil, &toolError{err.Error()}
	}
	if stored == "files" {
		mainlib.Changed(m.A.Log, r, "label", keys...)
	} else {
		if known {
			lib, _, _ = kb.Default.Libs.Get(want)
		}
		kb.Wrote(r, lib)
	}
	// Each path as the other tools name it: an added library's with the
	// library's name in front, however the call spelled the library (the
	// main library's labels are the ones on its files).
	shown := m.mainPlace(r).shown
	if stored != "files" && label != "" {
		shown = func(rel string) string { return label + "/" + rel }
	}
	lines := make([]string, len(keys))
	for i, k := range keys {
		lines[i] = shown(k) + ": [" + strings.Join(updated[k], ", ") + "]"
	}
	where := "on the files, and re-indexed"
	if stored != "files" {
		where = "kept by the Studio for " + label
	}
	return &Outcome{Result: "Labels updated (" + where + "):\n" + strings.Join(lines, "\n"), Summary: itoaInt(len(paths)) + " path" + plural(len(paths)) + " labeled"}, nil
}

var (
	dagNameUnsafe = regexp.MustCompile(`[^A-Za-z0-9_./-]`)
	suffixRe      = regexp.MustCompile(`(?i)\.[a-z0-9]+$`)
)

func (m *Module) toolShowInViewer(r *http.Request, args map[string]any, ctx ToolCtx) (*Outcome, error) {
	kind := "file"
	if args["kind"] == "workflow_dag" {
		kind = "workflow_dag"
	}
	target, missing := viewerTarget(args, kind)
	if missing != "" {
		return &Outcome{Result: missing, Summary: "error", Failed: true}, nil
	}
	// The library the file is in: named in the call (or at the front of the
	// path, read as a library by the wrapper in where.go), else the one of
	// the chat's that has it. Its addresses name it, so the picture, the
	// viewer and the link all open that library's file.
	var found viewerFound
	if kind == "file" {
		// Whether the path is in the shared library: the second line.
		if err := m.mainGate(r); err != nil {
			return nil, err
		}
	}
	if kind == "file" && m.Corpus != nil && m.Corpus.Reg != nil {
		target = edgeSlashes.ReplaceAllString(target, "")
		f, err := m.findForViewer(r, target, jsTrim(argString(args, "library")), ctx)
		if err != nil {
			return nil, err
		}
		if !f.ok {
			return &Outcome{Result: f.answer, Summary: f.summary, Failed: f.outside}, nil
		}
		found = f
	} else if kind == "file" {
		if fc, err := readFileContent(m, target); err != nil || fc == nil {
			if _, err := kb.ListDir(target, m.A.Cfg.KBRoot, false); err != nil {
				return &Outcome{Result: "Not found in the knowledge base: " + target, Summary: "not found"}, nil
			}
		}
	} else {
		target = dagNameUnsafe.ReplaceAllString(target, "")
		if _, err := m.pwToolCLI(r.Context(), []string{"workflows", "get", target}, 30*time.Second, deref(ctx.UserKey)); err != nil {
			return nil, err
		}
	}
	// Each address names a library other than the main one: &lib= in the
	// viewer's link and the 3D embed, &library= in the file routes.
	lib, apiLib, of := "", "", ""
	if found.ok {
		lib, apiLib = libraryQuery(found.lib, "lib"), libraryQuery(found.lib, "library")
		if lib != "" {
			of = ", from " + found.lib.Label
		}
	}
	href := "#open=" + kind + ":" + encodeURIComponent(target) + lib
	base := target[strings.LastIndex(target, "/")+1:]
	label := "Open the " + target + " DAG in the Library"
	if kind == "file" {
		label = openIn(base, "the Library")
		if lib != "" {
			// A copy in another library says which: the same path may be in
			// the main library too. Brackets would end the link's text.
			label = openIn(base, strings.NewReplacer("[", "", "]", "").Replace(found.lib.Label))
		}
	}
	suffix := strings.ToLower(suffixRe.FindString(target))
	link := "[" + label + "](" + href + ")"
	in := func(list ...string) bool { return kind == "file" && contains(list, suffix) }
	var o *Outcome
	switch {
	case kind == "workflow_dag":
		return &Outcome{Result: "Show the interactive DAG inline in your reply with this markdown, then the link:\n![" + target + " DAG](/?embed=dag&workflow=" + encodeURIComponent(target) + ")\n" + link, Summary: "diagram"}, nil
	case in(".stl", ".step", ".stp"):
		o = &Outcome{Result: "Show the interactive 3D model inline in your reply with this markdown, then the link:\n![" + base + "](/?embed=model&path=" + encodeURIComponent(target) + lib + ")\n" + link, Summary: "3D model" + of}
	case in(".png", ".jpg", ".jpeg", ".gif", ".webp", ".svg"):
		o = &Outcome{Result: "This is an image; show it inline in your reply with this markdown, then the link:\n![" + base + "](/api/kb/raw?path=" + encodeURIComponent(target) + apiLib + ")\n" + link, Summary: "image" + of}
	case in(".pdf", ".docx", ".pptx", ".xlsx", ".doc", ".ppt", ".xls", ".odt", ".odp", ".ods"):
		o = &Outcome{Result: "This document renders as page images; you can show its first page inline with this markdown, then the link:\n![" + base + " page 1](/api/kb/pdf-page?path=" + encodeURIComponent(target) + "&page=1" + apiLib + ")\n" + link, Summary: "page 1" + of}
	default:
		o, _ = m.showInViewerRest(kind, target, label, href)
		o.Summary += of
	}
	if found.ok && lib != "" {
		// The chat worked with this file, in this library (where.go notes it).
		o.Files = []conversations.File{fileIn(target, found.lib.ID)}
	}
	return o, nil
}

/* ---- the pw CLI for tools ---- */

const noCLIMessage = "The Studio cannot find the pw CLI, so platform actions (workflows, clusters, status) cannot run from here. " +
	"Install it, or choose where it is under Settings, Accounts, pw CLI; in a container, bind the CLI and its credentials in, or set PW_CLI to its path."

var (
	upgradeNoise = regexp.MustCompile(`(?i)new version of the PW CLI|pw upgrade`)
	refusedHead  = regexp.MustCompile(`"status":\s*40[13]\b`)
	refusedTitle = regexp.MustCompile(`"title":\s*"(Unauthorized|Forbidden)"`)
	refusedErr   = regexp.MustCompile(`\b(401|Unauthorized)\b`)
	missingCred  = regexp.MustCompile(`(?i)no context configured|could not extract platform host|invalid credential format`)
)

func cliNoise(stderr string) string {
	var kept []string
	for _, l := range strings.Split(stderr, "\n") {
		if !upgradeNoise.MatchString(l) {
			kept = append(kept, l)
		}
	}
	return jsTrim(strings.Join(kept, "\n"))
}

// cliAuthFailure is the CLI's answer when its credential was refused or missing.
func cliAuthFailure(stdout, stderr string, personal bool) string {
	head := []rune(jsTrim(stdout))
	if len(head) > 300 {
		head = head[:300]
	}
	h := string(head)
	refused := (strings.HasPrefix(h, "{") && refusedHead.MatchString(h) && refusedTitle.MatchString(h)) || refusedErr.MatchString(stderr)
	missing := missingCred.MatchString(stderr + "\n" + h)
	if !refused && !missing {
		return ""
	}
	if personal {
		return "The platform refused the user's own key for this command (unauthorized). It may have expired or been revoked; ask the user to add a current ACTIVATE API key under Settings, Accounts. This is a credential problem, not a problem with the command or its inputs."
	}
	state := "missing"
	if refused {
		state = "refused by the platform"
	}
	return "No usable platform credential for this command: the user has no personal ACTIVATE key in this Studio, and the deployment's own credential was " + state + ". Ask the user to add their ACTIVATE API key under Settings, Accounts. This is a credential problem, not a problem with the command or its inputs."
}

// jsonFromCli is the first JSON value in the CLI's output.
func jsonFromCli(text string) (any, bool) {
	i := strings.IndexAny(text, "{[")
	if i < 0 {
		return nil, false
	}
	var v any
	if json.NewDecoder(strings.NewReader(text[i:])).Decode(&v) != nil {
		return nil, false
	}
	return v, true
}

// problemMessage is the platform's problem document the CLI printed for a
// refused request.
func problemMessage(stdout string) string {
	if !strings.Contains(stdout, "{") {
		return ""
	}
	v, ok := jsonFromCli(stdout)
	doc, isObj := v.(map[string]any)
	if !ok || !isObj {
		return ""
	}
	status, isNum := doc["status"].(float64)
	if !isNum || status < 400 {
		return ""
	}
	first := reqbody.JSString(doc["detail"])
	if !reqbody.Truthy(doc["detail"]) {
		first = reqbody.JSString(doc["title"])
		if !reqbody.Truthy(doc["title"]) {
			first = "status " + reqbody.Number(status)
		}
	}
	parts := []string{first}
	if errs, ok := doc["errors"].([]any); ok {
		for _, x := range errs[:min(len(errs), 8)] {
			e, _ := x.(map[string]any)
			at := strings.ReplaceAll(regexp.MustCompile(`^#/?`).ReplaceAllString(stringField(e, "pointer"), ""), "/", ".")
			if at == "" {
				at = "input"
			}
			d := "invalid"
			if v, ok := e["detail"]; ok && v != nil {
				d = reqbody.JSString(v)
			} else if v, ok := e["code"]; ok && v != nil {
				d = reqbody.JSString(v)
			}
			parts = append(parts, at+": "+d)
		}
	}
	return "The platform refused the request (" + reqbody.Number(status) + "): " + strings.Join(parts, "; ")
}

func stringField(o map[string]any, k string) string {
	if o == nil || o[k] == nil {
		return ""
	}
	return reqbody.JSString(o[k])
}

// pwToolCLI is tools.ts's pwCli: the CLI with the caller's own key when
// they added one, its failures said as what they are.
func (m *Module) pwToolCLI(ctx context.Context, args []string, timeout time.Duration, userKey string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, m.Plat.CLI(), args...)
	var set map[string]string
	if userKey != "" {
		set = map[string]string{"PW_API_KEY": userKey}
	}
	cmd.Env = m.Plat.EnvironAsDeployment(set)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &limitBuf{&stdout, customMaxBuffer}, &limitBuf{&stderr, customMaxBuffer}
	err := cmd.Run()
	if err != nil && (errors.Is(err, exec.ErrNotFound) || errors.Is(err, os.ErrNotExist)) {
		return "", &toolError{noCLIMessage}
	}
	if denied := cliAuthFailure(stdout.String(), stderr.String(), userKey != ""); denied != "" {
		return "", &toolError{denied}
	}
	if err != nil {
		if p := problemMessage(stdout.String()); p != "" {
			return "", &toolError{p}
		}
		if n := cliNoise(stderr.String()); n != "" {
			return "", &toolError{n}
		}
		return "", &toolError{"Command failed: " + m.Plat.CLI() + " " + strings.Join(args, " ") + "\n"}
	}
	return stdout.String(), nil
}

func (m *Module) showInViewerRest(kind, target, label, href string) (*Outcome, error) {
	opens := "the Library viewer renders the workflow DAG"
	if kind == "file" {
		opens = "the Library viewer opens the file and reveals it in its directory"
	}
	return &Outcome{Result: "Link ready. Include this markdown link verbatim in your reply so the user can open it (" + opens + "): [" + label + "](" + href + ")", Summary: "link only"}, nil
}

// viewerTarget is what show_in_viewer opens: its target, or for a file,
// the path given in its place (path, or paths of one file), as a model
// may name it. missing says which argument is wanted where none is given,
// or that a call opens one file.
func viewerTarget(args map[string]any, kind string) (target, missing string) {
	if t := jsTrim(argString(args, "target")); t != "" {
		return t, ""
	}
	if kind != "file" {
		return "", "show_in_viewer needs target: the workflow's name. Nothing was shown."
	}
	if p := jsTrim(argString(args, "path")); p != "" {
		return p, ""
	}
	switch paths := pathArgs(args["paths"]); len(paths) {
	case 0:
	case 1:
		return paths[0], ""
	default:
		return "", "show_in_viewer opens one file a call: call it once for each of " + strings.Join(paths, ", ") + ", with the file's path as target. Nothing was shown."
	}
	return "", "show_in_viewer needs target: the file's path in the library, such as notes/a.md. Nothing was shown."
}
