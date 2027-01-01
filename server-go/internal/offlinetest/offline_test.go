package offlinetest

import (
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestMain(m *testing.M) { Main(m) }

// A request to another machine is refused and seen, by address and by
// name, and so is a lookup through a resolver of the test's own; one to
// this machine goes through.
func TestARequestToAnotherMachineIsStoppedAndSeen(t *testing.T) {
	defer Forget()
	local := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.Write([]byte("here")) }))
	defer local.Close()
	if r, err := http.Get(local.URL); err != nil || r.StatusCode != 200 {
		t.Fatalf("this machine: %v %v", r, err)
	}
	if len(Seen()) != 0 {
		t.Fatalf("seen %v for this machine", Seen())
	}
	for _, u := range []string{"http://192.0.2.1/x", "https://activate.example.invalid/x"} {
		if _, err := http.Get(u); err == nil {
			t.Errorf("%s answered", u)
		}
	}
	if _, err := net.LookupHost("example.invalid"); err == nil {
		t.Errorf("a name was looked up")
	}
	s := Seen()
	if s["192.0.2.1:80"] == 0 || s["a name lookup of example.invalid"] == 0 {
		t.Errorf("seen %v", s)
	}
}
