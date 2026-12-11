package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"golang.org/x/text/encoding/simplifiedchinese"
)

func TestGeneralTextFormatsAndEncodings(t *testing.T) {
	for _, item := range []struct{ name, text string }{
		{"main.rs", "fn main() { println!(\"hello\"); }"},
		{"Dockerfile", "FROM alpine:latest"},
		{"notes.unknown", "自定义格式也能读"},
	} {
		parsed, err := parseDocument([]byte(item.text), documentSuffix(item.name))
		if err != nil || !strings.Contains(parsed, item.text) {
			t.Fatalf("%s: %q %v", item.name, parsed, err)
		}
	}
	utf16 := append([]byte{0xff, 0xfe}, []byte{'G', 0, 'o', 0, ' ', 0, 0x60, 0x4f}...)
	parsed, err := parseDocument(utf16, ".txt")
	if err != nil || !strings.Contains(parsed, "Go 你") {
		t.Fatalf("UTF-16: %q %v", parsed, err)
	}
	gb, err := simplifiedchinese.GB18030.NewEncoder().Bytes([]byte("中文日志"))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err = parseDocument(gb, ".log")
	if err != nil || !strings.Contains(parsed, "中文日志") {
		t.Fatalf("GB18030: %q %v", parsed, err)
	}
}

func TestGeneralBinaryAndArchives(t *testing.T) {
	parsed, err := parseDocument([]byte{'M', 'Z', 0, 1, 't', 'e', 's', 't'}, ".exe")
	if err != nil || !strings.Contains(parsed, "二进制文件预览") || !strings.Contains(parsed, "SHA-256") {
		t.Fatalf("binary: %q %v", parsed, err)
	}
	var zipped bytes.Buffer
	writer := zip.NewWriter(&zipped)
	entry, _ := writer.Create("src/main.go")
	_, _ = entry.Write([]byte("package main\nfunc main() {}"))
	unsafe, _ := writer.Create("../secret.txt")
	_, _ = unsafe.Write([]byte("should-not-show"))
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	parsed, err = parseDocument(zipped.Bytes(), ".zip")
	if err != nil || !strings.Contains(parsed, "src/main.go") || !strings.Contains(parsed, "package main") ||
		strings.Contains(parsed, "should-not-show") {
		t.Fatalf("zip: %q %v", parsed, err)
	}
	var tarred bytes.Buffer
	gzipWriter := gzip.NewWriter(&tarred)
	tarWriter := tar.NewWriter(gzipWriter)
	data := []byte("console.log('hello')")
	if err := tarWriter.WriteHeader(&tar.Header{Name: "app.js", Mode: 0600, Size: int64(len(data))}); err != nil {
		t.Fatal(err)
	}
	if _, err := tarWriter.Write(data); err != nil {
		t.Fatal(err)
	}
	if err := tarWriter.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gzipWriter.Close(); err != nil {
		t.Fatal(err)
	}
	parsed, err = parseDocument(tarred.Bytes(), documentSuffix("code.tar.gz"))
	if err != nil || !strings.Contains(parsed, "console.log") {
		t.Fatalf("tar.gz: %q %v", parsed, err)
	}
}

func TestSQLiteStructurePreview(t *testing.T) {
	root := t.TempDir()
	store, err := openStore(filepath.Join(root, "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(context.Background(), "CREATE TABLE notes (id INTEGER, title TEXT)"); err != nil {
		t.Fatal(err)
	}
	if err := store.close(); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(filepath.Join(root, "demo.db"))
	if err != nil {
		t.Fatal(err)
	}
	parsed, err := parseDocument(raw, ".db")
	if err != nil || !strings.Contains(parsed, "notes") || strings.Contains(parsed, "INSERT INTO") {
		t.Fatalf("SQLite: %q %v", parsed, err)
	}
}
