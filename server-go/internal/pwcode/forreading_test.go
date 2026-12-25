package pwcode

import "testing"

// A read after piko's daemon ended starts none: on another machine the
// client for reading asks only one that runs; this host's starts none.
func TestForReadingStartsNoDaemonOnAnotherMachine(t *testing.T) {
	s := &Service{}
	r, ok := ForReading(s.Remote("box", "k")).(*remoteClient)
	if !ok || !r.read || r.resource != "box" || r.key != "k" {
		t.Fatalf("%+v", r)
	}
	l := &localClient{s: s}
	if ForReading(l) != Client(l) {
		t.Fatal("a local client changed")
	}
}
