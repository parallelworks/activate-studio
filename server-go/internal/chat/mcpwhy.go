package chat

import (
	"net/url"
	"strconv"
	"strings"
)

// Why the Studio's tools could not be set up or reached on a machine, in
// one place, beside the sign-in message (pwcode.SignInMessage). The
// machine reaches the Studio with curl, through ACTIVATE's session proxy,
// with its own pw sign-in: the paste command (bridgeFetch), the setup
// script it fetches (bridgeScript), the entry's shim at run time
// (bridgeShim), Set up for me over pw ssh (bridgeInstall) and the Studio's
// own look at whether the machine reaches it (mcpreach.go) all say these
// words. The shell ones are made from the same table, with $h for the
// Studio's host and $hp for its host and port.

// curlReason is what curl's exit codes say, with $h and $hp to fill.
type curlReason struct {
	codes []int
	text  string
}

// tlsWhy is the TLS failure: curl's exit codes 35, 60 and the like.
const tlsWhy = "This machine cannot open a secure connection to $h (TLS failed). Likely causes: its curl and OpenSSL are too old for the TLS versions or ciphers $h offers; it does not trust $h's certificate (its CA bundle, or a proxy that inspects TLS); or $h asks for a client certificate. To see which, run on this machine: openssl s_client -connect $hp"

var curlReasons = []curlReason{
	{[]int{5}, "curl here could not resolve the proxy it is set to use (https_proxy, HTTPS_PROXY or all_proxy)"},
	{[]int{6}, "This machine cannot resolve $h (DNS)"},
	{[]int{7}, "This machine cannot connect to $h: the connection was refused or there is no route to it (a firewall, or a proxy this machine needs)"},
	{[]int{28}, "The connection to $h timed out (a firewall that drops it, or a proxy this machine needs)"},
	{[]int{35, 51, 53, 54, 58, 59, 60, 64, 66, 77, 80, 82, 83, 90, 91}, tlsWhy},
	{[]int{52, 55, 56}, closedWhy},
}

// closedWhy is a connection closed with no answer. curl's 56 and 55 are a
// TLS failure when their message says so: TLS 1.3 refuses a missing client
// certificate after the handshake, as a failure to receive (56), or to
// send where curl writes its request before it reads the refusal (55).
const closedWhy = "The connection to $h closed with no answer (a proxy or firewall in between)"

// tlsSaid says curl's message is about TLS.
func tlsSaid(msg string) bool {
	m := strings.ToLower(msg)
	return strings.Contains(m, "ssl") || strings.Contains(m, "tls") || strings.Contains(m, "alert")
}

// curlOther is what any other exit code says.
const curlOther = "curl here could not reach $h"

// The Studio's answers, as the machine gets them.
const (
	why401 = "ACTIVATE did not take this machine's pw sign-in for the Studio (HTTP 401): it may have expired or been revoked. Sign pw in again here (pw auth), then try again."
	why403 = "ACTIVATE refused this machine's pw sign-in for the Studio (HTTP 403): pw here is signed in as someone who may not open this Studio. Sign pw in here as yourself (pw auth), then try again."
	// whyNoPW and whyNoCurl: what is missing on the machine.
	whyNoPW   = "pw is not installed on this machine, or not on the PATH, and the Studio's tools need its sign-in. Install the pw CLI here, then try again."
	whyNoCurl = "curl is not installed on this machine, and the Studio's tools are reached with it. Install curl here, then try again."
	// whyNoToken is a shim whose pw gave no token at run time: no host is
	// known there, so it names none.
	whyNoToken = "pw on this machine is not signed in to ACTIVATE, so the Studio's tools cannot be reached from here. Sign it in: in a terminal here run pw auth with your ACTIVATE host, or pw auth --with-api-key and paste a key. Then start a new session."
)

// The paste command's own words (bridgeFetchScript), short, since they
// are in the line itself; the offer beside it says more (bridgeOfferT.
// Reach). $2 is the platform host, $h the Studio's host, $cu the curl used,
// $x curl's exit code and $s the HTTP status.
const (
	fetchNoSignIn = "pw here is missing or not signed in to ACTIVATE. $r"
	fetchCase     = `127:*)w="curl is not installed here.";;` +
		`35:*|5[134689]:*|6[046]:*|77:*|8[023]:*|9[01]:*)w="this machine cannot open a secure connection to $h (TLS, curl exit $x).";;` +
		`0:40[13])w="ACTIVATE refused the pw sign-in here (HTTP $s). $r";;` +
		`0:409)w=$(cat "$f");;` +
		`*)w="no answer from $h (curl exit $x, HTTP $s).";;`
)

// Which curl the Studio runs on a machine: /usr/bin/curl where it is there
// and runnable, else the first on the PATH. A curl earlier on a person's
// PATH (conda, an environment module, spack) often brings an older OpenSSL
// and a CA bundle of its own without the site's roots, where the system's
// curl reaches the Studio. Each script sets cu with pickCurl.
const pickCurl = `cu=/usr/bin/curl;[ -x $cu ]||cu=curl`

// curlTLS is the TLS library in curl's version line (curl -V's first),
// such as OpenSSL/1.1.1k, as a grep that prints it.
const curlTLS = `grep -oE "[A-Za-z-]*(SSL|TLS|NSS)/[^ ]+"|head -n1`

// curlUsedSh is a shell function, cw, that prints which curl was used ($cu)
// and its TLS library, and which other curl on the PATH was passed over,
// or that there is no /usr/bin/curl: what a curl failure says after why.
// It holds no ${...}, which pw code would read as its own.
const curlUsedSh = `cw() { v=$("$cu" -V 2>/dev/null|head -n1|` + curlTLS + `); [ -n "$v" ] || v="its TLS library unknown"; q=$(command -v "$cu"); o=$(command -v curl); k=; if [ "$cu" = curl ]; then k=", as there is no /usr/bin/curl"; elif [ -n "$o" ] && [ "$o" != "$cu" ]; then k="; $o, first on the PATH, was passed over"; fi; printf 'The curl used: %s, %s%s.' "$q" "$v" "$k"; }`

// curlUsed is cw's words, from what the reach probe printed: the curl it
// used, its TLS library and the first curl on the PATH.
func curlUsed(used, tls, onPath string) string {
	if used == "" {
		return ""
	}
	if tls == "" {
		tls = "its TLS library unknown"
	}
	k := ""
	switch {
	case used != "/usr/bin/curl":
		k = ", as there is no /usr/bin/curl"
	case onPath != "" && onPath != used:
		k = "; " + onPath + ", first on the PATH, was passed over"
	}
	return "The curl used: " + used + ", " + tls + k + "."
}

// curlWhy is what curl's exit code x, with its message msg, says of host
// (host[:port]).
func curlWhy(x int, msg, host string) string {
	if (x == 55 || x == 56) && tlsSaid(msg) {
		return fillHost(tlsWhy, host)
	}
	text := curlOther
	for _, r := range curlReasons {
		for _, c := range r.codes {
			if c == x {
				text = r.text
			}
		}
	}
	return fillHost(text, host)
}

// fillHost puts host in $h and its host:port in $hp.
func fillHost(text, host string) string {
	hp := host
	if !strings.Contains(host, ":") {
		hp = host + ":443"
	}
	return strings.ReplaceAll(strings.ReplaceAll(text, "$hp", hp), "$h", host)
}

// curlCase is a shell case on $x (curl's exit code) and $e (its message)
// that sets w to what they say, with $h and $hp from the shell, as curlWhy
// does. The texts hold no double quote, backslash or $ but $h and $hp.
func curlCase() string {
	var b strings.Builder
	b.WriteString(`case "$x" in 55|56) case "$e" in *[Ss][Ss][Ll]*|*[Tt][Ll][Ss]*|*alert*) w="` + tlsWhy + `" ;; *) w="` + closedWhy + `" ;; esac ;; `)
	for _, r := range curlReasons {
		codes := make([]string, len(r.codes))
		for i, c := range r.codes {
			codes[i] = strconv.Itoa(c)
		}
		b.WriteString(strings.Join(codes, "|") + `) w="` + r.text + `" ;; `)
	}
	b.WriteString(`*) w="` + curlOther + `" ;; esac`)
	return b.String()
}

// hostOf is the host[:port] of a URL.
func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Host
}

// authHost is the platform host pw auth takes for this deployment.
func (m *Module) authHost() string {
	if m.pf != nil {
		if h := hostOf(m.pf.Origin()); h != "" {
			return h
		}
	}
	if s := pwSites(); s != nil {
		return s.Daemon.PlatformHost()
	}
	return ""
}
