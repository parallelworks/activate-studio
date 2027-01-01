package remote

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os/exec"
	"strconv"
	"time"
)

// What is run only over what is open: something the Studio does by itself
// that is worth no sign-in (removing a staging folder a transfer left,
// internal/transfers), so it never makes one. Over plain ssh with
// connection sharing it rides on the shared master, and ssh is told it
// may not connect by itself (ControlMaster=no, ProxyCommand=false, first,
// so neither the site's options nor ~/.ssh/config can change them): a
// master gone meanwhile fails the call, no key is offered. Elsewhere (pw
// ssh, or logins that share nothing) it goes over a kept session that is
// open and started, never one opened for it.

// ErrNotOpen is what a call over what is open says where nothing is.
var ErrNotOpen = errors.New("no connection open there")

type onlyOpenKey struct{}

// OnlyOpen marks ctx so a kept session is picked only from those open and
// started: none is opened for it (pickNow), and a site reached only by a
// call of its own is not run on.
func OnlyOpen(ctx context.Context) context.Context {
	return context.WithValue(ctx, onlyOpenKey{}, true)
}

func onlyOpen(ctx context.Context) bool { return ctx.Value(onlyOpenKey{}) != nil }

// OverOpen runs argv on site as RunOnce does, only over what is open now;
// where nothing is, it returns ErrNotOpen and starts nothing. input is not
// taken over a kept session: a call with input there is ErrNotOpen.
func (p *Pool) OverOpen(ctx context.Context, site, key string, argv []string, timeout time.Duration, input io.Reader) (Result, error) {
	if sock := p.sockFor(site, ""); sock != "" {
		if !masterLive(sock) {
			return Result{}, ErrNotOpen
		}
		args, err := p.overMasterArgv(site, sock)
		if err != nil {
			return Result{}, err
		}
		cctx, cancel := context.WithTimeout(ctx, timeout)
		defer cancel()
		cmd := exec.CommandContext(cctx, "ssh", append(args, DirectCommand(argv))...)
		var out, errb bytes.Buffer
		cmd.Stdin, cmd.Stdout, cmd.Stderr = input, &out, &errb
		err = cmd.Run()
		res := Result{Code: 0, Raw: out.Bytes(), Stdout: out.String(), Stderr: errb.String()}
		if err != nil {
			var ee *exec.ExitError
			if !errors.As(err, &ee) {
				return res, err
			}
			res.Code = ee.ExitCode()
			if cctx.Err() != nil {
				return res, cctx.Err()
			}
			if res.Code == 255 {
				// ssh's own failure: the master went, or would not take it.
				return res, ErrNotOpen
			}
		}
		return res, nil
	}
	if input != nil || !p.Live(site, key) {
		return Result{}, ErrNotOpen
	}
	return p.run(OnlyOpen(ctx), site, key, argv, nil, timeout)
}

// SubsystemOverOpen is Subsystem over the shared master only: nil and
// ErrNotOpen where it is not up.
func (p *Pool) SubsystemOverOpen(site, name string) (*exec.Cmd, error) {
	sock := p.sockFor(site, "")
	if sock == "" || !masterLive(sock) {
		return nil, ErrNotOpen
	}
	args, err := p.overMasterArgv(site, sock)
	if err != nil {
		return nil, err
	}
	// -s before the destination: the name is the subsystem's.
	n := len(args)
	args = append(args[:n-1:n-1], "-s", args[n-1], name)
	return exec.Command("ssh", args...), nil
}

// overMaster is a site's options for a call over its master: without a
// jump (-J, or -o ProxyJump=), which the master has made already. ssh
// refuses -J beside ProxyCommand ("Cannot specify -J with ProxyCommand",
// 255), which would read as no master at all.
func overMaster(options []string) []string {
	out := make([]string, 0, len(options))
	for i := 0; i < len(options); i++ {
		if i+1 < len(options) && (options[i] == "-J" || options[i] == "-o" && proxyJumpKey.MatchString(options[i+1])) {
			i++
			continue
		}
		out = append(out, options[i])
	}
	return out
}

// overMasterArgv is ssh's arguments for a call over sock's master that
// cannot sign in, up to the destination.
func (p *Pool) overMasterArgv(site, sock string) ([]string, error) {
	h, err := ParseSSHSite(site)
	if err != nil || h == nil {
		return nil, ErrNotOpen
	}
	out := []string{"-T", "-o", "ControlMaster=no", "-o", `ControlPath="` + sock + `"`, "-o", "ProxyCommand=false"}
	out = append(out, overMaster(h.Options)...)
	out = append(out, "-o", "BatchMode=yes")
	if h.Port != 0 {
		out = append(out, "-p", strconv.Itoa(h.Port))
	}
	return append(out, h.Destination), nil
}
