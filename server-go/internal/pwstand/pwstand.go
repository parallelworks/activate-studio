// Package pwstand is a stand-in for the pw CLI that answers as the platform
// does for the calls the Studio makes: pw ssh, pw cluster ls and pw auth
// whoami. Tests use it in place of stand-ins that reach any cluster by any
// name with any key, which let two bugs through: a session that failed on a
// login shell of csh, and a bare cluster name that pw ssh looked up among
// the clusters of the wrong person.
//
// What it holds to, from the pw CLI and the platform:
//
//   - A key belongs to one account. A key the platform does not accept
//     (expired, revoked, unknown) gets the CLI's own words: "Authentication
//     has expired. Please authenticate again using 'pw auth'."
//   - pw ssh takes pw://<owner>/<name> or a bare name, which it reads as
//     pw://<key's account>/<name> (sshconn.ResolveResourceName). The cluster
//     is reached only by its owner or by an account it is shared with.
//     Anything else is "Cluster not found", the platform's text.
//   - pw ssh logs the key's account in on the cluster, and the command runs
//     the way sshd runs it: <login shell> -c <command>, in the account's
//     home, with SSH_CLIENT set (so bash reads ~/.bashrc, tcsh ~/.tcshrc).
//     A login with a forced command runs that command instead, with the one
//     asked for in SSH_ORIGINAL_COMMAND.
//   - pw cluster ls lists the clusters the account owns and those shared
//     with it, each with its owner in "user".
//
// Every call is logged (Config.Log), one JSON line each, so a test can say
// which account a session ran as and by which name it was asked for.
package pwstand

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Account is a person on the platform and on the clusters.
type Account struct {
	Name string `json:"name"`
	// Organization is the one the account is in.
	Organization string `json:"organization,omitempty"`
	// Key is the API key the platform knows as this account's.
	Key string `json:"key"`
	// Refused: the platform turns the key away (expired or revoked).
	Refused bool `json:"refused,omitempty"`
	// Shell is the login shell on the clusters (default /bin/bash).
	Shell string `json:"shell,omitempty"`
	// Force is a forced command: the login runs it, not the command asked
	// for, which it finds in SSH_ORIGINAL_COMMAND.
	Force string `json:"force,omitempty"`
}

// Cluster is one person's cluster, shared with some others.
type Cluster struct {
	Owner  string   `json:"owner"`
	Name   string   `json:"name"`
	Shared []string `json:"shared,omitempty"`
	// Status as pw cluster ls says it (default "active").
	Status string `json:"status,omitempty"`
	// Homes is the folder holding each account's home on the cluster,
	// <Homes>/<account> (default /home).
	Homes string `json:"homes,omitempty"`
	// Path is PATH there (default /usr/local/bin:/usr/bin:/bin).
	Path string `json:"path,omitempty"`
	// Env is more of the login's environment, NAME=value.
	Env []string `json:"env,omitempty"`
	// Broker is the socket of the broker on the machine itself, where it
	// is another host of the bed: pw ssh to it hands the call to that
	// broker, which logs the account in there. "" runs it here.
	Broker string `json:"broker,omitempty"`
	// Machine is how pw code's listing names the machine (kind, its
	// platform id); "" lists it as an existing cluster, m-<name>.
	Kind string `json:"kind,omitempty"`
	ID   string `json:"id,omitempty"`
}

// Group is an ACTIVATE group: its name is one of its organization's, its
// gid the platform's.
type Group struct {
	Name         string   `json:"name"`
	GID          int      `json:"gid"`
	Organization string   `json:"organization"`
	Description  string   `json:"description"`
	Members      []string `json:"members"`
}

// Config is the platform: its accounts and clusters.
type Config struct {
	Accounts []Account `json:"accounts"`
	Groups   []Group   `json:"groups,omitempty"`
	Clusters []Cluster `json:"clusters"`
	// Log is a file each call appends a line to; "" for none.
	Log string `json:"log,omitempty"`
	// Posix: run each command as the account's own user on this machine
	// (looked up by name), which needs root. The Docker bed sets it.
	Posix bool `json:"posix,omitempty"`
	// Here is the cluster this broker is on (PWSTAND_HERE): pw ssh to it,
	// or to another name of its machine, runs here though it names a
	// broker.
	Here string `json:"-"`
}

// Load reads a Config from a JSON file.
func Load(path string) (*Config, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var c Config
	if err := json.Unmarshal(b, &c); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.Here = os.Getenv("PWSTAND_HERE")
	return &c, nil
}

// Save writes c to path as JSON.
func (c *Config) Save(path string) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, b, 0o644)
}

// The platform's words, as the pw CLI prints them (zerolog's console
// writer: an RFC 3339 time, the level, the message).
const (
	NotFound = "Cluster not found"
	Expired  = "Authentication has expired. Please authenticate again using 'pw auth'."
)

func logLine(msg string) string {
	return time.Now().UTC().Format(time.RFC3339) + " [ERROR] " + msg
}

// Whom is the account a key belongs to, or why the platform refuses it.
// A sign-in token (SignInToken) is the account it names until it expires.
func (c *Config) Whom(key string) (*Account, string) {
	if key == "" {
		return nil, Expired
	}
	if name, exp, err := readSignInToken(key); err == nil {
		a := c.Account(name)
		if a == nil || a.Refused || time.Now().After(exp) {
			return nil, Expired
		}
		return a, ""
	}
	for i := range c.Accounts {
		a := &c.Accounts[i]
		if a.Key == key {
			if a.Refused {
				return nil, Expired
			}
			return a, ""
		}
	}
	return nil, Expired
}

// Account is the account named name, or nil.
func (c *Config) Account(name string) *Account {
	for i := range c.Accounts {
		if c.Accounts[i].Name == name {
			return &c.Accounts[i]
		}
	}
	return nil
}

// Resolve is the cluster a site names for an account, as pw ssh finds it:
// a bare name among the account's own, pw://owner/name when the account
// owns it or it is shared with them. The second value is the full name
// the site was read as.
func (c *Config) Resolve(a *Account, site string) (*Cluster, string) {
	owner, name := a.Name, site
	if rest, ok := strings.CutPrefix(site, "pw://"); ok {
		o, n, found := strings.Cut(rest, "/")
		if !found || o == "" || n == "" || strings.Contains(n, "/") {
			return nil, site
		}
		owner, name = o, n
	}
	full := "pw://" + owner + "/" + name
	for i := range c.Clusters {
		k := &c.Clusters[i]
		if k.Owner != owner || k.Name != name {
			continue
		}
		if k.Owner == a.Name || contains(k.Shared, a.Name) {
			return k, full
		}
		return nil, full
	}
	return nil, full
}

// Visible is what pw cluster ls lists for an account: its own clusters and
// those shared with it.
func (c *Config) Visible(a *Account) []Cluster {
	var out []Cluster
	for _, k := range c.Clusters {
		if k.Owner == a.Name || contains(k.Shared, a.Name) {
			out = append(out, k)
		}
	}
	return out
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}

// Home is an account's home folder on a cluster.
func (k *Cluster) Home(account string) string {
	base := k.Homes
	if base == "" {
		base = "/home"
	}
	return filepath.Join(base, account)
}

// Entry is one logged call.
type Entry struct {
	Time string `json:"time"`
	// Key is the account the key belongs to ("" when refused).
	Key  string `json:"key"`
	Args string `json:"args"`
	// Site is the name pw ssh was given, Full what it read it as.
	Site string `json:"site,omitempty"`
	Full string `json:"full,omitempty"`
	// As is the account the command ran as, Home where.
	As   string `json:"as,omitempty"`
	Home string `json:"home,omitempty"`
	// Said is the error the call printed, "" when it ran.
	Said string `json:"said,omitempty"`
}

var logMu sync.Mutex

func (c *Config) log(e Entry) {
	if c.Log == "" {
		return
	}
	e.Time = time.Now().UTC().Format(time.RFC3339Nano)
	b, _ := json.Marshal(e)
	logMu.Lock()
	defer logMu.Unlock()
	f, err := os.OpenFile(c.Log, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	f.Write(append(b, '\n'))
	f.Close()
}

// ReadLog is the entries of a log file.
func ReadLog(path string) []Entry {
	b, _ := os.ReadFile(path)
	var out []Entry
	for _, l := range strings.Split(string(b), "\n") {
		var e Entry
		if json.Unmarshal([]byte(l), &e) == nil && e.Time != "" {
			out = append(out, e)
		}
	}
	return out
}

// Stdio is a call's input and output.
type Stdio struct {
	In       io.Reader
	Out, Err io.Writer
	// Files, when set, are the same three as files, handed to the command
	// as they are (the broker's, passed over its socket).
	Files []*os.File
	// Done, when it closes, ends the command (the caller went away).
	Done <-chan struct{}
}

// Run is the pw CLI: args after "pw", with key (PW_API_KEY). It returns
// the exit code.
func (c *Config) Run(args []string, key string, io Stdio) int {
	e := Entry{Args: strings.Join(args, " ")}
	if len(e.Args) > 160 {
		e.Args = e.Args[:160]
	}
	fail := func(code int, msg string) int {
		e.Said = msg
		c.log(e)
		fmt.Fprintln(io.Err, logLine(msg))
		return code
	}
	// Global flags may come before the command, as the CLI takes them.
	for len(args) >= 2 && (args[0] == "--context" || args[0] == "--platform-host") {
		args = args[2:]
	}
	if len(args) == 0 {
		return fail(1, "no command")
	}
	a, why := c.Whom(key)
	if a != nil {
		e.Key = a.Name
	}
	switch {
	case args[0] == "ssh":
		if a == nil {
			return fail(1, why)
		}
		site, command, ok := sshArgs(args[1:])
		if !ok {
			return fail(1, "requires a resource name")
		}
		e.Site = site
		k, full := c.Resolve(a, site)
		e.Full = full
		if k == nil {
			return fail(1, NotFound)
		}
		e.As, e.Home = a.Name, k.Home(a.Name)
		c.log(e)
		if k.Broker != "" && k.Name != c.Here && filepath.Base(k.Broker) != c.Here+".sock" {
			return forward(k.Broker, args, key, io)
		}
		return c.exec(a, k, command, io)
	case len(args) >= 2 && (args[0] == "bucket" || args[0] == "buckets") && (args[1] == "ls" || args[1] == "list"):
		// No account here has a bucket.
		if a == nil {
			return fail(1, why)
		}
		c.log(e)
		fmt.Fprintln(io.Out, "[]")
		return 0
	case len(args) >= 2 && (args[0] == "cluster" || args[0] == "clusters") && (args[1] == "ls" || args[1] == "list"):
		if a == nil {
			return fail(1, why)
		}
		c.log(e)
		rows := []map[string]any{}
		for _, k := range c.Visible(a) {
			st := k.Status
			if st == "" {
				st = "active"
			}
			rows = append(rows, map[string]any{"name": k.Name, "user": k.Owner, "status": st, "type": "existing"})
		}
		if len(rows) == 0 {
			fmt.Fprintln(io.Err, time.Now().UTC().Format(time.RFC3339)+" [INFO] No clusters found")
			return 0
		}
		b, _ := json.MarshalIndent(rows, "", "  ")
		fmt.Fprintln(io.Out, string(b))
		return 0
	case len(args) >= 2 && args[0] == "auth" && args[1] == "whoami":
		if a == nil {
			return fail(1, why)
		}
		c.log(e)
		fmt.Fprintln(io.Out, a.Name)
		return 0
	}
	return fail(1, fmt.Sprintf("unknown command %q for \"pw\"", args[0]))
}

// sshArgs is pw ssh's resource and remote command: flags are skipped (the
// Studio passes --platform-host), and the words after the resource are one
// command, joined with spaces as ssh joins them.
func sshArgs(args []string) (site, command string, ok bool) {
	var rest []string
	for i := 0; i < len(args); i++ {
		s := args[i]
		if len(rest) == 0 && strings.HasPrefix(s, "-") {
			if s == "--" {
				rest = append(rest, args[i+1:]...)
				break
			}
			if !strings.Contains(s, "=") && (s == "--platform-host" || s == "-L" || s == "-R" || s == "--context") && i+1 < len(args) {
				i++
			}
			continue
		}
		rest = append(rest, s)
	}
	if len(rest) == 0 {
		return "", "", false
	}
	return rest[0], strings.Join(rest[1:], " "), true
}

// exec runs command as sshd does for the account's login on the cluster.
func (c *Config) exec(a *Account, k *Cluster, command string, io Stdio) int {
	shell := a.Shell
	if shell == "" {
		shell = "/bin/bash"
	}
	home := k.Home(a.Name)
	path := k.Path
	if path == "" {
		path = "/usr/local/bin:/usr/bin:/bin"
	}
	env := []string{"HOME=" + home, "USER=" + a.Name, "LOGNAME=" + a.Name, "SHELL=" + shell, "PATH=" + path,
		"LANG=C.UTF-8", "SSH_CLIENT=127.0.0.1 50022 22", "SSH_CONNECTION=127.0.0.1 50022 127.0.0.1 22"}
	env = append(env, k.Env...)
	run := command
	if a.Force != "" {
		env = append(env, "SSH_ORIGINAL_COMMAND="+command)
		run = a.Force
	}
	var cmd *exec.Cmd
	if run == "" {
		// An interactive login: the shell reads its input.
		cmd = exec.Command(shell)
	} else {
		cmd = exec.Command(shell, "-c", run)
	}
	cmd.Dir = home
	cmd.Env = env
	if len(io.Files) == 3 {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = io.Files[0], io.Files[1], io.Files[2]
	} else {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = io.In, io.Out, io.Err
	}
	if c.Posix {
		if err := asUser(cmd, a.Name); err != nil {
			fmt.Fprintln(cmd.Stderr, err)
			return 255
		}
	}
	exited := make(chan struct{})
	defer close(exited)
	hangUpOn(cmd, io.Done, exited)
	if err := cmd.Start(); err != nil {
		fmt.Fprintln(cmd.Stderr, err)
		return 255
	}
	if err := cmd.Wait(); err != nil {
		if ee, ok := err.(*exec.ExitError); ok {
			if code := ee.ExitCode(); code >= 0 {
				return code
			}
			return 255
		}
		fmt.Fprintln(cmd.Stderr, err)
		return 255
	}
	return 0
}
