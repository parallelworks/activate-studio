//go:build ignore

// pe_check: the DLLs each Windows program and library in the app imports,
// and whether the app carries them, as macho_check.py and elf_check.py do for
// the other apps. Windows looks for a program's DLLs in the program's own
// folder first, and the app's programs carry theirs there: GUFI's and
// tesseract's Cygwin DLLs in gufi\bin and ocr\bin, the ONNX runtime beside
// studio-server.exe.
//
// Usage: go run pe_check.go [-gui NAME]... [-search DIR=ALSO]... APP
//
// -search names a folder whose programs also find DLLs in another, as
// gufi\extras\sh.exe finds Cygwin's in gufi\bin, which the server puts on
// the PATH of what GUFI runs. A DLL that is in neither the importer's folder
// (or those) nor Windows is missing: one
// the build makes or copies (cyg*, lib*, onnxruntime*, or a name found
// elsewhere in the app). Microsoft's Visual C++ runtime (msvcp140,
// vcruntime140*) is listed apart, since Windows does not always have it.
// Any other import is taken as Windows' own and listed. Each program named
// with -gui must be a GUI program (no console window); every other .exe must
// be a console one. The exit status is 1 when a check fails.
package main

import (
	"debug/pe"
	"flag"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

type names []string

func (n *names) String() string     { return strings.Join(*n, ",") }
func (n *names) Set(v string) error { *n = append(*n, v); return nil }

func main() {
	var gui, search, x64 names
	var machineName string
	flag.StringVar(&machineName, "machine", "amd64", "the machine every program must be for: amd64 or arm64")
	flag.Var(&x64, "x64", "DIR: programs in DIR may be x64, which ARM64 Windows runs emulated (repeatable)")
	flag.Var(&gui, "gui", "a program that must use the GUI subsystem (repeatable)")
	flag.Var(&search, "search", "DIR=ALSO: programs in DIR also find DLLs in ALSO (repeatable)")
	flag.Parse()
	wantMachine := uint16(pe.IMAGE_FILE_MACHINE_AMD64)
	switch machineName {
	case "amd64":
	case "arm64":
		wantMachine = pe.IMAGE_FILE_MACHINE_ARM64
	default:
		fmt.Fprintf(os.Stderr, "pe_check: -machine is amd64 or arm64, not %q\n", machineName)
		os.Exit(2)
	}
	if flag.NArg() != 1 {
		fmt.Fprintln(os.Stderr, "usage: go run pe_check.go [-gui NAME]... [-search DIR=ALSO]... APP")
		os.Exit(2)
	}
	root := flag.Arg(0)
	also := map[string][]string{} // a folder: the other folders its programs find DLLs in
	for _, s := range search {
		dir, other, ok := strings.Cut(s, "=")
		if !ok {
			fmt.Fprintln(os.Stderr, "pe_check: -search takes DIR=ALSO")
			os.Exit(2)
		}
		d := filepath.Join(root, filepath.FromSlash(dir))
		also[d] = append(also[d], filepath.Join(root, filepath.FromSlash(other)))
	}
	var files []string
	inApp := map[string][]string{} // a DLL's lowercase name: the folders that hold it
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		ext := strings.ToLower(filepath.Ext(p))
		if ext == ".exe" || ext == ".dll" {
			files = append(files, p)
		}
		if ext == ".dll" {
			k := strings.ToLower(d.Name())
			inApp[k] = append(inApp[k], filepath.Dir(p))
		}
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	failed := false
	imports := 0
	vc := map[string][]string{}
	system := map[string]bool{}
	for _, f := range files {
		rel, _ := filepath.Rel(root, f)
		rel = filepath.ToSlash(rel)
		file, err := pe.Open(f)
		if err != nil {
			fmt.Printf("FAIL %s: not a Windows program or library: %v\n", rel, err)
			failed = true
			continue
		}
		// debug/pe's ImportedLibraries returns nothing; each imported symbol
		// is "name:DLL".
		syms, err := file.ImportedSymbols()
		var libs []string
		for _, s := range syms {
			if i := strings.LastIndexByte(s, ':'); i >= 0 && !slices.Contains(libs, s[i+1:]) {
				libs = append(libs, s[i+1:])
			}
		}
		imports += len(libs)
		subsystem := uint16(0)
		machine := file.Machine
		if oh, ok := file.OptionalHeader.(*pe.OptionalHeader64); ok {
			subsystem = oh.Subsystem
		}
		file.Close()
		if err != nil {
			fmt.Printf("FAIL %s: imports unreadable: %v\n", rel, err)
			failed = true
			continue
		}
		mayX64 := slices.ContainsFunc(x64, func(d string) bool {
			return strings.HasPrefix(rel, strings.TrimSuffix(d, "/")+"/")
		})
		if machine != wantMachine && !(mayX64 && machine == pe.IMAGE_FILE_MACHINE_AMD64) {
			fmt.Printf("FAIL %s: machine %#x, not %s\n", rel, machine, machineName)
			failed = true
		}
		if strings.EqualFold(filepath.Ext(f), ".exe") {
			wantGUI := slices.Contains(gui, rel)
			isGUI := subsystem == pe.IMAGE_SUBSYSTEM_WINDOWS_GUI
			if wantGUI != isGUI {
				fmt.Printf("FAIL %s: subsystem %d (GUI %v, want GUI %v)\n", rel, subsystem, isGUI, wantGUI)
				failed = true
			}
		}
		dirs := append([]string{filepath.Dir(f)}, also[filepath.Dir(f)]...)
		for _, lib := range libs {
			k := strings.ToLower(lib)
			if slices.ContainsFunc(dirs, func(d string) bool { return slices.Contains(inApp[k], d) }) {
				continue
			}
			switch {
			case k == "msvcp140.dll" || strings.HasPrefix(k, "vcruntime140") || strings.HasPrefix(k, "msvcp140_"):
				vc[k] = append(vc[k], rel)
			case strings.HasPrefix(k, "cyg") || strings.HasPrefix(k, "lib") || strings.HasPrefix(k, "onnxruntime") || len(inApp[k]) > 0:
				fmt.Printf("FAIL %s: needs %s, which is not in its folder\n", rel, lib)
				failed = true
			default:
				system[k] = true
			}
		}
	}
	fmt.Printf("%d programs and libraries checked, %d imports\n", len(files), imports)
	if imports == 0 {
		// Every Windows program imports at least kernel32.dll.
		fmt.Println("FAIL no imports were read")
		failed = true
	}
	for _, k := range slices.Sorted(maps.Keys(vc)) {
		fmt.Printf("Visual C++ runtime: %s, for %s\n", k, strings.Join(vc[k], ", "))
	}
	fmt.Printf("from Windows: %s\n", strings.Join(slices.Sorted(maps.Keys(system)), " "))
	if failed {
		os.Exit(1)
	}
}
