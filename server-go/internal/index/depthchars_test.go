package index

import (
	"path/filepath"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/embed"
	"github.com/parallelworks/activate-studio/server-go/internal/embedendpoint"
)

// The depth record names the endpoint model's input window: the one set in
// Settings, else the one a pass resolved or learned, else the default. A
// change of it is a change of what the passages were embedded with, so the
// sync runs the meaning phase.
func TestTheDepthRecordNamesTheEndpointWindow(t *testing.T) {
	dir := t.TempDir()
	st := embedendpoint.Of(dir)
	if _, err := st.Save("http://127.0.0.1:1/v1", "", []string{"m"}, 0); err != nil {
		t.Fatal(err)
	}
	s := Settings{Depth: DepthMeaningDocuments, MeaningSpeed: "standard", EmbedModel: "m"}
	r := DepthRecordOf(s, dir)
	if r.EmbedModel != "m" || r.EmbedEndpoint != "http://127.0.0.1:1/v1" {
		t.Fatalf("record = %+v, want the endpoint model", r)
	}
	if r.EmbedChars != embed.DefaultEndpointChars {
		t.Errorf("chars = %d, want the default %d", r.EmbedChars, embed.DefaultEndpointChars)
	}
	// A window a pass learned is the one the next sync names.
	if err := embed.WriteWindow(filepath.Join(dir, embed.WindowFile), "http://127.0.0.1:1/v1", "m", 700); err != nil {
		t.Fatal(err)
	}
	if r := DepthRecordOf(s, dir); r.EmbedChars != 700 {
		t.Errorf("chars = %d, want the learned 700", r.EmbedChars)
	}
	// The limit set in Settings is used when the server reports none.
	if _, err := st.Save("http://127.0.0.1:1/v1", "", []string{"m"}, 600); err != nil {
		t.Fatal(err)
	}
	if r := DepthRecordOf(s, dir); r.EmbedChars != 600 {
		t.Errorf("chars = %d, want the Settings 600", r.EmbedChars)
	}
	// A change of the window is a change of what the passages were embedded
	// with: the meaning phase runs again.
	was := DepthRecord{Depth: DepthMeaningDocuments, MeaningSpeed: "standard", EmbedModel: "m", EmbedEndpoint: "http://127.0.0.1:1/v1", EmbedChars: 700}
	now := was
	now.EmbedChars = 600
	ch := DepthChangeOf(was, now)
	if ch == nil || !ch.Meaning {
		t.Fatalf("change = %+v, want the meaning phase", ch)
	}
	if same := DepthChangeOf(was, was); same != nil {
		t.Errorf("an unchanged record gave %+v", same)
	}
}
