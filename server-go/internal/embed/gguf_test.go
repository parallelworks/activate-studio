package embed

import (
	"encoding/hex"
	"math"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// ggufSample is text of the kinds a library holds: prose, a heading,
// code, numbers, a long passage.
var ggufSample = []string{
	"Quarterly budget report for the platform team.",
	"# Installation\n\nRun the installer and sign in.",
	"def budget():\n    return 42",
	"Wind tunnel runs with the narwhal rig at 3.5 m/s, 12 runs per day.",
	"The cluster scheduler places each job on the nodes with the GPUs it asks for, and the job's output is written to the shared file system.",
	"café menus and naïve tests",
	"alpha results: the marmoset trials",
	"Meeting notes: onboard new users, review the deployment process.",
	strings.Repeat("A long passage about storage tiers, metadata indexes and how search reads them. ", 8),
	"error: no such table: words",
}

// TestOnnxMatchesGGUF compares the Studio's ONNX vectors with those of the
// GGUF MiniLM model through sqlite-lembed, as GUFI's tools make them:
// a GUFI external database holds both kinds under one model name, so
// they must agree (cosine of at least 0.99). EMBED_MODEL_DIR is the ONNX
// model's folder, STUDIO_TEST_GGUF the GGUF file, and STUDIO_LEMBED_SQLITE3
// a gufi_sqlite3 with sqlite-lembed.
func TestOnnxMatchesGGUF(t *testing.T) {
	dir, gguf, bin := os.Getenv("EMBED_MODEL_DIR"), os.Getenv("STUDIO_TEST_GGUF"), os.Getenv("STUDIO_LEMBED_SQLITE3")
	if dir == "" || gguf == "" || bin == "" {
		t.Skip("EMBED_MODEL_DIR, STUDIO_TEST_GGUF and STUDIO_LEMBED_SQLITE3 not set")
	}
	e, err := New(dir, Options{Threads: 1})
	if err != nil {
		t.Fatal(err)
	}
	defer e.Close()
	got, err := e.Embed(ggufSample)
	if err != nil {
		t.Fatal(err)
	}
	sql := "INSERT INTO temp.lembed_models (name, model) SELECT 'm', lembed_model_from_file('" + strings.ReplaceAll(gguf, "'", "''") + "');\n"
	for _, s := range ggufSample {
		sql += "SELECT hex(lembed('m', '" + strings.ReplaceAll(s, "'", "''") + "'));\n"
	}
	out, err := exec.Command(bin, ":memory:", sql).Output()
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Fields(string(out))
	if len(lines) != len(ggufSample) {
		t.Fatalf("%d GGUF vectors for %d texts", len(lines), len(ggufSample))
	}
	worst := 1.0
	for i, h := range lines {
		b, err := hex.DecodeString(h)
		if err != nil {
			t.Fatal(err)
		}
		g, o := Floats(b), Floats(got[i])
		if len(g) != len(o) {
			t.Fatalf("dims %d and %d", len(g), len(o))
		}
		var dot, ng, no float64
		for k := range g {
			dot += float64(g[k]) * float64(o[k])
			ng += float64(g[k]) * float64(g[k])
			no += float64(o[k]) * float64(o[k])
		}
		cos := dot / math.Sqrt(ng*no)
		worst = min(worst, cos)
		t.Logf("%.5f  %.40q", cos, ggufSample[i])
	}
	t.Logf("worst cosine %.5f over %d texts", worst, len(ggufSample))
	if worst < 0.99 {
		t.Errorf("worst cosine %.5f, under 0.99", worst)
	}
}
