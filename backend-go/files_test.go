package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func createTestChat(t *testing.T, server *Server) string {
	t.Helper()
	id, err := newUUID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := server.store.createConversation(t.Context(), id, "", "", "助手"); err != nil {
		t.Fatal(err)
	}
	return id
}

// 成果文件只能从编号对应的会话目录读取；项目清单还要求 zip 同时存在。
func TestArtifactAndManifestIsolation(t *testing.T) {
	server, cleanup := testServer(t)
	defer cleanup()
	handler := server.routes()
	chat := createTestChat(t, server)
	other := createTestChat(t, server)
	file, _ := newUUID()
	folder := filepath.Dir(server.artifactPath(chat, file, ".md"))
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(server.artifactPath(chat, file, ".md"), []byte("# 报告"), 0600); err != nil {
		t.Fatal(err)
	}
	path := "/chat/files/" + chat + "/" + file
	if response := call(t, handler, "GET", path, ""); response.Code != 200 || response.Body.String() != "# 报告" {
		t.Fatalf("download: %d %s", response.Code, response.Body)
	}
	if response := call(t, handler, "GET", "/chat/files/"+other+"/"+file, ""); response.Code != 404 {
		t.Fatalf("cross chat download: %d", response.Code)
	}
	if response := call(t, handler, "GET", "/chat/files/../../"+file, ""); response.Code == 200 {
		t.Fatal("path traversal accepted")
	}
	manifest := []byte("{\"name\":\"项目\",\"files\":[\"main.go\"]}")
	if err := os.WriteFile(server.artifactPath(chat, file, ".json"), manifest, 0600); err != nil {
		t.Fatal(err)
	}
	projectURL := "/chat/projects/" + chat + "/" + file
	if response := call(t, handler, "GET", projectURL, ""); response.Code != 404 {
		t.Fatalf("manifest without zip: %d", response.Code)
	}
	if err := os.WriteFile(server.artifactPath(chat, file, ".zip"), []byte("zip"), 0600); err != nil {
		t.Fatal(err)
	}
	response := call(t, handler, "GET", projectURL, "")
	if response.Code != 200 || !json.Valid(response.Body.Bytes()) {
		t.Fatalf("manifest: %d %s", response.Code, response.Body)
	}
	if response := call(t, handler, "GET", "/chat/projects/"+other+"/"+file, ""); response.Code != 404 {
		t.Fatalf("cross chat manifest: %d", response.Code)
	}
}

// 删除必须同时匹配聊天和文件编号；附件原图也随所属记录一起清理。
func TestOwnedFileDeletion(t *testing.T) {
	server, cleanup := testServer(t)
	defer cleanup()
	handler := server.routes()
	chat := createTestChat(t, server)
	other := createTestChat(t, server)
	attachment, _ := newUUID()
	knowledge, _ := newUUID()
	for _, entry := range []struct{ table, id string }{{"attachments", attachment}, {"knowledge_files", knowledge}} {
		_, err := server.store.db.Exec("INSERT INTO "+entry.table+"(id,conversation_id,filename,kind,created_at) VALUES(?,?,?,?,?)", entry.id, chat, "测试.txt", "document", utcNow())
		if err != nil {
			t.Fatal(err)
		}
	}
	_, err := server.store.db.Exec("INSERT INTO knowledge_chunks(file_id,chunk_index,content) VALUES(?,?,?)", knowledge, 0, "一段资料")
	if err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(server.dataRoot, "records", chat, "attachments")
	if err := os.MkdirAll(folder, 0700); err != nil {
		t.Fatal(err)
	}
	filePath := filepath.Join(folder, attachment+".txt")
	if err := os.WriteFile(filePath, []byte("正文"), 0600); err != nil {
		t.Fatal(err)
	}
	attachmentURL := "/chat/history/" + chat + "/attachments/" + attachment
	if response := call(t, handler, "DELETE", "/chat/history/"+other+"/attachments/"+attachment, ""); response.Code != 404 {
		t.Fatalf("cross chat delete: %d", response.Code)
	}
	if _, err := os.Stat(filePath); err != nil {
		t.Fatal("other chat deleted file", err)
	}
	if response := call(t, handler, "DELETE", attachmentURL, ""); response.Code != 200 {
		t.Fatalf("delete attachment: %d %s", response.Code, response.Body)
	}
	if _, err := os.Stat(filePath); !os.IsNotExist(err) {
		t.Fatalf("attachment remains: %v", err)
	}
	knowledgeURL := "/chat/history/" + chat + "/knowledge/" + knowledge
	if response := call(t, handler, "DELETE", knowledgeURL, ""); response.Code != 200 {
		t.Fatalf("delete knowledge: %d %s", response.Code, response.Body)
	}
	var count int
	if err := server.store.db.QueryRow("SELECT COUNT(*) FROM knowledge_chunks WHERE file_id=?", knowledge).Scan(&count); err != nil || count != 0 {
		t.Fatalf("knowledge chunks remain: %d %v", count, err)
	}
	record, err := os.ReadFile(filepath.Join(server.dataRoot, "records", chat, "chat.md"))
	if err != nil || !strings.Contains(string(record), "资料库删除") || !strings.Contains(string(record), "删除附件") {
		t.Fatalf("missing markdown audit: %v %s", err, record)
	}
}
