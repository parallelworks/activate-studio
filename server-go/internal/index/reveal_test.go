package index

import "testing"

// Explorer reads /select, then the path in quotes, a space in it or not.
func TestExplorerSelect(t *testing.T) {
	if got, want := explorerSelect(`C:\Users\A Person\AppData\Local\ACTIVATE Studio\logs\index.log`),
		`explorer.exe /select,"C:\Users\A Person\AppData\Local\ACTIVATE Studio\logs\index.log"`; got != want {
		t.Errorf("%s, want %s", got, want)
	}
}
