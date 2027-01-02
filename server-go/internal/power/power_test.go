package power

import (
	"os"
	"path/filepath"
	"testing"
)

func supply(t *testing.T, root, name string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(root, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for f, v := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(v+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// TestLinuxSaysBatteryOnlyWithNoChargerOnline: a laptop's battery
// discharging with its charger out is on battery; with the charger in, a
// desktop with no battery, or only a mouse's battery, it is not.
func TestLinuxSaysBatteryOnlyWithNoChargerOnline(t *testing.T) {
	for _, c := range []struct {
		name string
		make func(root string)
		want bool
	}{
		{"charger out", func(r string) {
			supply(t, r, "AC", map[string]string{"type": "Mains", "online": "0"})
			supply(t, r, "BAT0", map[string]string{"type": "Battery", "status": "Discharging", "scope": "System"})
		}, true},
		{"charger in", func(r string) {
			supply(t, r, "AC", map[string]string{"type": "Mains", "online": "1"})
			supply(t, r, "BAT0", map[string]string{"type": "Battery", "status": "Charging"})
		}, false},
		{"USB-C charger in, battery said discharging", func(r string) {
			supply(t, r, "ucsi", map[string]string{"type": "USB", "online": "1"})
			supply(t, r, "BAT0", map[string]string{"type": "Battery", "status": "Discharging"})
		}, false},
		{"a mouse's battery", func(r string) {
			supply(t, r, "hidpp_battery_0", map[string]string{"type": "Battery", "status": "Discharging", "scope": "Device"})
		}, false},
		{"no supplies", func(string) {}, false},
	} {
		sysRoot = t.TempDir()
		c.make(sysRoot)
		if got := linuxOnBattery(); got != c.want {
			t.Errorf("%s: %v", c.name, got)
		}
	}
	sysRoot = filepath.Join(t.TempDir(), "none")
	if linuxOnBattery() {
		t.Error("no power_supply folder")
	}
}

func TestPmsetSaysWhereThePowerComesFrom(t *testing.T) {
	if !pmsetOnBattery("Now drawing from 'Battery Power'\n -InternalBattery-0 (id=1234)\t80%; discharging; 4:10 remaining present: true\n") {
		t.Error("battery")
	}
	if pmsetOnBattery("Now drawing from 'AC Power'\n -InternalBattery-0 (id=1234)\t100%; charged; 0:00 remaining present: true\n") {
		t.Error("AC")
	}
}
