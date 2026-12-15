//go:build ignore

// update_e2e is deploy/windows/test_install.ps1's helper for the update
// check, run with the Go toolchain so the test host needs nothing else:
// nothing here publishes anything. It makes a throwaway signing key, stamps
// a copy of the app as a version, zips it, signs the manifest the way
// deploy/windows/sign_release.sh does, and serves the releases on 127.0.0.1
// in the shape of GitHub's releases API, for the app's update check.
//
//	go run update_e2e.go keygen DIR
//	go run update_e2e.go stamp TREE VERSION PUBFILE
//	go run update_e2e.go zip TREE OUT
//	go run update_e2e.go release DIR PORT TAG ARCHIVE KEY
//	go run update_e2e.go serve DIR PORT
//
// keygen writes DIR/update.key (PKCS#8 PEM) and DIR/update.pub (SPKI PEM).
// stamp makes TREE (an app's folder, "ACTIVATE Studio") VERSION, verifying
// updates with PUBFILE. zip writes TREE as OUT, with the folder's name as the
// archive's one top folder. release puts the archive, a manifest and a
// signature in DIR as release TAG and adds it to the list serve answers;
// CHANNEL=stable|preview puts that channel in the signed manifest,
// RELAUNCH=1 its requiresRelaunch, PRERELEASE=1 marks it a GitHub prerelease.
package main

import (
	"archive/zip"
	"crypto/ed25519"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

func main() {
	if len(os.Args) < 2 {
		usage()
	}
	args := os.Args[2:]
	switch os.Args[1] {
	case "keygen":
		need(args, 1)
		keygen(args[0])
	case "stamp":
		need(args, 3)
		stamp(args[0], args[1], args[2])
	case "zip":
		need(args, 2)
		zipTree(args[0], args[1])
	case "release":
		need(args, 5)
		release(args[0], args[1], args[2], args[3], args[4])
	case "serve":
		need(args, 2)
		serve(args[0], args[1])
	default:
		usage()
	}
}

func usage() {
	fmt.Fprintln(os.Stderr, "usage: update_e2e.go keygen|stamp|zip|release|serve ...")
	os.Exit(2)
}

func need(args []string, n int) {
	if len(args) < n {
		usage()
	}
}

func die(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "update_e2e:", err)
		os.Exit(1)
	}
}

func readJSON(file string) map[string]any {
	b, err := os.ReadFile(file)
	die(err)
	var m map[string]any
	die(json.Unmarshal(b, &m))
	return m
}

func writeJSON(file string, v any) {
	b, err := json.MarshalIndent(v, "", " ")
	die(err)
	die(os.WriteFile(file, append(b, '\n'), 0o644))
}

func keygen(dir string) {
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	die(err)
	der, err := x509.MarshalPKIXPublicKey(pub)
	die(err)
	key, err := x509.MarshalPKCS8PrivateKey(priv)
	die(err)
	die(os.MkdirAll(dir, 0o755))
	die(os.WriteFile(filepath.Join(dir, "update.key"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: key}), 0o600))
	die(os.WriteFile(filepath.Join(dir, "update.pub"), pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: der}), 0o644))
}

func stamp(tree, version, pub string) {
	info := filepath.Join(tree, "app", "build-info.json")
	m := readJSON(info)
	m["version"] = version
	writeJSON(info, m)
	if man := filepath.Join(tree, "manifest.json"); exists(man) {
		mm := readJSON(man)
		mm["version"] = version
		writeJSON(man, mm)
	}
	b, err := os.ReadFile(pub)
	die(err)
	die(os.WriteFile(filepath.Join(tree, "update-signing.pub"), b, 0o644))
}

func zipTree(tree, out string) {
	top := filepath.Base(tree)
	f, err := os.Create(out)
	die(err)
	z := zip.NewWriter(f)
	err = filepath.Walk(tree, func(p string, info os.FileInfo, err error) error {
		if err != nil || info.IsDir() {
			return err
		}
		rel, err := filepath.Rel(tree, p)
		if err != nil {
			return err
		}
		w, err := z.Create(top + "/" + filepath.ToSlash(rel))
		if err != nil {
			return err
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		_, err = io.Copy(w, in)
		return err
	})
	die(err)
	die(z.Close())
	die(f.Close())
}

func release(dir, port, tag, archive, keyFile string) {
	b, err := os.ReadFile(archive)
	die(err)
	sum := sha256.Sum256(b)
	asset := filepath.Base(archive)
	manifestName := strings.TrimSuffix(asset, ".zip") + ".manifest.json"
	man := map[string]any{
		"version": tag, "asset": asset, "sha256": hex.EncodeToString(sum[:]), "size": len(b),
		"builtAt": time.Now().UTC().Format("2006-01-02T15:04:05Z"),
	}
	if c := os.Getenv("CHANNEL"); c != "" {
		man["channel"] = c
	}
	if os.Getenv("RELAUNCH") == "1" {
		man["requiresRelaunch"] = true
	}
	mb, err := json.MarshalIndent(man, "", " ")
	die(err)
	mb = append(mb, '\n')
	kb, err := os.ReadFile(keyFile)
	die(err)
	blk, _ := pem.Decode(kb)
	if blk == nil {
		die(fmt.Errorf("%s is not a PEM private key", keyFile))
	}
	key, err := x509.ParsePKCS8PrivateKey(blk.Bytes)
	die(err)
	priv, ok := key.(ed25519.PrivateKey)
	if !ok {
		die(fmt.Errorf("%s is not an Ed25519 private key", keyFile))
	}
	sig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, mb)) + "\n"
	files := filepath.Join(dir, "files", tag)
	die(os.MkdirAll(files, 0o755))
	base := "http://127.0.0.1:" + port + "/files/" + tag + "/"
	var assets []map[string]any
	for name, body := range map[string][]byte{asset: b, manifestName: mb, manifestName + ".sig": []byte(sig)} {
		die(os.WriteFile(filepath.Join(files, name), body, 0o644))
		assets = append(assets, map[string]any{"name": name, "size": len(body), "browser_download_url": base + name})
	}
	list := filepath.Join(dir, "releases.json")
	rels := []map[string]any{}
	if exists(list) {
		lb, err := os.ReadFile(list)
		die(err)
		die(json.Unmarshal(lb, &rels))
	}
	rels = append(rels, map[string]any{
		"tag_name": tag, "draft": false, "prerelease": os.Getenv("PRERELEASE") == "1",
		"published_at": "2026-11-03T12:00:00Z", "body": "- A stand-in release " + tag + " for the update check.",
		"html_url": "https://example.invalid/releases/" + tag, "assets": assets,
	})
	writeJSON(list, rels)
}

func serve(dir, port string) {
	n, err := strconv.Atoi(port)
	die(err)
	http.HandleFunc("/repos/parallelworks/activate-studio/releases", func(w http.ResponseWriter, r *http.Request) {
		b, err := os.ReadFile(filepath.Join(dir, "releases.json"))
		if err != nil {
			b = []byte("[]")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	})
	http.HandleFunc("/files/", func(w http.ResponseWriter, r *http.Request) {
		p := strings.TrimPrefix(r.URL.Path, "/files/")
		if strings.Contains(p, "..") || path.Clean(p) != p {
			http.NotFound(w, r)
			return
		}
		http.ServeFile(w, r, filepath.Join(dir, "files", filepath.FromSlash(p)))
	})
	die(http.ListenAndServe("127.0.0.1:"+strconv.Itoa(n), nil))
}

func exists(p string) bool {
	_, err := os.Stat(p)
	return err == nil
}
