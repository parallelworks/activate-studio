package main

import (
	"testing"

	"golang.org/x/sys/windows/registry"
)

// The values as Settings, Network & internet, Proxy writes them, read from a
// key of the test's own rather than the user's Internet Settings, which the
// computer running the test uses.
func TestReadProxyKey(t *testing.T) {
	path := `Software\ActivateStudioTest\Internet Settings`
	k, _, err := registry.CreateKey(registry.CURRENT_USER, path, registry.ALL_ACCESS)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		k.Close()
		_ = registry.DeleteKey(registry.CURRENT_USER, path)
		_ = registry.DeleteKey(registry.CURRENT_USER, `Software\ActivateStudioTest`)
	})
	if _, ok := readProxyKey(registry.CURRENT_USER, `Software\ActivateStudioTest\none`); ok {
		t.Error("read a key that is not there")
	}
	if sp, ok := readProxyKey(registry.CURRENT_USER, path); !ok || sp != (systemProxy{}) {
		t.Errorf("empty key: %+v %v", sp, ok)
	}
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(k.SetDWordValue("ProxyEnable", 1))
	must(k.SetStringValue("ProxyServer", "proxy.test:3128"))
	must(k.SetStringValue("ProxyOverride", "*.corp.test;<local>"))
	must(k.SetStringValue("AutoConfigURL", "http://wpad.test/proxy.pac"))
	sp, ok := readProxyKey(registry.CURRENT_USER, path)
	want := systemProxy{HTTPS: "http://proxy.test:3128", HTTP: "http://proxy.test:3128", NoProxy: "localhost,127.0.0.1,::1,.corp.test", PAC: "http://wpad.test/proxy.pac", Local: true}
	if !ok || sp != want {
		t.Errorf("%+v, want %+v", sp, want)
	}
	must(k.SetDWordValue("ProxyEnable", 0))
	if sp, _ := readProxyKey(registry.CURRENT_USER, path); sp != (systemProxy{PAC: want.PAC}) {
		t.Errorf("turned off: %+v", sp)
	}
}
