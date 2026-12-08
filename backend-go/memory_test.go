package main

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type memoryCaptureModel struct{ prompts []string }

func (m *memoryCaptureModel) Stream(_ context.Context, _ Settings, messages []ChatTurn, _ bool, _ func(map[string]any) error) (modelResult, error) {
	m.prompts = append(m.prompts, messages[0].Content)
	return modelResult{Reply: "已回答"}, nil
}

// 旧消息只属于原聊天；相关内容会自动进入当前轮上下文。
func TestIsolatedMemoryAutomaticallyRetrievesRelevantHistory(t *testing.T) {
	call := func(_ *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
		return settingsCall(handler, method, path, body, "")
	}
	s, cleanup := testServer(t)
	defer cleanup()
	s.settings = &settingsService{vault: &memoryVault{values: map[string]string{}}}
	t.Setenv("DEEPSEEK_API_KEY", "test-only")
	model := &memoryCaptureModel{}
	s.model = model
	owner := createTestChat(t, s)
	other := createTestChat(t, s)
	if _, err := s.store.saveUserTurn(t.Context(), owner, "机械键盘库存 12 件", "markdown"); err != nil {
		t.Fatal(err)
	}
	if err := s.store.saveAssistantTurn(t.Context(), owner, "已记录", "", "", "", "markdown"); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 11; i++ {
		if _, err := s.store.saveUserTurn(t.Context(), owner, fmt.Sprintf("普通问题 %d", i), "markdown"); err != nil {
			t.Fatal(err)
		}
		if err := s.store.saveAssistantTurn(t.Context(), owner, "普通回答", "", "", "", "markdown"); err != nil {
			t.Fatal(err)
		}
	}
	question := "机械键盘还有库存吗"
	preview := call(t, s.routes(), "POST", "/chat/history/"+owner+"/memory-preview", `{"query":"机械键盘还有库存吗"}`)
	if preview.Code != 200 {
		t.Fatalf("预览失败：%d %s", preview.Code, preview.Body)
	}
	var found struct {
		Items []memoryPreviewItem `json:"items"`
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &found); err != nil {
		t.Fatal(err)
	}
	if len(found.Items) != 1 || found.Items[0].Scope != "isolated" {
		t.Fatalf("未检索到旧消息：%+v", found.Items)
	}
	var indexed int
	if err := s.store.db.QueryRowContext(t.Context(),
		"SELECT COUNT(*) FROM memory_index WHERE conversation_id=?", owner).Scan(&indexed); err != nil || indexed == 0 {
		t.Fatal("旧消息未进入关键词目录", err, indexed)
	}
	if response := call(t, s.routes(), "POST", "/chat/history/"+other+"/memory-preview", `{"query":"机械键盘还有库存吗"}`); response.Code != 200 || strings.Contains(response.Body.String(), "12 件") {
		t.Fatalf("其他聊天看到了隔离记忆：%d %s", response.Code, response.Body)
	}
	noApproval := fmt.Sprintf(`{"conversation_id":"%s","messages":[{"role":"user","content":"%s"}],"web_search":false}`, owner, question)
	if response := call(t, s.routes(), "POST", "/chat", noApproval); response.Code != 200 {
		t.Fatalf("普通聊天失败：%d %s", response.Code, response.Body)
	}
	if !strings.Contains(model.prompts[len(model.prompts)-1], "机械键盘库存 12 件") {
		t.Fatal("相关旧消息没有自动检索进入模型请求")
	}

	approved := fmt.Sprintf(`{"conversation_id":"%s","messages":[{"role":"user","content":"%s"}],"web_search":false,"approved_memories":{"isolated_message_ids":[%s],"digests":{"isolated:%s":"%s"}}}`, owner, question, found.Items[0].ID, found.Items[0].ID, found.Items[0].Digest)
	if response := call(t, s.routes(), "POST", "/chat", approved); response.Code != 200 {
		t.Fatalf("确认后聊天失败：%d %s", response.Code, response.Body)
	}
	if !strings.Contains(model.prompts[len(model.prompts)-1], "机械键盘库存 12 件") {
		t.Fatal("确认后的记忆没有交给模型")
	}
	crossChat := fmt.Sprintf(`{"conversation_id":"%s","messages":[{"role":"user","content":"%s"}],"web_search":false,"approved_memories":{"isolated_message_ids":[%s]}}`, other, question, found.Items[0].ID)
	if response := call(t, s.routes(), "POST", "/chat", crossChat); response.Code != 422 {
		t.Fatalf("跨聊天使用记忆应拒绝：%d %s", response.Code, response.Body)
	}
}

// 通开记忆仅由用户明确添加；开启的聊天按关键词自动检索。
func TestSharedMemoryIsOptInAndEditable(t *testing.T) {
	call := func(_ *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
		return settingsCall(handler, method, path, body, "")
	}
	s, cleanup := testServer(t)
	defer cleanup()
	s.settings = &settingsService{vault: &memoryVault{values: map[string]string{}}}
	t.Setenv("DEEPSEEK_API_KEY", "test-only")
	model := &memoryCaptureModel{}
	s.model = model
	chat := createTestChat(t, s)
	secondChat := createTestChat(t, s)
	created := call(t, s.routes(), "POST", "/chat/memories/shared", `{"content":"我喜欢 Vue 项目"}`)
	if created.Code != 201 {
		t.Fatalf("保存通开记忆失败：%d %s", created.Code, created.Body)
	}
	var item sharedMemory
	if err := json.Unmarshal(created.Body.Bytes(), &item); err != nil {
		t.Fatal(err)
	}
	query := `{"query":"Vue 项目"}`
	if response := call(t, s.routes(), "POST", "/chat/history/"+chat+"/memory-preview", query); strings.Contains(response.Body.String(), item.ID) {
		t.Fatal("未开启通开记忆却出现预览")
	}
	setting := call(t, s.routes(), "PATCH", "/chat/history/"+chat+"/memory-settings", `{"isolated_memory_enabled":true,"shared_memory_enabled":true}`)
	if setting.Code != 200 {
		t.Fatalf("开关保存失败：%d %s", setting.Code, setting.Body)
	}
	preview := call(t, s.routes(), "POST", "/chat/history/"+chat+"/memory-preview", query)
	if preview.Code != 200 || !strings.Contains(preview.Body.String(), item.ID) {
		t.Fatalf("通开预览失败：%d %s", preview.Code, preview.Body)
	}
	if response := call(t, s.routes(), "POST", "/chat/history/"+secondChat+"/memory-preview", query); strings.Contains(response.Body.String(), item.ID) {
		t.Fatal("另一个聊天未开启通开记忆却获得了内容")
	}
	if response := call(t, s.routes(), "PATCH", "/chat/history/"+secondChat+"/memory-settings", `{"isolated_memory_enabled":true,"shared_memory_enabled":true}`); response.Code != 200 {
		t.Fatal(response.Body)
	}
	if response := call(t, s.routes(), "POST", "/chat/history/"+secondChat+"/memory-preview", query); !strings.Contains(response.Body.String(), item.ID) {
		t.Fatal("已开启的另一个聊天无法检索通开记忆")
	}
	var found struct {
		Items []memoryPreviewItem `json:"items"`
	}
	if err := json.Unmarshal(preview.Body.Bytes(), &found); err != nil || len(found.Items) != 1 {
		t.Fatal(err, found)
	}
	without := fmt.Sprintf(`{"conversation_id":"%s","messages":[{"role":"user","content":"Vue 项目"}],"web_search":false}`, chat)
	if response := call(t, s.routes(), "POST", "/chat", without); response.Code != 200 {
		t.Fatal(response.Body)
	}
	if !strings.Contains(model.prompts[len(model.prompts)-1], "我喜欢 Vue") {
		t.Fatal("通开记忆没有自动发送给开启的聊天")
	}
	withApproval := fmt.Sprintf(`{"conversation_id":"%s","messages":[{"role":"user","content":"Vue 项目"}],"web_search":false,"approved_memories":{"shared_memory_ids":["%s"],"digests":{"shared:%s":"%s"}}}`, chat, item.ID, item.ID, found.Items[0].Digest)
	if response := call(t, s.routes(), "POST", "/chat", withApproval); response.Code != 200 {
		t.Fatalf("通开确认失败：%d %s", response.Code, response.Body)
	}
	if !strings.Contains(model.prompts[len(model.prompts)-1], "我喜欢 Vue 项目") {
		t.Fatal("确认的通开记忆未发送")
	}
	if response := call(t, s.routes(), "PATCH", "/chat/memories/shared/"+item.ID, `{"content":"我喜欢 Go 项目"}`); response.Code != 200 {
		t.Fatal(response.Body)
	}
	if response := call(t, s.routes(), "POST", "/chat", withApproval); response.Code != 422 {
		t.Fatalf("内容修改后应要求重新预览：%d %s", response.Code, response.Body)
	}
	if response := call(t, s.routes(), "DELETE", "/chat/memories/shared/"+item.ID, ""); response.Code != 200 {
		t.Fatal(response.Body)
	}
	if response := call(t, s.routes(), "GET", "/chat/memories/shared", ""); strings.Contains(response.Body.String(), item.ID) {
		t.Fatal("删除后仍列出通开记忆")
	}
}
