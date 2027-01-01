// pw-stand is a stand-in for the pw CLI, for tests only (internal/pwstand
// says what it holds to). The release builds name the programs they ship,
// and this is not one of them.
//
//	pw-stand ...                   as pw, with PWSTAND_CONFIG naming the
//	                               platform's JSON, or PWSTAND_BROKER the
//	                               socket of a broker that runs the call
//	pw-stand serve SOCKET CONFIG [GID]
//	                               the broker (root): logs each key's account
//	                               in as its own user on this machine
//	pw-stand keygen PRIV PUB       a key pair for the run's sign-in tokens
//	pw-stand jwks ADDR PUB         serves the JWKS a Studio verifies them with
//	pw-stand mint PRIV USER [TTL]  a sign-in token (issuer stand-issuer,
//	                               audience stand-studio; TTL like 1h, -1h)
//	pw-stand platform ADDR CONFIG  the platform's HTTP API (models, pw code
//	                               machines and the relay to their daemons)
//	pw-stand session-proxy ADDR UPSTREAM CONFIG PRIV PREFIX
//	                               the session proxy in front of a Studio
//	pw-stand signin-token USER TTL a machine's pw sign-in token (TTL -1h:
//	                               expired)
//	PWSTAND_MACHINE=1 pw-stand ... pw as a person on a machine: pw auth,
//	                               pw code daemon and pw code mcp
//	pw-stand code-daemon           pw code's daemon (the machine's pw starts it)
//
// The key is PW_API_KEY, as for the pw CLI.
package main

import (
	"fmt"
	"os"
	"strconv"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/pwstand"
)

func main() {
	args := os.Args[1:]
	if len(args) >= 3 && args[0] == "serve" {
		gid := -1
		if len(args) > 3 {
			gid, _ = strconv.Atoi(args[3])
		}
		if err := pwstand.Serve(args[1], args[2], gid); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(2)
		}
		return
	}
	if bed(args) {
		return
	}
	switch {
	case len(args) == 3 && args[0] == "signin-token":
		d, err := time.ParseDuration(args[2])
		exitOn(err)
		fmt.Println(pwstand.SignInToken(args[1], time.Now().Add(d)))
		return
	case len(args) == 3 && args[0] == "keygen":
		exitOn(pwstand.Keygen(args[1], args[2]))
		return
	case len(args) == 3 && args[0] == "jwks":
		exitOn(pwstand.ServeJWKS(args[1], args[2]))
		return
	case len(args) >= 3 && args[0] == "mint":
		ttl := time.Hour
		if len(args) > 3 {
			d, err := time.ParseDuration(args[3])
			exitOn(err)
			ttl = d
		}
		t, err := pwstand.Mint(args[1], args[2], "stand-issuer", "stand-studio", ttl)
		exitOn(err)
		fmt.Println(t)
		return
	}
	key := os.Getenv("PW_API_KEY")
	if sock := os.Getenv("PWSTAND_BROKER"); sock != "" {
		os.Exit(pwstand.Client(sock, args, key))
	}
	path := os.Getenv("PWSTAND_CONFIG")
	if path == "" {
		fmt.Fprintln(os.Stderr, "pw-stand: set PWSTAND_CONFIG or PWSTAND_BROKER")
		os.Exit(2)
	}
	cfg, err := pwstand.Load(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	os.Exit(cfg.Run(args, key, pwstand.Stdio{In: os.Stdin, Out: os.Stdout, Err: os.Stderr}))
}

func exitOn(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}
