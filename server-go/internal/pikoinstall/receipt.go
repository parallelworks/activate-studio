package pikoinstall

import (
	"encoding/json"
	"os"
	"path/filepath"
	"time"
)

// Receipt is what an install of the Studio's put where. Remove takes away
// only what it names, and only while the pw in use is that file: a pw the
// person installed themselves is never the Studio's to remove.
type Receipt struct {
	PW string `json:"pw"`
	// Piko is the piko link made beside pw, where one was made.
	Piko string `json:"piko,omitempty"`
	// PathFile is the start file the Studio's PATH line went in, spelled
	// out, where the line was added.
	PathFile string    `json:"pathFile,omitempty"`
	Version  string    `json:"version,omitempty"`
	At       time.Time `json:"at"`
}

// installReceiptFile is where the receipt is kept: the Studio's own state folder.
func (m *Module) installReceiptFile() string {
	if m.ReceiptFile != "" {
		return m.ReceiptFile
	}
	if m.A != nil && m.A.Cfg.IndexBase != "" {
		return filepath.Join(m.A.Cfg.IndexBase, "piko-install.json")
	}
	return ""
}

// receipt is the kept receipt, or nil.
func (m *Module) receipt() *Receipt {
	f := m.installReceiptFile()
	if f == "" {
		return nil
	}
	b, err := os.ReadFile(f)
	if err != nil {
		return nil
	}
	var r Receipt
	if json.Unmarshal(b, &r) != nil || !filepath.IsAbs(r.PW) {
		return nil
	}
	return &r
}

// keepReceipt writes r in one move, readable by this account only.
func (m *Module) keepReceipt(r Receipt) error {
	f := m.installReceiptFile()
	if f == "" {
		return nil
	}
	b, err := json.MarshalIndent(r, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(f), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f), ".piko-install-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	if _, err := tmp.Write(append(b, '\n')); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f)
}

func (m *Module) forgetReceipt() {
	if f := m.installReceiptFile(); f != "" {
		os.Remove(f)
	}
}

// ours is whether found, the pw in use, is the one the Studio installed:
// the plain file at the place its install put pw. pw upgrade replaces that
// file in one move, so it stays the Studio's after an update; a link put
// there since, or a pw anywhere else, never is.
func (m *Module) ours(found string) (*Receipt, bool) {
	r := m.receipt()
	if r == nil || found == "" || filepath.Clean(found) != filepath.Clean(r.PW) {
		return nil, false
	}
	if _, plain := statRegular(r.PW); !plain {
		return nil, false
	}
	return r, true
}
