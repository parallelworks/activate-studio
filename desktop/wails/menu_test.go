package main

import (
	"strings"
	"testing"

	"github.com/wailsapp/wails/v2/pkg/menu"
	"github.com/wailsapp/wails/v2/pkg/menu/keys"
)

// The Windows menu bar: its menus and items in order, the shortcuts it
// registers (none for the zoom items, whose keys the page takes), and what
// the zoom items do.
func TestMenuBar(t *testing.T) {
	a := &App{cfg: Config{DataDir: t.TempDir()}}
	a.restoreZoom()
	m := menuBar(a)
	var got []string
	items := map[string]*menu.MenuItem{}
	for _, top := range m.Items {
		if top.SubMenu == nil {
			t.Fatalf("top-level %q is not a menu; Windows shows only menus there", top.Label)
		}
		got = append(got, top.Label+":")
		for _, it := range top.SubMenu.Items {
			if it.Type == menu.SeparatorType {
				got = append(got, "-")
				continue
			}
			name, _, _ := strings.Cut(it.Label, "\t")
			got = append(got, name)
			items[name] = it
		}
	}
	want := []string{
		"File:", "Run Setup…", "-", "Exit",
		"View:", "Reload", "-", "Actual Size", "Zoom In", "Zoom Out", "-", "Full Screen",
		"Help:", "Check for Updates…", "-", "About ACTIVATE Studio",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("menu bar\n got %q\nwant %q", got, want)
	}
	shortcut := func(name string) string {
		if acc := items[name].Accelerator; acc != nil {
			return keys.Stringify(acc, "windows")
		}
		return ""
	}
	for name, want := range map[string]string{"Exit": "Alt+F4", "Reload": "Ctrl+R", "Full Screen": "F11",
		"Actual Size": "", "Zoom In": "", "Zoom Out": ""} {
		if got := shortcut(name); got != want {
			t.Errorf("%s registers %q, want %q", name, got, want)
		}
	}
	for name, key := range map[string]string{"Actual Size": "Ctrl+0", "Zoom In": "Ctrl+=", "Zoom Out": "Ctrl+-"} {
		if _, shown, _ := strings.Cut(items[name].Label, "\t"); shown != key {
			t.Errorf("%s shows %q, want %q", name, shown, key)
		}
	}
	items["Zoom In"].Click(&menu.CallbackData{MenuItem: items["Zoom In"]})
	items["Zoom In"].Click(&menu.CallbackData{MenuItem: items["Zoom In"]})
	if z := a.launchZoom(); z != 1.25 {
		t.Errorf("two Zoom In: %v, want 1.25", z)
	}
	items["Zoom Out"].Click(&menu.CallbackData{MenuItem: items["Zoom Out"]})
	if z := a.launchZoom(); z != 1.1 {
		t.Errorf("Zoom Out: %v, want 1.1", z)
	}
	items["Actual Size"].Click(&menu.CallbackData{MenuItem: items["Actual Size"]})
	if z := a.launchZoom(); z != 1 {
		t.Errorf("Actual Size: %v, want 1", z)
	}
}
