//go:build !windows

package remote

import (
	"context"
	"strings"
	"testing"
	"time"
)

// The computer refused the sign-in, and that is kept: searches of its
// libraries are told so. The person signs in again in the Studio's
// terminal (their own ssh to it, over the shared connection), and it goes
// through: that is proof the computer takes them, so the kept refusal is
// cleared, and the Studio's own next call goes through without a Check.
func TestASignInInTheTerminalClearsAKeptRefusal(t *testing.T) {
	s := startSSHD(t)
	s.refuse(true)
	if _, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "x"}, 20*time.Second, nil); err == nil || !SignInText(err.Error()) {
		t.Fatalf("the refused call: %v", err)
	}
	if err := s.p.MayTry(Auto(context.Background()), s.site, ""); err == nil {
		t.Fatal("the refusal is not kept")
	}
	s.refuse(false)
	ctx, cancel := context.WithCancel(context.Background())
	watched := make(chan struct{})
	go func() { s.p.WatchSignIn(ctx, s.site); close(watched) }()
	defer func() { cancel(); <-watched }()
	cmd, err := s.p.InteractiveCommand(s.site, "", "")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = strings.NewReader("sleep 20\n")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { cmd.Process.Kill(); cmd.Wait() })
	var left error
	for i := 0; i < 100; i++ {
		if left = s.p.MayTry(Auto(context.Background()), s.site, ""); left == nil {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	if left != nil {
		t.Fatalf("after the terminal's sign-in the Studio's own calls are still told: %v", left)
	}
	r, err := s.p.RunOnce(Auto(context.Background()), s.site, "", []string{"echo", "y"}, 20*time.Second, nil)
	if err != nil || strings.TrimSpace(r.Stdout) != "y" {
		t.Fatalf("the Studio's own call: %+v %v", r, err)
	}
}

// A terminal that finds no sign-in (the refusal stands) clears nothing.
func TestARefusedSignInInTheTerminalClearsNothing(t *testing.T) {
	s := startSSHD(t)
	s.refuse(true)
	if _, err := s.p.RunOnce(press(), s.site, "", []string{"echo", "x"}, 20*time.Second, nil); err == nil {
		t.Fatal("the refused call answered")
	}
	ctx, cancel := context.WithCancel(context.Background())
	watched := make(chan struct{})
	go func() { s.p.WatchSignIn(ctx, s.site); close(watched) }()
	defer func() { cancel(); <-watched }()
	cmd, err := s.p.InteractiveCommand(s.site, "", "")
	if err != nil {
		t.Fatal(err)
	}
	cmd.Stdin = strings.NewReader("")
	cmd.Run()
	time.Sleep(1500 * time.Millisecond)
	if err := s.p.MayTry(Auto(context.Background()), s.site, ""); err == nil {
		t.Fatal("a refused terminal cleared the kept refusal")
	}
}
