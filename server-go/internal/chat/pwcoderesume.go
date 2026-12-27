package chat

import (
	"net/http"
	"path/filepath"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
	"github.com/parallelworks/activate-studio/server-go/internal/reqbody"
)

// The folders every new terminal has on its PATH, where pw is named bare.
var pathEveryTerminalHas = map[string]bool{"/usr/local/bin": true, "/usr/bin": true, "/bin": true}

// pwWord is how a command for a new terminal names the Studio's pw (cli,
// "" when not found): bare where every new terminal finds it, by its path
// elsewhere, as a terminal opened for it may not have that folder.
func pwWord(cli string) string {
	if cli == "" || (filepath.Base(cli) == "pw" && pathEveryTerminalHas[filepath.Dir(cli)]) {
		return "pw"
	}
	return shellWord(cli)
}

// resumeHere is the command that opens session id, of one of the Studio's
// daemons on this computer, in piko in a terminal here. It is pw code, a
// command every supported pw has (pw piko is from 8.3.0), and it reaches
// the daemon the session is in: a session of the endpoint daemon is opened
// as that daemon runs, with no sign-in and so with no --context.
func resumeHere(s *agentsites.Sites, id string) string {
	cli := s.P.CLI()
	if cli == "" {
		cli, _ = s.P.FindCLI()
	}
	cmd := pwWord(cli) + " code"
	if c := s.P.StudioContext(); c != "" && !s.Daemon.EndpointHas(id) {
		cmd += " --context " + shellWord(c)
	}
	return s.Daemon.Command(id, cmd+" --resume "+shellWord(id))
}

// openHere is the command that opens session id in piko in a terminal on
// this computer through the Studio's launcher (activate-studio piko -r ID,
// or the Mac app's command), "" where the Studio was not started by one
// (STUDIO_LAUNCHER), such as a Studio run from a workflow. The launcher is
// named bare where every new terminal finds that name there, by its path
// elsewhere.
func openHere(s *agentsites.Sites, id string) string {
	launcher := s.P.Getenv("STUDIO_LAUNCHER")
	if !filepath.IsAbs(launcher) || id == "" {
		return ""
	}
	return launcherWord(launcher) + " piko -r " + shellWord(id)
}

// launcherWord is how a command for a new terminal names launcher:
// activate-studio where one of the folders every terminal has holds an
// activate-studio that is the same file, its path otherwise.
func launcherWord(launcher string) string {
	if real, err := filepath.EvalSymlinks(launcher); err == nil {
		for dir := range pathEveryTerminalHas {
			if there, err := filepath.EvalSymlinks(filepath.Join(dir, "activate-studio")); err == nil && there == real {
				return "activate-studio"
			}
		}
	}
	return shellWord(launcher)
}

// shellWord is v as one word of a shell's.
func shellWord(v string) string {
	if v != "" && !strings.ContainsFunc(v, func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-", r)
	}) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}

// endpointKept answers where the viewer's chats on an endpoint are kept:
// the endpoint daemon's sessions folder ({"folder": …}), or nothing where
// they have none. The endpoint daemon runs only on a Studio of one.
func (m *Module) endpointKept(w http.ResponseWriter, r *http.Request) error {
	sites := pwSites()
	if sites == nil || m.A.Cfg.AuthEnabled() {
		return reqbody.OK(w, reqbody.O())
	}
	for _, c := range m.ownChats(r) {
		if !onEndpoint(c) || !sites.Daemon.EndpointHas(c.PWCode.Session) {
			continue
		}
		if state := stateIn(sites.Daemon.Command(c.PWCode.Session, "")); state != "" {
			return reqbody.OK(w, reqbody.O("folder", filepath.Join(state, "pw", "code-sessions")))
		}
	}
	return reqbody.OK(w, reqbody.O())
}

// stateIn is the state folder a command for a daemon of this computer
// names (XDG_STATE_HOME, its first word, as shellWord wrote it), "" where
// it names none.
func stateIn(cmd string) string {
	rest, ok := strings.CutPrefix(cmd, "XDG_STATE_HOME=")
	if !ok {
		return ""
	}
	if !strings.HasPrefix(rest, "'") {
		word, _, _ := strings.Cut(rest, " ")
		return word
	}
	var b strings.Builder
	for rest = rest[1:]; rest != ""; {
		i := strings.IndexByte(rest, '\'')
		if i < 0 {
			return ""
		}
		b.WriteString(rest[:i])
		rest = rest[i+1:]
		if !strings.HasPrefix(rest, `\''`) {
			return b.String()
		}
		b.WriteByte('\'')
		rest = rest[3:]
	}
	return ""
}
