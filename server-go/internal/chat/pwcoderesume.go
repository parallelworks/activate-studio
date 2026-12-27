package chat

import (
	"path/filepath"
	"strings"

	"github.com/parallelworks/activate-studio/server-go/internal/agentsites"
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

// shellWord is v as one word of a shell's.
func shellWord(v string) string {
	if v != "" && !strings.ContainsFunc(v, func(r rune) bool {
		return !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789_@%+=:,./-", r)
	}) {
		return v
	}
	return "'" + strings.ReplaceAll(v, "'", `'\''`) + "'"
}
