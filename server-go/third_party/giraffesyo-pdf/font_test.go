package pdf

import (
	"bytes"
	"fmt"
	"testing"

	"github.com/giraffesyo/pdf/internal/object"
	"github.com/giraffesyo/pdf/pdftest"
)

// TestLoadFontSharedAcrossStreams: one font object referenced from several
// content streams — every page of a typical document — must be decoded
// once. Fonts given as direct dictionaries have no identity to share.
func TestLoadFontSharedAcrossStreams(t *testing.T) {
	direct := "<< /Type /Font /Subtype /Type1 /BaseFont /Helvetica >>"
	doc := pdftest.Build(1,
		pdftest.Catalog(2),
		pdftest.Pages(3, 4),
		pdftest.Page(2, 5, "<< /Font << /F1 6 0 R /D "+direct+" >> >>"),
		pdftest.Page(2, 5, "<< /Font << /F2 6 0 R /D "+direct+" >> >>"),
		pdftest.Stream("", "BT /F1 12 Tf (x) Tj ET"),
		pdftest.Helvetica(),
	)
	r, err := object.NewReader(bytes.NewReader(doc), int64(len(doc)))
	if err != nil {
		t.Fatal(err)
	}
	res1 := object.Inherited(r.Page(1), "Resources")
	res2 := object.Inherited(r.Page(2), "Resources")
	shared := newFontCache()
	names1 := map[string]*fontInfo{}
	names2 := map[string]*fontInfo{}

	f1 := loadFont(names1, shared, res1, "F1", nil, 0)
	f2 := loadFont(names2, shared, res2, "F2", nil, 0)
	if f1 == nil || f1 != f2 {
		t.Errorf("indirect font decoded per stream: page1=%p page2=%p, want one shared fontInfo", f1, f2)
	}
	if got := loadFont(names1, shared, res1, "F1", nil, 0); got != f1 {
		t.Errorf("repeat lookup in the same stream = %p, want cached %p", got, f1)
	}
	if len(shared.m) != 1 {
		t.Errorf("shared cache has %d entries, want 1 (only the indirect font)", len(shared.m))
	}

	d1 := loadFont(names1, shared, res1, "D", nil, 0)
	d2 := loadFont(names2, shared, res2, "D", nil, 0)
	if d1 == nil || d2 == nil || d1 == d2 {
		t.Errorf("direct-dictionary fonts: page1=%p page2=%p, want separate per-stream entries", d1, d2)
	}
	if len(shared.m) != 1 {
		t.Errorf("direct-dictionary font entered the shared cache (%d entries)", len(shared.m))
	}

	// A nil shared cache must degrade to per-stream caching, not panic.
	if got := loadFont(map[string]*fontInfo{}, nil, res1, "F1", nil, 0); got == nil {
		t.Error("loadFont with nil shared cache returned nil font")
	}
}

// TestSharedFontProgramParsedOffItsBuildersReader: a font every page uses
// is decoded by whichever worker meets it first, but its program is parsed
// later by whichever worker first needs it, while the first worker goes on
// reading objects through its own Reader. That parse must not go through
// the first worker's Reader. Run with -race; without it the two map
// writers end the process now and then ("concurrent map writes").
func TestSharedFontProgramParsedOffItsBuildersReader(t *testing.T) {
	const others = 256
	objs := []string{
		pdftest.Catalog(2),
		pdftest.Pages(3),
		pdftest.Page(2, 4, "<< /Font << /F1 5 0 R >> >>"),
		pdftest.Stream("", "BT /F1 12 Tf (\001) Tj ET"),
		"<< /Type /Font /Subtype /Type1 /BaseFont /Custom /FontDescriptor 6 0 R >>",
		"<< /Type /FontDescriptor /FontName /Custom /Flags 32 /FontFile 7 0 R >>",
		pdftest.Stream("", "/Encoding 256 array\ndup 1 /A put\nreadonly def"),
	}
	first := len(objs) + 1
	for i := range others {
		objs = append(objs, fmt.Sprintf("<< /N %d >>", i))
	}
	doc := pdftest.Build(1, objs...)
	r, err := object.NewReader(bytes.NewReader(doc), int64(len(doc)))
	if err != nil {
		t.Fatal(err)
	}
	f := loadFont(map[string]*fontInfo{}, newFontCache(), object.Inherited(r.Page(1), "Resources"), "F1", nil, 1<<20)
	if f == nil {
		t.Fatal("font F1 not loaded")
	}
	done := make(chan string)
	go func() { done <- f.embeddedText(1) }()
	for n := first; n < first+others; n++ {
		if got, _ := r.Object(n).Key("N").Int64(); got != int64(n-first) {
			t.Fatalf("object %d /N = %d, want %d", n, got, n-first)
		}
	}
	if got := <-done; got != "A" {
		t.Errorf("embedded program's code 1 = %q, want %q", got, "A")
	}
}
