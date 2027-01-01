package main

import "testing"

// The page on Windows says where it is as it moves; the window holds it in
// memory, and a place the page could not give, or none, clears it.
func TestThePageSaysWhereItIs(t *testing.T) {
	a := &App{}
	b := &Bridge{app: a}
	if ok, err := b.KeepPlace("#chat=abc", "ada"); !ok || err != nil || a.pagePlace.Get() == nil || a.pagePlace.Get().Place != "#chat=abc" {
		t.Fatalf("held: %v %v %+v", ok, err, a.pagePlace.Get())
	}
	if ok, _ := b.KeepPlace("", ""); ok || a.pagePlace.Get() != nil {
		t.Fatalf("signed out: %v %+v", ok, a.pagePlace.Get())
	}
	b.KeepPlace("#chat=abc", "ada")
	if ok, _ := b.KeepPlace("javascript:alert(1)", "ada"); ok || a.pagePlace.Get() != nil {
		t.Fatalf("not a place: %v %+v", ok, a.pagePlace.Get())
	}
}
