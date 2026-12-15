package main

import "testing"

func TestWininetProxy(t *testing.T) {
	for _, c := range []struct {
		name                     string
		enabled                  bool
		server, override, pac    string
		https, http, noProxy, pa string
	}{
		{name: "off", enabled: false, server: "proxy:8080"},
		{name: "off, PAC", enabled: false, server: "proxy:8080", pac: "http://wpad/proxy.pac", pa: "http://wpad/proxy.pac"},
		{name: "one for all", enabled: true, server: "proxy.corp:8080",
			https: "http://proxy.corp:8080", http: "http://proxy.corp:8080", noProxy: "localhost,127.0.0.1,::1"},
		{name: "per protocol", enabled: true, server: "http=web:80;https=secure:443;ftp=f:21;socks=s:1080",
			https: "http://secure:443", http: "http://web:80", noProxy: "localhost,127.0.0.1,::1"},
		{name: "socks only", enabled: true, server: "socks=s:1080"},
		{name: "scheme kept", enabled: true, server: "https=https://secure:443",
			https: "https://secure:443", noProxy: "localhost,127.0.0.1,::1"},
		{name: "exceptions", enabled: true, server: "p:3128", override: "*.corp.example; intranet ;<local>;10.*;192.168.1.*;172.16.*.*;*;a*b;1.2.3.4.*",
			https: "http://p:3128", http: "http://p:3128",
			noProxy: "localhost,127.0.0.1,::1,.corp.example,intranet,10.0.0.0/8,192.168.1.0/24,172.16.0.0/16,*"},
		{name: "trailing separator", enabled: true, server: "p:3128;", https: "http://p:3128", http: "http://p:3128", noProxy: "localhost,127.0.0.1,::1"},
	} {
		got := wininetProxy(c.enabled, c.server, c.override, c.pac)
		want := systemProxy{HTTPS: c.https, HTTP: c.http, NoProxy: c.noProxy, PAC: c.pa}
		if got != want {
			t.Errorf("%s: %+v, want %+v", c.name, got, want)
		}
	}
}

func TestApplySystemProxy(t *testing.T) {
	sp := systemProxy{HTTPS: "http://p:3128", HTTP: "http://p:3128", NoProxy: "localhost,127.0.0.1,::1,.corp", PAC: "http://wpad/x.pac"}

	e := newEnvList("windows", []string{"Path=C:\\Windows"})
	if pac := applySystemProxy(e, sp); pac != sp.PAC {
		t.Errorf("PAC %q", pac)
	}
	for k, v := range map[string]string{"HTTPS_PROXY": sp.HTTPS, "HTTP_PROXY": sp.HTTP, "NO_PROXY": sp.NoProxy} {
		if got, _ := e.get(k); got != v {
			t.Errorf("%s=%q, want %q", k, got, v)
		}
	}

	// A proxy of the person's own, in studio.env or the environment, in
	// either spelling, wins; the system's is not consulted at all.
	for _, own := range []string{"HTTPS_PROXY=http://mine:1", "https_proxy=http://mine:1", "HTTP_PROXY=http://mine:1", "http_proxy=http://mine:1"} {
		e := newEnvList("linux", []string{own})
		if pac := applySystemProxy(e, sp); pac != "" {
			t.Errorf("%s: PAC %q", own, pac)
		}
		if v, ok := e.get("NO_PROXY"); ok {
			t.Errorf("%s: NO_PROXY=%q", own, v)
		}
		if len(e.list()) != 1 {
			t.Errorf("%s: %q", own, e.list())
		}
	}

	// A NO_PROXY of the person's own stays.
	e = newEnvList("windows", []string{"no_proxy=.mine"})
	applySystemProxy(e, sp)
	if v, _ := e.get("NO_PROXY"); v != ".mine" {
		t.Errorf("NO_PROXY=%q", v)
	}
	if v, _ := e.get("HTTPS_PROXY"); v != sp.HTTPS {
		t.Errorf("HTTPS_PROXY=%q", v)
	}

	// Nothing set on the desktop: nothing given.
	e = newEnvList("windows", nil)
	if pac := applySystemProxy(e, systemProxy{}); pac != "" || len(e.list()) != 0 {
		t.Errorf("%q %q", pac, e.list())
	}
}
