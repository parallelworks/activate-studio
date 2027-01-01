package index

import "testing"

// Settings, Indexing on Windows: LibreOffice's winget package where winget
// is, nothing for a tool with no package of its maker's, or without winget.
func TestInstallCommandOnWindows(t *testing.T) {
	if c := installCommand("libreoffice", "", false, true); c == nil || *c != "winget install --id TheDocumentFoundation.LibreOffice -e" {
		t.Errorf("libreoffice with winget: %v", c)
	}
	if c := installCommand("libreoffice", "", false, false); c != nil {
		t.Errorf("libreoffice without winget: %q", *c)
	}
	if c := installCommand("poppler", "", true, true); c != nil {
		t.Errorf("poppler: %q", *c)
	}
}
