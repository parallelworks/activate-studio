package main

import "golang.org/x/sys/windows/registry"

const internetSettings = `Software\Microsoft\Windows\CurrentVersion\Internet Settings`

// readSystemProxy reads the desktop's proxy from the registry: the user's own
// setting, or the computer's where a policy makes the setting per computer
// (ProxySettingsPerUser = 0).
func readSystemProxy() (systemProxy, bool) {
	root := registry.CURRENT_USER
	if k, err := registry.OpenKey(registry.LOCAL_MACHINE, `SOFTWARE\Policies\Microsoft\Windows\CurrentVersion\Internet Settings`, registry.QUERY_VALUE); err == nil {
		if v, _, err := k.GetIntegerValue("ProxySettingsPerUser"); err == nil && v == 0 {
			root = registry.LOCAL_MACHINE
		}
		k.Close()
	}
	return readProxyKey(root, internetSettings)
}

// readProxyKey reads WinINet's proxy values from a key of the Internet
// Settings shape.
func readProxyKey(root registry.Key, path string) (systemProxy, bool) {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return systemProxy{}, false
	}
	defer k.Close()
	enable, _, _ := k.GetIntegerValue("ProxyEnable")
	server, _, _ := k.GetStringValue("ProxyServer")
	override, _, _ := k.GetStringValue("ProxyOverride")
	pac, _, _ := k.GetStringValue("AutoConfigURL")
	return wininetProxy(enable != 0, server, override, pac), true
}
