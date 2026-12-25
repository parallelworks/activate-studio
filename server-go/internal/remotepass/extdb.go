package remotepass

import (
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/extdb"
	"github.com/parallelworks/activate-studio/server-go/internal/extract"
	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

// ExtdbMain is `studio-remote extdb`: an index tree there written in GUFI's
// common external database schema from the Studio's own tables in it
// (extdb.ConvertTree), with no file read again.
//
//	--index TREE --dir DIR [--source DIR] [--fsid ID] --gufi-bin DIR [--vectors]
//	[--report FILE] [--manifest FILE]
//
// DIR is the library's folder there (its record, artifact and spread
// tree). The report is what the conversion did, as JSON; --manifest puts it
// in a build's .studio-index.json as "extdb" too. It returns 0 when the
// tree is in GUFI's format, 1 when it kept the Studio's own tables (the
// last line of stderr says why, in one line), 2 for a bad command line.
func ExtdbMain(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("extdb", flag.ContinueOnError)
	fs.SetOutput(stderr)
	tree := fs.String("index", "", "the GUFI index tree")
	dir := fs.String("dir", "", "the library's folder: its record, artifact and spread tree")
	source := fs.String("source", "", "the folder the index is of, whose file system names the records")
	fsid := fs.String("fsid", "", "the records' extra_info where the folder has no record yet")
	bin := fs.String("gufi-bin", "", "the folder of gufi_query and gufi_sqlite3")
	vectors := fs.Bool("vectors", false, "move the index's vectors into ext_vectors too")
	embedModel := fs.String("embed-model", "", "the library's embedding endpoint model (empty for the Studio's own)")
	endpoint := fs.String("embed-endpoint", os.Getenv("STUDIO_EMBED_ENDPOINT"), "the OpenAI-compatible embeddings endpoint (STUDIO_EMBED_ENDPOINT)")
	apiKey := fs.String("embed-api-key", os.Getenv("STUDIO_EMBED_API_KEY"), "the endpoint's key (STUDIO_EMBED_API_KEY)")
	models := fs.String("embed-models", os.Getenv("STUDIO_EMBED_MODELS"), "the models the endpoint serves (STUDIO_EMBED_MODELS)")
	embedChars := fs.Int("embed-chars", 0, "the model's input limit in characters, as set in Settings (0 is unset); the limit its server reports wins over it")
	embedWindow := fs.String("embed-window", os.Getenv("STUDIO_EMBED_WINDOW"), "the file the model's input window is kept in (STUDIO_EMBED_WINDOW), so the next conversion starts there")
	report := fs.String("report", "", "write what was done to this JSON file")
	manifest := fs.String("manifest", "", "a build's .studio-index.json to note it in")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	if *tree == "" || *dir == "" || *bin == "" || fs.NArg() > 0 {
		fmt.Fprintln(stderr, "usage: studio-remote extdb --index TREE --dir DIR --gufi-bin DIR [--source DIR] [--fsid ID] [--vectors] [--embed-model NAME] [--report FILE] [--manifest FILE]")
		return 2
	}
	// A library whose embedding model is the endpoint's needs the endpoint
	// here: without it its vectors would silently be the Studio's model's,
	// which the query's endpoint vector never matches. Without --vectors no
	// vectors are written, so the model is not the conversion's.
	model := ""
	if *vectors {
		model = strings.TrimSpace(*embedModel)
	}
	client, err := endpointClient(model, *endpoint, *apiKey, *models)
	if err != nil {
		fmt.Fprintln(stderr, "extdb: "+err.Error())
		return 1
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	chars := *embedChars
	if client != nil {
		learned := embed.ReadWindow(*embedWindow, client.BaseURL, client.Model)
		win, why := embed.ResolveEndpointWindow(ctx, client, chars, learned)
		chars = win.Cap
		if *vectors {
			fmt.Fprintf(stdout, "extdb: %s reads at most %d characters (%s)\n", client.Model, win.Cap, why)
		}
	}
	rep, err := extdb.ConvertTree(ctx, *tree, extdb.ConvertOptions{Dir: *dir, Source: *source, Fsid: *fsid, GufiBin: *bin, Vectors: *vectors,
		Endpoint: client, EmbedModel: model, EmbedChars: chars, WindowFile: *embedWindow, Route: RouteOf})
	b, _ := json.MarshalIndent(rep, "", "  ")
	if *report != "" {
		if werr := os.WriteFile(*report, append(b, '\n'), 0o600); werr != nil && err == nil {
			fmt.Fprintf(stderr, "extdb: %v\n", werr)
		}
	}
	if *manifest != "" {
		if merr := noteInManifest(*manifest, b); merr != nil {
			fmt.Fprintf(stderr, "extdb: %s: %v\n", *manifest, merr)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, rep.Why)
		return 1
	}
	fmt.Fprintf(stdout, "written in GUFI's format: %d files in %d shards, %d with vectors\n", rep.Files, rep.Shards, rep.Vectors)
	for _, k := range rep.Kept {
		fmt.Fprintf(stdout, "text kept in the index's own tables: %s: %s\n", k.Path, k.Why)
	}
	if rep.Left > len(rep.Kept) {
		fmt.Fprintf(stdout, "text kept in the index's own tables: and %d more files\n", rep.Left-len(rep.Kept))
	}
	if rep.Note != "" {
		fmt.Fprintf(stdout, "extdb: %s\n", rep.Note)
	}
	if rep.Error != "" {
		fmt.Fprintln(stderr, rep.Error)
	}
	return 0
}

// noteInManifest sets a manifest's "extdb" to the report, keeping its
// other keys in their order and one to a line.
func noteInManifest(file string, report []byte) error {
	raw, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	v, err := jsonv.Decode(raw)
	if err != nil {
		return err
	}
	m := jsonv.Obj(v)
	if m == nil {
		return fmt.Errorf("not an object")
	}
	r, err := jsonv.Decode(report)
	if err != nil {
		return err
	}
	m.Set("extdb", r)
	out, err := jsonv.Marshal(m)
	if err != nil {
		return err
	}
	var ind bytes.Buffer
	if err := json.Indent(&ind, out, "", "  "); err != nil {
		return err
	}
	ind.WriteByte('\n')
	tmp := file + ".tmp"
	if err := os.WriteFile(tmp, ind.Bytes(), 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, file)
}

// endpointClient is the embeddings endpoint a library's model is served
// by, or nil for the Studio's own model. A model with no endpoint, or one
// the endpoint does not serve, is an error: the conversion would otherwise
// write the Studio's model's vectors under the endpoint model's name.
func endpointClient(model, endpoint, apiKey, models string) (*embed.OpenAI, error) {
	model = strings.TrimSpace(model)
	if model == "" {
		return nil, nil
	}
	endpoint = strings.TrimRight(strings.TrimSpace(endpoint), "/")
	if endpoint == "" {
		return nil, fmt.Errorf("%s is the library's embedding model, but no embeddings endpoint is configured (STUDIO_EMBED_ENDPOINT)", model)
	}
	if u, err := url.Parse(endpoint); err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("%q is not an embeddings endpoint URL (STUDIO_EMBED_ENDPOINT)", endpoint)
	}
	listed := strings.Split(models, ",")
	any := false
	for _, m := range listed {
		if m = strings.TrimSpace(m); m != "" {
			any = true
			if m == model {
				return &embed.OpenAI{BaseURL: endpoint, APIKey: apiKey, Model: model}, nil
			}
		}
	}
	if any {
		return nil, fmt.Errorf("%s is the library's embedding model, but the endpoint does not serve it (STUDIO_EMBED_MODELS: %s)", model, strings.TrimSpace(models))
	}
	return &embed.OpenAI{BaseURL: endpoint, APIKey: apiKey, Model: model}, nil
}

// RouteOf is a file's asset_route by its kind, as the Studio gives it to
// a library converted here.
func RouteOf(name string) string {
	suf := strings.ToLower(filepath.Ext(name))
	switch {
	case extract.TextSuffixes[suf]:
		return "text"
	case extract.ImageSuffixes[suf]:
		return "image"
	}
	return "document"
}
