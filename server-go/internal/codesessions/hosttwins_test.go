package codesessions

import (
	"encoding/json"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/jsonv"
)

func TestSameHostTakesShortAndFullNames(t *testing.T) {
	for _, c := range []struct {
		a, b string
		same bool
	}{
		{"login-4.example.org", "login-4.example.org", true},
		{"Login-4.Example.org.", "login-4.example.org", true},
		{"login-4", "login-4.example.org", true},
		{"login-4.example.org", "login-4", true},
		{"login-4", "login-40.example.org", false},
		{"login-4.example.org", "login-4.example.net", false},
		{"login-4", "login-5", false},
		{"", "login-4", false},
		{"", "", false},
	} {
		if got := SameHost(c.a, c.b); got != c.same {
			t.Errorf("SameHost(%q, %q) = %v", c.a, c.b, got)
		}
	}
}

func machines(t *testing.T, raw string) []*jsonv.Object {
	t.Helper()
	var xs []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &xs); err != nil {
		t.Fatal(err)
	}
	var out []*jsonv.Object
	for _, x := range xs {
		v, err := jsonv.Decode(x)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, jsonv.Obj(v))
	}
	return out
}

func ids(ms []*jsonv.Object) []string {
	var out []string
	for _, m := range ms {
		out = append(out, jsonv.String(jsonv.Path(m, "id")))
	}
	return out
}

func TestMergeTwinsListsAResourceOnceAsTheDaemonOnItsHost(t *testing.T) {
	ms := machines(t, `[
		{"id":"r1","name":"my-cluster","kind":"existing","owner":"me","hostname":"login-4","status":"connected","daemonId":"d1"},
		{"id":"c1","name":"login-4.example.org","kind":"local","owner":"me","hostname":"login-4.example.org","status":"connected","daemonId":"d2"},
		{"id":"r2","name":"no-daemon","kind":"existing","status":"no_daemon"},
		{"id":"c2","name":"laptop","kind":"local","hostname":"laptop.example.org","status":"connected"}
	]`)
	out, alias := MergeTwins(ms)
	if got := ids(out); len(got) != 3 || got[0] != "c1" || got[1] != "r2" || got[2] != "c2" {
		t.Fatalf("listed %v", got)
	}
	if alias["r1"] != "c1" || len(alias) != 1 {
		t.Errorf("alias %v", alias)
	}
	one := out[0]
	str := func(k string) string { return jsonv.String(jsonv.Path(one, k)) }
	if str("name") != "my-cluster" || str("kind") != "existing" || str("owner") != "me" || str("hostname") != "login-4.example.org" || str("daemonId") != "d2" || str(HostOf) != "r1" {
		t.Errorf("merged %v", one)
	}
	// The objects given are not changed.
	if jsonv.String(jsonv.Path(ms[1], "name")) != "login-4.example.org" {
		t.Errorf("the computer given was changed: %v", ms[1])
	}
}

func TestMergeTwinsLeavesWhatItCannotTellApart(t *testing.T) {
	// Two daemons on hosts of that name, one that is not connected, and a
	// computer on another domain: none is taken for the resource's.
	for _, raw := range []string{
		`[{"id":"r1","kind":"existing","hostname":"login-4","status":"connected"},
		  {"id":"c1","kind":"local","hostname":"login-4.a.org","status":"connected"},
		  {"id":"c2","kind":"local","hostname":"login-4.b.org","status":"connected"}]`,
		`[{"id":"r1","kind":"existing","hostname":"login-4","status":"connected"},
		  {"id":"c1","kind":"local","hostname":"login-4.a.org","status":"unreachable"}]`,
		`[{"id":"r1","kind":"existing","hostname":"login-4.a.org","status":"connected"},
		  {"id":"c1","kind":"local","hostname":"login-4.b.org","status":"connected"}]`,
		`[{"id":"w","kind":"workspace","hostname":"login-4","status":"connected"},
		  {"id":"c1","kind":"local","hostname":"login-4","status":"connected"}]`,
	} {
		ms := machines(t, raw)
		out, alias := MergeTwins(ms)
		if len(alias) != 0 || len(out) != len(ms) {
			t.Errorf("%s: listed %v, alias %v", raw, ids(out), alias)
		}
	}
}

func TestTwinListingMovesTheResourcesSessions(t *testing.T) {
	raw := []byte(`{"machines":[{"id":"r1","name":"my-cluster","kind":"existing","hostname":"login-4","status":"connected"},{"id":"c1","name":"login-4.example.org","kind":"local","hostname":"login-4.example.org","status":"connected"}],"sessions":[{"machineId":"r1","id":"s1"},{"machineId":"c1","id":"s2"}]}`)
	var got struct {
		Machines []map[string]any `json:"machines"`
		Sessions []map[string]any `json:"sessions"`
	}
	if err := json.Unmarshal(twinListing(raw), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Machines) != 1 || got.Machines[0]["id"] != "c1" || got.Machines[0]["name"] != "my-cluster" {
		t.Errorf("machines %v", got.Machines)
	}
	if got.Sessions[0]["machineId"] != "c1" || got.Sessions[1]["machineId"] != "c1" {
		t.Errorf("sessions %v", got.Sessions)
	}
	// One with nothing to merge goes on as it came.
	plain := []byte(`{"machines":[{"id":"r1","kind":"existing"}],"sessions":[]}`)
	if string(twinListing(plain)) != string(plain) {
		t.Errorf("changed %s", twinListing(plain))
	}
}
