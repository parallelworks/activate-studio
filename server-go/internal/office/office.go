// Package office readies a document of a library for LibreOffice, which
// loads what a document names: pictures, sheets, sections and templates
// kept in other files, by path or by address. Two things keep it to the
// document:
//
//   - It is given a copy with every address taken out that is not of a part
//     of the document itself or the target of a plain hyperlink (Clean).
//     The copy is a package written anew from the parts read; a part that
//     is of no known kind is left out, and a document that cannot be read
//     is not converted.
//   - It runs with a profile made for that one run, in a folder only this
//     account may open, whose settings refuse links to other files, macros
//     and the network (settings).
//
// The Word, Excel and PowerPoint formats from before 2007 are not packages
// and are handed over as they are. So they are converted only where nobody
// signs in (shared.go), by a LibreOffice that has those settings, with
// active content turned off too. RTF, HTML and XML files under an Office
// name are never handed over.
package office

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"sync"
	"time"

	"github.com/parallelworks/activate-studio/server-go/internal/extract/cfb"
)

// Refused is a document that is not converted: why, as the person who
// opened it reads it, and as a library's card gives the reason it has no
// text.
type Refused struct{ Why, Reason string }

func (r *Refused) Error() string { return r.Why }

var (
	errRTF    = &Refused{"This is an RTF file, which the Studio does not convert, so its pages are not shown. Save it as .docx to see them.", "RTF, which the Studio does not convert"}
	errNotDoc = &Refused{"This file is not an Office document, whatever its name, so its pages are not shown.", "not an Office document, whatever its name"}
	errOld    = &Refused{"The LibreOffice here is too old, or is installed in a way the Studio cannot check, to convert Word, Excel and PowerPoint files from before 2007 safely, so this file's pages are not shown. Save it as .docx, .xlsx or .pptx, or update LibreOffice.", "a format from before 2007, which the LibreOffice here is not known to convert safely"}
	errLocked = &Refused{"This document is password protected, so its pages are not shown.", "password protected"}
)

// Kind is what a file is by its first bytes.
type Kind int

const (
	Other Kind = iota
	Package
	Compound // the formats from before 2007
	RTF
	HTML
)

// HeadSize is how many first bytes KindOf looks at.
const HeadSize = 1024

// KindOf is the kind of the file that begins with head.
func KindOf(head []byte) Kind {
	switch {
	case bytes.HasPrefix(head, []byte("PK\x03\x04")):
		return Package
	case bytes.HasPrefix(head, []byte("\xD0\xCF\x11\xE0\xA1\xB1\x1A\xE1")):
		return Compound
	}
	s := strings.ToLower(strings.TrimLeft(string(bytes.TrimPrefix(head, []byte("\xEF\xBB\xBF"))), " \t\r\n"))
	switch {
	case strings.HasPrefix(s, "{\\rt"):
		return RTF
	case strings.HasPrefix(s, "<") && (strings.Contains(s, "<html") || strings.Contains(s, "<!doctype html")):
		return HTML
	}
	return Other
}

// Head is the first bytes of r for KindOf.
func Head(r io.ReaderAt) []byte {
	b := make([]byte, HeadSize)
	n, _ := r.ReadAt(b, 0)
	return b[:n]
}

// Run is a conversion made ready: Args and Env are soffice's, Done takes
// its folder away.
type Run struct {
	Args []string
	// Env goes after the environment the caller gives the process.
	Env  []string
	dir  string
	to   string
	stem string
}

// Prepare readies the document src, called name, to be converted to the
// format to ("pdf", "docx") by the soffice at bin. The error is a *Refused
// for a document that is not converted.
func Prepare(ctx context.Context, bin, name string, src io.ReaderAt, size int64, to string) (*Run, error) {
	head := Head(src)
	if err := Closed(head); err != nil {
		return nil, err
	}
	kind := KindOf(head)
	switch kind {
	case Package:
	case Compound:
		if err := checkCompound(src, size); err != nil {
			return nil, err
		}
		if !hasSettings(bin) {
			return nil, errOld
		}
	case RTF:
		return nil, errRTF
	default:
		return nil, errNotDoc
	}
	dir, err := os.MkdirTemp("", folderOf) // 0700
	if err != nil {
		return nil, err
	}
	r := &Run{dir: dir, to: to}
	if err := r.fill(ctx, kind, name, src, size); err != nil {
		r.Done()
		return nil, err
	}
	return r, nil
}

func (r *Run) fill(ctx context.Context, kind Kind, name string, src io.ReaderAt, size int64) error {
	user := filepath.Join(r.dir, "profile", "user")
	in, out, home := filepath.Join(r.dir, "in"), filepath.Join(r.dir, "out"), filepath.Join(r.dir, "home")
	for _, d := range []string{user, in, out, home} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(user, "registrymodifications.xcu"), []byte(settings(kind)), 0o600); err != nil {
		return err
	}
	name = filepath.Base(filepath.FromSlash(name))
	r.stem = strings.TrimSuffix(name, filepath.Ext(name))
	at := filepath.Join(in, name)
	f, err := os.OpenFile(at, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if kind == Package {
		err = Clean(ctx, src, size, f)
	} else {
		_, err = io.Copy(f, io.NewSectionReader(src, 0, size))
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return err
	}
	r.Args = []string{"-env:UserInstallation=" + fileURL(filepath.Join(r.dir, "profile")), "--headless", "--convert-to", r.to, "--outdir", out, at}
	r.Env = []string{"HOME=" + home, "TMPDIR=" + home}
	return nil
}

// Out is the file the conversion made, "" for none.
func (r *Run) Out() string {
	out := filepath.Join(r.dir, "out")
	if p := filepath.Join(out, r.stem+"."+r.to); isFile(p) {
		return p
	}
	list, _ := os.ReadDir(out)
	for _, e := range list {
		if strings.EqualFold(filepath.Ext(e.Name()), "."+r.to) && e.Type().IsRegular() {
			return filepath.Join(out, e.Name())
		}
	}
	return ""
}

// Done takes the run's folder away.
func (r *Run) Done() { os.RemoveAll(r.dir) }

func isFile(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.Mode().IsRegular()
}

// fileURL is p as LibreOffice takes a folder.
func fileURL(p string) string {
	p = filepath.ToSlash(p)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p // a Windows drive path
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}

// The settings the copy of an old format depends on.
var needed = []string{"BlockUntrustedRefererLinks", "DisableActiveContent"}

// settings is the profile's settings file for a document of kind: links to
// other files and macros refused, and a proxy that is not there for
// whatever asks for the network. Active content (OLE objects, plugins,
// frames, DDE) is refused in an old format. In a package it stays: charts
// and equations are objects to LibreOffice, and of the rest the copy has
// none.
func settings(kind Kind) string {
	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n" +
		`<oor:items xmlns:oor="http://openoffice.org/2001/registry" xmlns:xs="http://www.w3.org/2001/XMLSchema" xmlns:xsi="http://www.w3.org/2001/XMLSchema-instance">` + "\n")
	set := func(path, prop, value string) {
		fmt.Fprintf(&b, `<item oor:path="%s"><prop oor:name="%s" oor:op="fuse"><value>%s</value></prop></item>`+"\n", path, prop, value)
	}
	const scripting = "/org.openoffice.Office.Common/Security/Scripting"
	for _, p := range needed {
		if kind == Compound || p != "DisableActiveContent" {
			set(scripting, p, "true")
		}
	}
	set(scripting, "DisableMacrosExecution", "true")
	const inet = "/org.openoffice.Inet/Settings"
	set(inet, "ooInetProxyType", "2")
	for _, p := range []string{"HTTP", "HTTPS", "FTP"} {
		set(inet, "ooInet"+p+"ProxyName", "127.0.0.1")
		set(inet, "ooInet"+p+"ProxyPort", "1")
	}
	set(inet, "ooInetNoProxy", "")
	b.WriteString("</oor:items>\n")
	return b.String()
}

var settingsOf struct {
	sync.Mutex
	has map[string]bool // by the registry file's path, size and time
}

// hasSettings says whether the LibreOffice of the soffice at bin has the
// settings needed: their names are in its registry's schema. One whose
// registry is not found beside it counts as without.
func hasSettings(bin string) bool {
	file := registryOf(bin)
	st, err := os.Stat(file)
	if file == "" || err != nil {
		return false
	}
	key := fmt.Sprint(file, st.Size(), st.ModTime().UnixNano())
	settingsOf.Lock()
	defer settingsOf.Unlock()
	if has, ok := settingsOf.has[key]; ok {
		return has
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return false
	}
	has := true
	for _, n := range needed {
		has = has && bytes.Contains(b, []byte(`oor:name="`+n+`"`))
	}
	settingsOf.has = map[string]bool{key: has}
	return has
}

// registryOf is the registry file of the LibreOffice of the soffice at bin,
// "" where it is not found. bin may be a script that starts another, as a
// deployment's is (deploy/workflow.yaml).
func registryOf(bin string) string {
	for range 3 {
		real, err := exec.LookPath(bin)
		if err != nil {
			return ""
		}
		if real, err = filepath.EvalSymlinks(real); err != nil {
			return ""
		}
		top := filepath.Dir(filepath.Dir(real))
		at := filepath.Join(top, "share", "registry", "main.xcd")
		if runtime.GOOS == "darwin" {
			at = filepath.Join(top, "Resources", "registry", "main.xcd")
		}
		if st, err := os.Stat(at); err == nil && st.Mode().IsRegular() {
			return at
		}
		f, err := os.Open(real)
		if err != nil {
			return ""
		}
		head := Head(f)
		f.Close()
		m := startsRe.FindSubmatch(head)
		if !bytes.HasPrefix(head, []byte("#!")) || m == nil {
			return ""
		}
		bin = string(m[1])
	}
	return ""
}

// startsRe is the line of a script that starts the soffice it stands for.
var startsRe = regexp.MustCompile(`(?m)^\s*exec\s+["']?(/[^"'\n$]*/soffice)["']?\s`)

// checkCompound refuses a compound file that is no document of Word, Excel
// or PowerPoint, and one that holds an encrypted package, which some
// LibreOffice opens by a password every spreadsheet program knows.
func checkCompound(src io.ReaderAt, size int64) error {
	f, err := cfb.Open(src, size)
	if err != nil {
		return errDamaged
	}
	if f.Has("EncryptedPackage") {
		return errLocked
	}
	for _, n := range []string{"WordDocument", "Workbook", "Book", "PowerPoint Document"} {
		if f.Has(n) {
			return nil
		}
	}
	return errNotDoc
}

// Timeout is how long one conversion may take.
const Timeout = 180 * time.Second
