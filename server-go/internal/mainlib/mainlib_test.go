package mainlib

import (
	"log/slog"
	"strings"
	"testing"
)

func TestWhoAdministersTheStudio(t *testing.T) {
	env := map[string]string{"PW_USER": "owner", "STUDIO_ADMINS": " Ada@platform.example, bob-id,\tgroup:kb-editors "}
	defer func(g func(string) string) { Getenv = g }(Getenv)
	Getenv = func(k string) string { return env[k] }
	for _, c := range []struct {
		name string
		p    Person
		want bool
	}{
		{"sign-in off: its one person", Person{}, true},
		{"sign-in off: anyone named", Person{Username: "eve"}, true},
		{"sign-in on, nobody signed in", Person{AuthEnabled: true}, false},
		{"the deployment's owner", Person{AuthEnabled: true, Username: "Owner"}, true},
		{"named by e-mail", Person{AuthEnabled: true, Username: "ada", Email: "ada@platform.example"}, true},
		{"named by id", Person{AuthEnabled: true, ID: "bob-id", Username: "bob"}, true},
		{"in a named group", Person{AuthEnabled: true, Username: "cy", Groups: []string{"KB-Editors"}}, true},
		{"anyone else", Person{AuthEnabled: true, ID: "e1", Username: "eve", Email: "eve@platform.example", Groups: []string{"team"}}, false},
		{"a name that is a group's", Person{AuthEnabled: true, Username: "kb-editors"}, false},
		{"group: alone names nobody", Person{AuthEnabled: true, Username: "group:"}, false},
	} {
		if got, why := Administers(c.p); got != c.want || (!got && why != ReadOnly) {
			t.Errorf("%s: %v %q, want %v", c.name, got, why, c.want)
		}
	}
	env = map[string]string{}
	if ok, _ := Administers(Person{AuthEnabled: true, Username: "owner"}); ok {
		t.Error("with no owner or administrators named, nobody signed in writes")
	}
}

// Who adds to the main library: whoever changes it, and, unless Settings
// keeps it to its administrators, everyone signed in; never nobody.
func TestWhoMayAddToTheMainLibrary(t *testing.T) {
	env := map[string]string{"PW_USER": "owner", "STUDIO_ADMINS": "cy"}
	defer func(g func(string) string) { Getenv = g }(Getenv)
	Getenv = func(k string) string { return env[k] }
	for _, c := range []struct {
		name     string
		p        Person
		everyone bool
		admins   bool
	}{
		{"sign-in off", Person{}, true, true},
		{"the owner", Person{AuthEnabled: true, Username: "owner"}, true, true},
		{"an administrator", Person{AuthEnabled: true, Username: "cy"}, true, true},
		{"a person signed in", Person{AuthEnabled: true, ID: "a1", Username: "ada"}, true, false},
		{"by id alone", Person{AuthEnabled: true, ID: "a1"}, true, false},
		{"nobody signed in", Person{AuthEnabled: true}, false, false},
	} {
		if got, why := MayAdd(c.p, AddersEveryone); got != c.everyone || (!got && why != ReadOnly) {
			t.Errorf("%s, everyone adds: %v %q", c.name, got, why)
		}
		if got, why := MayAdd(c.p, AddersAdmins); got != c.admins || (!got && why != ReadOnly) {
			t.Errorf("%s, administrators add: %v %q", c.name, got, why)
		}
		// An unknown value is everyone, the default.
		if got, _ := MayAdd(c.p, ""); got != c.everyone {
			t.Errorf("%s, no setting: %v", c.name, got)
		}
	}
}

// Who changes what is in the main library: by default everyone signed in;
// with editors "admins" the rest only add; with adders "admins" the rest
// only read. Nobody signed in never writes; sign-in off always does.
func TestWhoMayChangeTheMainLibrary(t *testing.T) {
	env := map[string]string{"PW_USER": "owner", "STUDIO_ADMINS": "cy"}
	defer func(g func(string) string) { Getenv = g }(Getenv)
	Getenv = func(k string) string { return env[k] }
	full := Rule{AddersEveryone, EditorsEveryone}
	addsOnly := Rule{AddersEveryone, EditorsAdmins}
	readOnly := Rule{AddersAdmins, EditorsEveryone}
	type want struct {
		write, add bool
		why        string
	}
	for _, c := range []struct {
		name     string
		p        Person
		full     want
		addsOnly want
		readOnly want
	}{
		{"sign-in off", Person{}, want{true, true, ""}, want{true, true, ""}, want{true, true, ""}},
		{"the owner", Person{AuthEnabled: true, Username: "owner"}, want{true, true, ""}, want{true, true, ""}, want{true, true, ""}},
		{"an administrator", Person{AuthEnabled: true, Username: "cy"}, want{true, true, ""}, want{true, true, ""}, want{true, true, ""}},
		{"a person signed in", Person{AuthEnabled: true, ID: "a1", Username: "ada"}, want{true, true, ""}, want{false, true, AddsOnly}, want{false, false, ReadOnly}},
		{"by id alone", Person{AuthEnabled: true, ID: "a1"}, want{true, true, ""}, want{false, true, AddsOnly}, want{false, false, ReadOnly}},
		{"nobody signed in", Person{AuthEnabled: true}, want{false, false, ReadOnly}, want{false, false, ReadOnly}, want{false, false, ReadOnly}},
	} {
		for _, rc := range []struct {
			rule Rule
			want want
		}{{full, c.full}, {addsOnly, c.addsOnly}, {readOnly, c.readOnly}} {
			w, a, why := AccessOf(c.p, rc.rule)
			if w != rc.want.write || a != rc.want.add || why != rc.want.why {
				t.Errorf("%s under %+v: write %v add %v %q, want %+v", c.name, rc.rule, w, a, why, rc.want)
			}
			if ok, why2 := MayChange(c.p, rc.rule); ok != rc.want.write || why2 != rc.want.why {
				t.Errorf("%s under %+v: MayChange %v %q", c.name, rc.rule, ok, why2)
			}
		}
	}
	// No settings: everyone signed in changes it.
	if r := RuleOf(nil); r.Adders != AddersEveryone || r.Editors != EditorsEveryone {
		t.Errorf("default rule %+v", r)
	}
}

// Every change is one app log line naming the account, the action and
// the path.
func TestChangedLogsWhoWhatWhere(t *testing.T) {
	var buf strings.Builder
	log := slog.New(slog.NewTextHandler(&buf, nil))
	ChangedAs(log, "ada", "delete", "/a/b.zip", "", "c.zip")
	ChangedTo(log, "ada", "rename", "x.md", "y.md")
	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("lines: %q", lines)
	}
	for _, want := range []string{`account=ada action=delete path=a/b.zip`, `account=ada action=delete path=c.zip`, `account=ada action=rename path=x.md to=y.md`} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("no %q in %s", want, buf.String())
		}
	}
	env := map[string]string{"PW_USER": "owner"}
	defer func(g func(string) string) { Getenv = g }(Getenv)
	Getenv = func(k string) string { return env[k] }
	if a := Account(nil); a != "owner" {
		t.Errorf("without sign-in: %q", a)
	}
}

// The owner is the person the Studio runs as, by user name or id, never
// an administrator it names, and nobody where it names no one.
func TestOwner(t *testing.T) {
	defer func(g func(string) string) { Getenv = g }(Getenv)
	for _, c := range []struct {
		runsAs string
		p      Person
		want   bool
	}{
		{"Olivia.Example", Person{Username: "olivia.example"}, true},
		{" Olivia.Example ", Person{ID: "user:Olivia.Example", Username: "sub-1"}, true},
		{"olivia", Person{ID: "olivia"}, true},
		{"olivia", Person{ID: "b1", Username: "bob", Email: "olivia"}, false},
		{"olivia", Person{Username: "ada"}, false},
		{"group:kb", Person{Username: "bob", Groups: []string{"kb"}}, false},
		{"olivia", Person{}, false},
		{"", Person{}, false},
		{"", Person{ID: "user:", Username: ""}, false},
		{" ", Person{Username: "ada"}, false},
	} {
		Getenv = func(k string) string {
			return map[string]string{"PW_USER": c.runsAs, "STUDIO_ADMINS": "ada group:kb"}[k]
		}
		if got := Owner(c.p); got != c.want {
			t.Errorf("PW_USER %q, %+v: %v", c.runsAs, c.p, got)
		}
	}
}
