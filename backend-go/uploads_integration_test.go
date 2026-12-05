package main

import (
	"bytes"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"strings"
	"testing"
)

// 上传测试走真实 HTTP 路由，确认文件与资料只进入所属聊天。
func postTestFile(t *testing.T, s *Server, path, name, body string) *httptest.ResponseRecorder {
	t.Helper()
	var payload bytes.Buffer
	writer := multipart.NewWriter(&payload)
	part, err := writer.CreateFormFile("file", name)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write([]byte(body)); err != nil {
		t.Fatal(err)
	}
	if err = writer.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest("POST", path, &payload)
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response := httptest.NewRecorder()
	s.routes().ServeHTTP(response, request)
	return response
}

func TestUploadedFilesAndKnowledgeStayInTheirChat(t *testing.T) {
	s, cleanup := testServer(t)
	defer cleanup()
	owner := createTestChat(t, s)
	other := createTestChat(t, s)

	attachment := postTestFile(t, s, "/chat/upload/"+owner, "notes.md", "# 学习笔记\nGo 接口")
	if attachment.Code != 200 {
		t.Fatalf("附件上传失败：%d %s", attachment.Code, attachment.Body)
	}
	var uploaded struct {
		FileID string `json:"file_id"`
	}
	if err := json.Unmarshal(attachment.Body.Bytes(), &uploaded); err != nil {
		t.Fatal(err)
	}
	ownText := s.readAttachment(t.Context(), owner, uploaded.FileID, 0)
	if !strings.Contains(ownText["content"].(string), "Go 接口") {
		t.Fatal(ownText)
	}
	if _, ok := s.readAttachment(t.Context(), other, uploaded.FileID, 0)["error"]; !ok {
		t.Fatal("其他聊天读取了附件")
	}

	document := postTestFile(t, s, "/chat/history/"+owner+"/knowledge", "manual.txt", "专属项目资料：Go 服务")
	if document.Code != 201 {
		t.Fatalf("资料上传失败：%d %s", document.Code, document.Body)
	}
	ownerMatches := s.searchKnowledge(t.Context(), owner, "专属项目资料")["matches"].([]map[string]any)
	otherMatches := s.searchKnowledge(t.Context(), other, "专属项目资料")["matches"].([]map[string]any)
	if len(ownerMatches) != 1 || len(otherMatches) != 0 {
		t.Fatalf("资料隔离失败：owner=%v other=%v", ownerMatches, otherMatches)
	}

	stock := postTestFile(t, s, "/chat/history/"+owner+"/knowledge", "stock.csv", "product_name,stock\n机械键盘,12\n")
	if stock.Code != 201 {
		t.Fatalf("库存上传失败：%d %s", stock.Code, stock.Body)
	}
	ownStock := s.lookupInventory(t.Context(), owner, "机械键盘")
	otherStock := s.lookupInventory(t.Context(), other, "机械键盘")
	if ownStock["stock"] != 12 || otherStock["found"] != false {
		t.Fatalf("库存隔离失败：owner=%v other=%v", ownStock, otherStock)
	}
}
