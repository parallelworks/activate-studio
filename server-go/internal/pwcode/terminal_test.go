package pwcode

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/parallelworks/activate-studio/server-go/internal/platform"
)

// keepSession stores session id in the daemon whose state folder is state, as pw
// does after its first turn.
func keepSession(t *testing.T, state, id string) {
	t.Helper()
	if err := os.MkdirAll(storeOf(state), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(storeOf(state), id+".jsonl"), []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A chat on the endpoint opens on the endpoint daemon, started as the
// Studio starts it, with the endpoint daemon's environment and nothing of
// the Studio's or the terminal's: no platform variable, key or context.
func TestTerminalEndpointChat(t *testing.T) {
	b := newEndpointBed(t, map[string]string{"MADE_UP_KEY": "sk-made-up-123", "NODE_ENV": "production"})
	keepSession(t, b.s.endpointState(), "e1")
	term := []string{"PW_API_KEY=pwt_terminal.abc", "PW_CONTEXT=mine", "OPENAI_API_KEY=sk-terminal", "HOME=/home/me", "XDG_STATE_HOME=/elsewhere"}
	got, err := b.s.Terminal(context.Background(), "e1", []string{"--model", "x"}, term)
	if err != nil {
		t.Fatal(err)
	}
	if got.Daemon != "endpoint" || got.PW != b.env["PW_CLI"] {
		t.Errorf("daemon %q pw %q", got.Daemon, got.PW)
	}
	if want := []string{"code", "--resume", "e1", "--model", "x"}; !slices.Equal(got.Args, want) {
		t.Errorf("args %q, want %q", got.Args, want)
	}
	if !slices.Equal(got.Env, b.s.endpointEnv()) {
		t.Errorf("env %q, want the endpoint daemon's %q", got.Env, b.s.endpointEnv())
	}
	all := strings.Join(got.Env, "\n") + "\n" + strings.Join(got.Args, " ")
	for _, leak := range []string{"pwt_", "sk-", "PW_API_KEY", "PW_CONTEXT", "PW_PLATFORM_HOST", "STUDIO_", "/elsewhere", "--context", "MADE_UP_KEY", "NODE_ENV"} {
		if strings.Contains(all, leak) {
			t.Errorf("it carries %s:\n%s", leak, all)
		}
	}
	if !strings.HasPrefix(b.started(), "args code daemon start\n") {
		t.Errorf("the endpoint daemon was not started as the Studio starts it: %q", b.started())
	}
	// The command the panel shows names the same folders.
	if c := b.s.Command("e1", "pw code"); c != "XDG_STATE_HOME="+shellWord(b.s.endpointState())+" PW_CREDENTIALS_DIR="+shellWord(b.s.NoSignIn())+" pw code" {
		t.Errorf("command %q", c)
	}
}

// With no chat named, a Studio with no ACTIVATE sign-in opens the endpoint
// daemon's list of sessions to resume, in the Studio's main folder; with
// more on the line, what it asks, there too.
func TestTerminalListNoSignIn(t *testing.T) {
	b := newEndpointBed(t, map[string]string{"PW_API_KEY": "", "OPENAI_API_KEY": ""})
	// The same Studio with a main folder: a second Service on its folders,
	// as a terminal's process is.
	main := t.TempDir()
	s := New(platform.New(platform.Options{IndexBase: b.s.p.IndexBase(), KBRoot: main, Home: t.TempDir(), AuthEnabled: b.auth.Load,
		LookupEnv: func(k string) (string, bool) { v, ok := b.env[k]; return v, ok }}))
	s.checkPlatform, s.processOf = true, b.s.processOf
	for _, c := range []struct {
		id   string
		rest []string
		args []string
	}{
		{"", nil, []string{"code", "--resume=pick"}},
		{"latest", nil, []string{"code", "--resume=latest"}},
		{"pick", []string{"-m", "x"}, []string{"code", "--resume=pick", "-m", "x"}},
		{"", []string{"-p", "hi"}, []string{"code", "-p", "hi"}},
	} {
		got, err := s.Terminal(context.Background(), c.id, c.rest, nil)
		if err != nil {
			t.Fatal(err)
		}
		if got.Daemon != "endpoint" || !slices.Equal(got.Args, c.args) || got.Dir != main {
			t.Errorf("%q %q: %+v", c.id, c.rest, got)
		}
	}
	// A chat named runs where the terminal is.
	keepSession(t, s.endpointState(), "e1")
	if got, err := s.Terminal(context.Background(), "e1", nil, nil); err != nil || got.Dir != "" {
		t.Errorf("%+v %v", got, err)
	}
}

// A chat the Studio does not have, or a word that is no chat's id, is said
// so, and nothing is started.
func TestTerminalNoSuchChat(t *testing.T) {
	b := newEndpointBed(t, nil)
	for _, id := range []string{"nope1", "../x", "-r"} {
		_, err := b.s.Terminal(context.Background(), id, nil, nil)
		var te *TerminalError
		if !errors.As(err, &te) || !strings.Contains(te.Why, id) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if b.started() != "" {
		t.Errorf("a daemon was started: %q", b.started())
	}
}

// Without pw it says how to install piko from the Studio.
func TestTerminalNoPiko(t *testing.T) {
	b := newEndpointBed(t, map[string]string{"PW_CLI": filepath.Join(t.TempDir(), "gone"), "PATH": t.TempDir()})
	_, err := b.s.Terminal(context.Background(), "", nil, nil)
	if err == nil || err.Error() != NoPiko {
		t.Fatalf("%v", err)
	}
}

// A chat in the Studio's own daemon opens there, started as the Studio
// starts it, with the flags it starts with; pw gets the terminal's
// environment, a value with a newline as it was, with the own daemon's state folder in
// place of its own, and nothing of the Studio's: no key of its settings,
// no NODE_ENV.
func TestTerminalOwnChat(t *testing.T) {
	b := newTwoDaemons(t, "")
	t.Setenv("MADE_UP_KEY", "sk-made-up-123")
	t.Setenv("NODE_ENV", "production")
	keepSession(t, b.s.ownState(), "mine1")
	got, err := b.s.Terminal(context.Background(), "mine1", nil, []string{"HOME=/home/me", "XDG_STATE_HOME=/elsewhere", "TERM=xterm", "TWO_LINES=first\nsecond"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Daemon != "own" {
		t.Errorf("daemon %q", got.Daemon)
	}
	if want := []string{"code", "--context", "mine", "--platform-host", studioHost, "--resume", "mine1"}; !slices.Equal(got.Args, want) {
		t.Errorf("args %q, want %q", got.Args, want)
	}
	if want := []string{"HOME=/home/me", "TERM=xterm", "TWO_LINES=first\nsecond", "XDG_STATE_HOME=" + b.s.ownState()}; !slices.Equal(got.Env, want) {
		t.Errorf("env %q, want %q", got.Env, want)
	}
	if !strings.Contains(b.starts(), "code daemon start") || !strings.Contains(b.starts(), "state="+b.s.ownState()) {
		t.Errorf("the own daemon was not started as the Studio starts it: %q", b.starts())
	}
	if c := b.s.Command("mine1", "pw code"); c != "XDG_STATE_HOME="+shellWord(b.s.ownState())+" pw code" {
		t.Errorf("command %q", c)
	}
}

// A chat in the account's daemon opens there with the terminal's own
// environment; nothing is started, as pw starts the account's itself.
func TestTerminalAccountChat(t *testing.T) {
	b := newTwoDaemons(t, "")
	t.Setenv("MADE_UP_KEY", "sk-made-up-123")
	t.Setenv("NODE_ENV", "production")
	keepSession(t, b.state, "theirs1")
	env := []string{"HOME=/home/me", "XDG_STATE_HOME=" + b.state, "TWO_LINES=first\nsecond"}
	got, err := b.s.Terminal(context.Background(), "theirs1", nil, env)
	if err != nil {
		t.Fatal(err)
	}
	if got.Daemon != "account" || !slices.Equal(got.Env, env) || got.Args[len(got.Args)-1] != "theirs1" {
		t.Errorf("%+v", got)
	}
	if b.starts() != "" {
		t.Errorf("started: %q", b.starts())
	}
	if c := b.s.Command("theirs1", "pw code"); c != "pw code" {
		t.Errorf("command %q", c)
	}
}

// With an ACTIVATE sign-in and no chat named, it opens where the Studio
// starts new chats: the account's daemon, which pw starts where none runs,
// and the Studio's own where the account's runs on another platform.
func TestTerminalListSignedIn(t *testing.T) {
	b := newTwoDaemons(t, "")
	creds := filepath.Join(b.s.p.Getenv("PW_CREDENTIALS_DIR"), "credentials")
	if err := os.WriteFile(creds, []byte(`{"currentIdentity":"theirs","identities":{"mine":{"server":"https://studio.example","apikey":"pwt_x.y"},"theirs":{"server":"https://other.example","apikey":"pwt_z.w"}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if !b.s.p.HasActivate() {
		t.Fatal("the bed has no sign-in")
	}
	got, err := b.s.Terminal(context.Background(), "", nil, []string{"HOME=/home/me"})
	if err != nil || got.Daemon != "account" || !slices.Equal(got.Args, []string{"code", "--context", "mine", "--platform-host", studioHost, "--resume=pick"}) {
		t.Fatalf("%+v %v", got, err)
	}
	b.begin(t)
	got, err = b.s.Terminal(context.Background(), "", nil, nil)
	if err != nil || got.Daemon != "own" {
		t.Fatalf("%+v %v", got, err)
	}
	if strings.Contains(strings.Join(got.Args, " "), "pwt_") {
		t.Errorf("args %q", got.Args)
	}
}

// TerminalCheck says what Terminal would refuse, in its words, and starts
// nothing: a word that is no chat's id, a chat piko holds nothing of, no
// pw; a chat that is kept is ready.
func TestTerminalCheckStartsNothing(t *testing.T) {
	b := newEndpointBed(t, nil)
	keepSession(t, b.s.endpointState(), "e1")
	for id, want := range map[string]string{"e1": "", ResumePick: "", "nope1": NotKept("nope1"), "../x": "is not the id of a piko chat"} {
		err := b.s.TerminalCheck(id)
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Errorf("%s: %v", id, err)
		}
	}
	if b.started() != "" {
		t.Errorf("a daemon was started: %q", b.started())
	}
	gone := newEndpointBed(t, map[string]string{"PW_CLI": filepath.Join(t.TempDir(), "gone"), "PATH": t.TempDir()})
	if err := gone.s.TerminalCheck("e1"); err == nil || err.Error() != NoPiko {
		t.Errorf("no pw: %v", err)
	}
}

// startedFlags is the flags the Studio's own daemon was started with, as the
// stand-in pw wrote its words (code daemon start FLAGS state=...).
func startedFlags(t *testing.T, starts string) []string {
	t.Helper()
	for _, line := range strings.Split(starts, "\n") {
		w := strings.Fields(line)
		if len(w) >= 3 && w[0] == "code" && w[1] == "daemon" && w[2] == "start" {
			var flags []string
			for _, f := range w[3:] {
				if strings.Contains(f, "=") {
					break
				}
				flags = append(flags, f)
			}
			return flags
		}
	}
	t.Fatalf("the own daemon was not started: %q", starts)
	return nil
}

// screenFlags is what a screen is given between code and --resume.
func screenFlags(args []string) []string {
	i := slices.Index(args, "--resume")
	if i < 1 {
		return nil
	}
	return args[1:i]
}

// piko's screen names, in its header, the platform its own pw resolves:
// the flags it is given, else the CLI's current context. So it is given
// the flags the daemon the chat runs in was started with, from the one
// function, with pw's current context on another platform: the Studio's
// context, and one under another name whose key the Studio's platform
// issued. No key is on its line.
func TestTerminalScreenTakesTheDaemonsFlags(t *testing.T) {
	for _, c := range []struct {
		name, creds, context string
	}{
		{"the Studio's context", `{"currentIdentity":"theirs","identities":{"mine":{"server":"https://studio.example"},"theirs":{"server":"https://other.example"}}}`, "mine"},
		{"a key the Studio's platform issued", `{"currentIdentity":"theirs","identities":{"lab":{"server":"https://alias.example","apikey":"` + keyFor(studioHost) + `"},"theirs":{"server":"https://other.example","apikey":"` + keyFor(otherHost) + `"}}}`, "lab"},
	} {
		t.Run(c.name, func(t *testing.T) {
			b := newTwoDaemons(t, "")
			if err := os.WriteFile(filepath.Join(b.s.p.Getenv("PW_CREDENTIALS_DIR"), "credentials"), []byte(c.creds), 0o600); err != nil {
				t.Fatal(err)
			}
			keepSession(t, b.s.ownState(), "mine1")
			got, err := b.s.Terminal(context.Background(), "mine1", nil, []string{"HOME=/home/me"})
			if err != nil || got.Daemon != "own" {
				t.Fatalf("%+v %v", got, err)
			}
			daemon := startedFlags(t, b.starts())
			if want := []string{"--context", c.context, "--platform-host", studioHost}; !slices.Equal(daemon, want) {
				t.Fatalf("the daemon started with %q, want %q", daemon, want)
			}
			if screen := screenFlags(got.Args); !slices.Equal(screen, daemon) {
				t.Errorf("the screen is given %q, the daemon was started with %q", screen, daemon)
			}
			if all := strings.Join(got.Args, " ") + "\n" + strings.Join(got.Env, "\n"); strings.Contains(all, "pwt_") || strings.Contains(all, "PW_API_KEY") {
				t.Errorf("a key is on the screen's line or in its environment:\n%s", all)
			}
		})
	}
}

// Where the Studio's own daemon runs on the key saved under Settings,
// Accounts alone, as pw has no context on the Studio's platform, the
// daemon names only the host. The screen is given nothing: --platform-host
// by itself would send the CLI's current context's sign-in, another
// platform's, to the Studio's host. Nor is it given the key.
func TestTerminalScreenOfAKeyedDaemonIsGivenNoHost(t *testing.T) {
	k := newKeyedStudio(t, keyFor(studioHost))
	keepSession(t, k.s.ownState(), "mine1")
	got, err := k.s.Terminal(context.Background(), "mine1", nil, []string{"HOME=/home/me"})
	if err != nil || got.Daemon != "own" {
		t.Fatalf("%+v %v", got, err)
	}
	started := strings.Join(k.starts(), "\n")
	if !strings.Contains(started, "code_daemon_start_--platform-host_"+studioHost+"_key=set") {
		t.Fatalf("the own daemon was not started on the key with the host alone: %q", started)
	}
	if want := []string{"code", "--resume", "mine1"}; !slices.Equal(got.Args, want) {
		t.Errorf("args %q, want %q", got.Args, want)
	}
	if all := strings.Join(got.Args, " ") + "\n" + strings.Join(got.Env, "\n"); strings.Contains(all, "pwt_") || strings.Contains(all, "PW_API_KEY") || strings.Contains(all, "made-up-secret") {
		t.Errorf("a key is on the screen's line or in its environment:\n%s", all)
	}
}
