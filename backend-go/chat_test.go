package main

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type fakeModel struct {
	called chan struct{}
	wait   bool
}

func (m *fakeModel) Stream(ctx context.Context, _ Settings, messages []ChatTurn, _ bool, emit func(map[string]any) error) (modelResult, error) {
	if err := emit(map[string]any{"type": "round_start"}); err != nil {
		return modelResult{}, err
	}
	close(m.called)
	if m.wait {
		<-ctx.Done()
		return modelResult{Reply: "未完成"}, ctx.Err()
	}
	if len(messages) == 0 || messages[len(messages)-1].Content != "你好" {
		return modelResult{}, errors.New("history missing user question")
	}
	if err := emit(map[string]any{"type": "text_delta", "text": "你好！"}); err != nil {
		return modelResult{}, err
	}
	return modelResult{Reply: "你好！"}, nil
}
func readyChatServer(t *testing.T, model *fakeModel) (*Server, func()) {
	t.Helper()
	server, cleanup := testServer(t)
	server.settings = &settingsService{vault: &memoryVault{values: map[string]string{}}}
	server.model = model
	t.Setenv("DEEPSEEK_API_KEY", "test-only")
	return server, cleanup
}
func TestChatStreamPersistsAnswerAndTitle(t *testing.T) {
	model := &fakeModel{called: make(chan struct{})}
	server, cleanup := readyChatServer(t, model)
	defer cleanup()
	handler := server.routes()
	response := call(t, handler, "POST", "/chat/stream", `{"messages":[{"role":"user","content":"你好"}],"web_search":false}`)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"type":"done"`) ||
		!strings.Contains(response.Body.String(), `"text":"你好！"`) {
		t.Fatalf("stream: %d %s", response.Code, response.Body)
	}
	select {
	case <-model.called:
	default:
		t.Fatal("model not called")
	}
	var chats struct{ Conversations []struct{ ID, Title string } }
	list := call(t, handler, "GET", "/chat/history", "")
	if err := json.Unmarshal(list.Body.Bytes(), &chats); err != nil {
		t.Fatal(err)
	}
	if len(chats.Conversations) != 1 || chats.Conversations[0].Title != "你好" {
		t.Fatal(chats)
	}
	chat, err := server.store.getConversation(t.Context(), chats.Conversations[0].ID)
	if err != nil || len(chat.Messages) != 2 || chat.Messages[1].Content != "你好！" {
		t.Fatalf("history: %v %+v", err, chat)
	}
}
func TestChatCancelSavesFixedStopReply(t *testing.T) {
	model := &fakeModel{called: make(chan struct{}), wait: true}
	server, cleanup := readyChatServer(t, model)
	defer cleanup()
	handler := server.routes()
	id := createTestChat(t, server)
	request := httptest.NewRequest("POST", "/chat/stream", strings.NewReader(`{"conversation_id":"`+id+`","messages":[{"role":"user","content":"你好"}],"web_search":false}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { handler.ServeHTTP(response, request); close(done) }()
	select {
	case <-model.called:
	case <-time.After(3 * time.Second):
		t.Fatal("model did not start")
	}
	taskID := ""
	server.taskMu.Lock()
	for key := range server.tasks {
		taskID = key
	}
	server.taskMu.Unlock()
	if taskID == "" {
		t.Fatal("task not registered")
	}
	cancel := call(t, handler, "POST", "/chat/tasks/"+taskID+"/cancel", "")
	if cancel.Code != 202 {
		t.Fatalf("cancel: %d %s", cancel.Code, cancel.Body)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("stream did not stop")
	}
	if !strings.Contains(response.Body.String(), `"type":"cancelled"`) {
		t.Fatal(response.Body)
	}
	chat, err := server.store.getConversation(t.Context(), id)
	if err != nil || len(chat.Messages) != 2 || chat.Messages[1].Content != "对话内容被主动停止" {
		t.Fatalf("stop record: %v %+v", err, chat)
	}
}

func TestLargeProjectSnapshotFitsChatRequestButOversizedBodyIsRejected(t *testing.T) {
	model := &fakeModel{called: make(chan struct{})}
	server, cleanup := readyChatServer(t, model)
	defer cleanup()
	snapshot := map[string]any{"project_name": "demo", "files": []map[string]string{
		{"path": "src/large.txt", "content": strings.Repeat("项目内容\n", 25000)},
	}}
	body, err := json.Marshal(map[string]any{"messages": []map[string]string{{"role": "user", "content": "你好"}},
		"web_search": false, "project_context": snapshot})
	if err != nil || len(body) <= 65536 {
		t.Fatal("测试请求未超过旧上限", err, len(body))
	}
	if response := call(t, server.routes(), "POST", "/chat", string(body)); response.Code != 200 {
		t.Fatalf("大项目快照不应被通用 JSON 限制拒绝：%d %s", response.Code, response.Body)
	}
	tooLarge := `{"messages":[{"role":"user","content":"你好"}],"project_context":"` + strings.Repeat("x", 1_000_001) + `"}`
	if response := call(t, server.routes(), "POST", "/chat", tooLarge); response.Code != 422 {
		t.Fatalf("超过聊天请求上限应拒绝：%d", response.Code)
	}
}
