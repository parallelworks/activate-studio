package extract

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"syscall"
	"testing"
)

// The documents a pass could not read are counted and named, by path,
// with why in plain words: Office and OpenDocument files saved with a
// password (made by LibreOffice, in testdata/locked) and a PDF that needs
// one to open, a damaged file, and a document with no text.
func TestUnreadFilesSayWhy(t *testing.T) {
	kb, cache := t.TempDir(), t.TempDir()
	for _, f := range []string{"locked.docx", "locked.xlsx", "locked.odt", "locked.pdf"} {
		b, err := os.ReadFile(filepath.Join("testdata", "locked", f))
		if err != nil {
			t.Fatal(err)
		}
		put(t, filepath.Join(kb, "Finance", f), b)
	}
	put(t, filepath.Join(kb, "broken.docx"), []byte("PK\x03\x04 not really"))
	put(t, filepath.Join(kb, "empty.docx"), docx(t))
	put(t, filepath.Join(kb, "fine.docx"), docx(t, "Alpha"))
	s, err := newX(t, Options{Jobs: 2}).Run(context.Background(), PassOptions{KBRoot: kb, CacheRoot: cache})
	if err != nil {
		t.Fatal(err)
	}
	want := []Unread{
		{"Finance/locked.docx", ReasonPassword}, {"Finance/locked.odt", ReasonPassword},
		{"Finance/locked.pdf", ReasonPassword}, {"Finance/locked.xlsx", ReasonPassword},
		{"broken.docx", ReasonFormat}, {"empty.docx", ReasonNoText},
	}
	if s.UnreadCount != len(want) || fmt.Sprint(s.Unread) != fmt.Sprint(want) {
		t.Fatalf("%d %v", s.UnreadCount, s.Unread)
	}
	if s.Written != 1 {
		t.Fatalf("%+v", s)
	}
}

// Past UnreadMax, the rest are counted, not named.
func TestUnreadIsBounded(t *testing.T) {
	kb, cache := t.TempDir(), t.TempDir()
	for i := 0; i < UnreadMax+3; i++ {
		put(t, filepath.Join(kb, fmt.Sprintf("b%03d.docx", i)), []byte("PK\x03\x04 not really"))
	}
	s, err := newX(t, Options{Jobs: 4}).Run(context.Background(), PassOptions{KBRoot: kb, CacheRoot: cache})
	if err != nil {
		t.Fatal(err)
	}
	if s.UnreadCount != UnreadMax+3 || len(s.Unread) != UnreadMax || s.Unread[0].Path != "b000.docx" {
		t.Fatalf("%d %d %v", s.UnreadCount, len(s.Unread), s.Unread[:1])
	}
}

func TestReasonFor(t *testing.T) {
	plain := filepath.Join(t.TempDir(), "a.pdf")
	put(t, plain, []byte("%PDF-1.4"))
	for _, c := range []struct {
		err  error
		want string
	}{
		{fmt.Errorf("%w: input/output error", ErrDownload), ReasonDownload},
		{errors.New("downmark: conversion failed after 1 attempt(s):\n  pdf: pdf: encrypted document requires a password"), ReasonPassword},
		{fmt.Errorf("pdf: %w", context.DeadlineExceeded), ReasonTimeout},
		{errors.New("tika: timed out after 2m0s"), ReasonTimeout},
		{errTooLarge, ReasonTooLarge},
		{errNoText, ReasonNoText},
		{nil, ReasonNoText},
		{errors.New("downmark: conversion failed:\n  pdf: unsupported filter JBIG3"), ReasonFormat},
		{errors.New("converter: exit status 3\n  font table is broken"), "font table is broken"},
		// A file the share will not open for this account, or one another
		// program holds open there.
		{&fs.PathError{Op: "open", Path: "/Volumes/share/Budgets/q4.xlsx", Err: syscall.EACCES}, ReasonDenied},
		{errors.New("stage: open /Volumes/share/q4.xlsx: operation not permitted"), ReasonDenied},
	} {
		if got := ReasonFor(plain, c.err); got != c.want {
			t.Errorf("%v: %q, want %q", c.err, got, c.want)
		}
	}
}
