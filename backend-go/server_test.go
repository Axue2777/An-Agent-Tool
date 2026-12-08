package main

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	_ "modernc.org/sqlite"
)

func testServer(t *testing.T) (*Server, func()) {
	t.Helper()
	root := t.TempDir()
	store, err := openStore(filepath.Join(root, "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	return newServer(store, root, ""), func() { _ = store.close() }
}
func call(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	request := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}
func TestHistoryRoundTrip(t *testing.T) {
	server, cleanup := testServer(t)
	defer cleanup()
	handler := server.routes()
	if response := call(t, handler, "GET", "/health", ""); response.Code != 200 {
		t.Fatal(response.Body)
	}
	created := call(t, handler, "POST", "/chat/history", "{\"title\":\"测试项目\",\"persona\":\"耐心\",\"assistant_name\":\"小月\"}")
	if created.Code != 201 {
		t.Fatalf("create: %d %s", created.Code, created.Body)
	}
	var chat Conversation
	if err := json.Unmarshal(created.Body.Bytes(), &chat); err != nil {
		t.Fatal(err)
	}
	if chat.Title != "测试项目" || chat.AssistantName != "小月" {
		t.Fatalf("chat=%+v", chat)
	}
	id := chat.ID
	if response := call(t, handler, "PATCH", "/chat/history/"+id+"/formats",
		"{\"input_format\":\"plain\",\"output_format\":\"json\"}"); response.Code != 200 {
		t.Fatal(response.Body)
	}
	if response := call(t, handler, "PATCH", "/chat/history/"+id,
		"{\"title\":\"新标题\"}"); response.Code != 200 {
		t.Fatal(response.Body)
	}
	detail := call(t, handler, "GET", "/chat/history/"+id, "")
	if detail.Code != 200 {
		t.Fatal(detail.Body)
	}
	if err := json.Unmarshal(detail.Body.Bytes(), &chat); err != nil {
		t.Fatal(err)
	}
	if chat.Title != "新标题" || chat.InputFormat != "plain" || chat.OutputFormat != "json" {
		t.Fatalf("chat=%+v", chat)
	}
	if response := call(t, handler, "GET", "/chat/history", ""); response.Code != 200 {
		t.Fatal(response.Body)
	}
	if response := call(t, handler, "DELETE", "/chat/history/"+id, ""); response.Code != 200 {
		t.Fatal(response.Body)
	}
	if response := call(t, handler, "GET", "/chat/history/"+id, ""); response.Code != 404 {
		t.Fatal(response.Body)
	}
}
func TestOldDatabaseMigrationKeepsMessages(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "agent.db")
	legacy, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	statements := []string{
		"CREATE TABLE conversations(id TEXT PRIMARY KEY,title TEXT NOT NULL,created_at TEXT NOT NULL,updated_at TEXT NOT NULL)",
		"CREATE TABLE messages(id INTEGER PRIMARY KEY AUTOINCREMENT,conversation_id TEXT NOT NULL,role TEXT NOT NULL,content TEXT NOT NULL,tool_steps_json TEXT NOT NULL DEFAULT '[]',created_at TEXT NOT NULL)",
		"INSERT INTO conversations VALUES('11111111-1111-4111-8111-111111111111','旧聊天','2026-01-01','2026-01-01')",
		"INSERT INTO messages(conversation_id,role,content,created_at) VALUES('11111111-1111-4111-8111-111111111111','user','原来的问题','2026-01-01')",
	}
	for _, statement := range statements {
		if _, err := legacy.Exec(statement); err != nil {
			t.Fatal(err)
		}
	}
	_ = legacy.Close()
	store, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	chat, err := store.getConversation(t.Context(), "11111111-1111-4111-8111-111111111111")
	if err != nil {
		t.Fatal(err)
	}
	if chat.Title != "旧聊天" || len(chat.Messages) != 1 || chat.Messages[0].Content != "原来的问题" {
		t.Fatalf("迁移丢失聊天：%+v", chat)
	}
	if !chat.IsolatedMemoryEnabled || chat.SharedMemoryEnabled {
		t.Fatalf("旧聊天记忆开关默认值错误：%+v", chat)
	}
	// 老版本数据库升级后，应立即具有新版本所需的任务、技能和记忆表。
	for _, table := range []string{"memory_index", "memory_index_state", "shared_memories", "dev_tasks", "dev_events", "agent_skills", "chat_skills"} {
		var name string
		if err := store.db.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name=?", table).Scan(&name); err != nil || name != table {
			t.Fatalf("升级后缺少 %s：%v", table, err)
		}
	}
}
