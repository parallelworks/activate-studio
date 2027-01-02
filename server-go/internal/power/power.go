// Package power says whether the computer runs on its battery, so that
// work a person asked for in the background (reading the remaining pages
// of scanned documents) waits while it does: on a laptop with its charger
// out, on Linux, macOS and Windows alike. Where it cannot tell (a desktop,
// a server, a system it does not know), it says no.
package power

import (
	"os"
	"path/filepath"
	"strings"
	"time"
)

// OnBattery says whether the computer runs on its battery now.
func OnBattery() bool { return onBattery() }

// Every is how often a watch need look: every 30 s on a Mac, where each
// look runs pmset, and every 5 s elsewhere.
func Every() time.Duration { return every }

// sysRoot is where Linux lists its power supplies; a test points it
// elsewhere.
var sysRoot = "/sys/class/power_supply"

// linuxOnBattery: a battery discharging, and no charger (mains, USB)
// online.
func linuxOnBattery() bool {
	dirs, err := os.ReadDir(sysRoot)
	if err != nil {
		return false
	}
	discharging := false
	for _, d := range dirs {
		dir := filepath.Join(sysRoot, d.Name())
		switch read(dir, "type") {
		case "Mains", "USB", "USB_C", "USB_PD":
			if read(dir, "online") == "1" {
				return false
			}
		case "Battery":
			// A device's battery (a mouse's) has scope Device.
			if read(dir, "scope") == "Device" {
				continue
			}
			if read(dir, "status") == "Discharging" {
				discharging = true
			}
		}
	}
	return discharging
}

func read(dir, name string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(b))
}

// pmsetOnBattery reads `pmset -g batt`, whose first line says where the
// power comes from: "Now drawing from 'Battery Power'".
func pmsetOnBattery(out string) bool {
	first, _, _ := strings.Cut(out, "\n")
	return strings.Contains(first, "'Battery Power'")
}
