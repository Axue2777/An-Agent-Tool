package main

import (
	"bytes"
	"context"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
)

func TestBackupRoundTripStagesThenRestores(t *testing.T) {
	root := t.TempDir()
	desktop := t.TempDir()
	t.Setenv("AGENT_DESKTOP_DATA", desktop)
	if err := os.WriteFile(filepath.Join(desktop, "theme.json"), []byte(`{"imageType":"png"}`), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(desktop, "theme-background.png"), []byte("image-original"), 0600); err != nil {
		t.Fatal(err)
	}
	store, err := openStore(filepath.Join(root, "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	server := newServer(store, root, "")
	server.backupToken = "test-secret"
	id := "11111111-1111-4111-8111-111111111111"
	if _, err := store.createConversation(context.Background(), id, "原始聊天", "", "助手"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(root, "records", id, "chat.md")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("原始记录"), 0600); err != nil {
		t.Fatal(err)
	}
	export := httptest.NewRequest("GET", "/chat/backup", nil)
	export.Host = "127.0.0.1:8000"
	export.Header.Set("X-Agent-Backup-Token", "test-secret")
	backup := httptest.NewRecorder()
	server.routes().ServeHTTP(backup, export)
	if backup.Code != 200 || backup.Body.Len() < 100 {
		t.Fatalf("export %d: %s", backup.Code, backup.Body.String())
	}
	if _, err := store.db.Exec("UPDATE conversations SET title='后来修改' WHERE id=?", id); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("后来修改"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(desktop, "theme-background.png"), []byte("image-changed"), 0600); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", "/chat/backup/restore", io.NopCloser(bytes.NewReader(backup.Body.Bytes())))
	request.Host = "127.0.0.1:8000"
	request.Header.Set("X-Agent-Backup-Token", "test-secret")
	staged := httptest.NewRecorder()
	server.routes().ServeHTTP(staged, request)
	if staged.Code != 200 {
		t.Fatalf("stage %d: %s", staged.Code, staged.Body.String())
	}
	if err := store.close(); err != nil {
		t.Fatal(err)
	}
	if err := applyPendingRestore(root, desktop); err != nil {
		t.Fatal(err)
	}
	reopened, err := openStore(filepath.Join(root, "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.close()
	chat, err := reopened.getConversation(context.Background(), id)
	if err != nil || chat.Title != "原始聊天" {
		t.Fatalf("restored chat: %+v %v", chat, err)
	}
	content, err := os.ReadFile(path)
	if err != nil || string(content) != "原始记录" {
		t.Fatalf("restored record: %s %v", content, err)
	}
	image, err := os.ReadFile(filepath.Join(desktop, "theme-background.png"))
	if err != nil || string(image) != "image-original" {
		t.Fatalf("restored theme image: %s %v", image, err)
	}
}
