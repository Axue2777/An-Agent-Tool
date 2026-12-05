package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

type scriptedModel struct {
	mu         sync.Mutex
	name       string
	round      int
	prompts    []string
	toolCounts []int
}

func (m *scriptedModel) Stream(ctx context.Context, settings Settings, messages []ChatTurn, thinking bool, emit func(map[string]any) error) (modelResult, error) {
	return m.StreamTools(ctx, settings, messages, thinking, nil, "none", emit)
}
func (m *scriptedModel) StreamTools(_ context.Context, _ Settings, messages []ChatTurn, _ bool, tools []map[string]any, _ string, emit func(map[string]any) error) (modelResult, error) {
	m.mu.Lock()
	m.round++
	round := m.round
	m.prompts = append(m.prompts, messages[0].Content)
	m.toolCounts = append(m.toolCounts, len(tools))
	m.mu.Unlock()
	_ = emit(map[string]any{"type": "round_start"})
	if round == 1 {
		if m.name == "two_tools" {
			failed := ToolCall{ID: "call-failed", Type: "function"}
			failed.Function.Name = "unknown_tool"
			failed.Function.Arguments = `{}`
			succeeded := ToolCall{ID: "call-succeeded", Type: "function"}
			succeeded.Function.Name = "save_report"
			succeeded.Function.Arguments = `{"content":"# 有效报告"}`
			return modelResult{ToolCalls: []ToolCall{failed, succeeded}}, nil
		}
		call := ToolCall{ID: "call-1", Type: "function"}
		call.Function.Name = m.name
		if m.name == "workspace_action" {
			call.Function.Arguments = `{"operation":"list","path":".","purpose":"查看项目文件"}`
		} else {
			call.Function.Arguments = `{"content":"# Go 报告"}`
		}
		return modelResult{ToolCalls: []ToolCall{call}}, nil
	}
	_ = emit(map[string]any{"type": "text_delta", "text": "操作完成"})
	return modelResult{Reply: "操作完成"}, nil
}
func TestAnyToolFailureInSameRoundStopsFurtherToolCalls(t *testing.T) {
	s, closeStore := testServer(t)
	defer closeStore()
	model := &scriptedModel{name: "two_tools"}
	s.model = model
	id := createTestChat(t, s)
	config := Settings{Provider: "deepseek", Keys: map[string]string{}}
	input := chatInput{}
	_, steps, err := s.runAgent(t.Context(), []ChatTurn{{Role: "user", Content: "测试多个工具"}}, input, nil, config, id, "markdown", "", func(map[string]any) error { return nil })
	if err != nil || len(steps) != 2 {
		t.Fatalf("工具轮次异常：%v %+v", err, steps)
	}
	if len(model.toolCounts) != 2 || model.toolCounts[0] == 0 || model.toolCounts[1] != 0 {
		t.Fatalf("任意工具失败后仍提供了工具：%v", model.toolCounts)
	}
	if !strings.Contains(model.prompts[1], "最近一次工具失败") {
		t.Fatal("未告知模型本轮工具失败")
	}
}
func TestAgentToolResultPersistsAndCanDownload(t *testing.T) {
	s, closeStore := testServer(t)
	defer closeStore()
	s.settings = &settingsService{vault: &memoryVault{values: map[string]string{}}}
	t.Setenv("DEEPSEEK_API_KEY", "test-only")
	model := &scriptedModel{name: "save_report"}
	s.model = model
	response := call(t, s.routes(), "POST", "/chat/stream", `{"messages":[{"role":"user","content":"生成报告"}],"web_search":false}`)
	if response.Code != 200 || !strings.Contains(response.Body.String(), `"type":"tool_end"`) {
		t.Fatalf("工具流未完成：%d %s", response.Code, response.Body.String())
	}
	var chats struct{ Conversations []struct{ ID string } }
	if err := json.Unmarshal(call(t, s.routes(), "GET", "/chat/history", "").Body.Bytes(), &chats); err != nil || len(chats.Conversations) != 1 {
		t.Fatal(err, chats)
	}
	chat, err := s.store.getConversation(t.Context(), chats.Conversations[0].ID)
	if err != nil || len(chat.Messages) != 2 || len(chat.Messages[1].ToolSteps) != 1 {
		t.Fatalf("工具未保存：%v %+v", err, chat)
	}
	var step ToolStep
	if err := json.Unmarshal(chat.Messages[1].ToolSteps[0], &step); err != nil {
		t.Fatal(err)
	}
	address := step.Result.(map[string]any)["download_url"].(string)
	file := call(t, s.routes(), "GET", address, "")
	if file.Code != 200 || !strings.Contains(file.Body.String(), "# Go 报告") {
		t.Fatalf("报告不可下载：%d %s", file.Code, file.Body)
	}
}
func TestWorkspaceToolWaitsForUserResult(t *testing.T) {
	s, closeStore := testServer(t)
	defer closeStore()
	s.settings = &settingsService{vault: &memoryVault{values: map[string]string{}}}
	t.Setenv("DEEPSEEK_API_KEY", "test-only")
	s.model = &scriptedModel{name: "workspace_action"}
	id := createTestChat(t, s)
	request := httptest.NewRequest("POST", "/chat/stream", strings.NewReader(`{"conversation_id":"`+id+`","messages":[{"role":"user","content":"列出文件"}],"web_search":false,"workspace_enabled":true}`))
	request.Header.Set("Content-Type", "application/json")
	response := httptest.NewRecorder()
	done := make(chan struct{})
	go func() { s.routes().ServeHTTP(response, request); close(done) }()
	var requestID, taskID string
	deadline := time.After(3 * time.Second)
	for requestID == "" {
		s.pendingMu.Lock()
		for id, entry := range s.pending {
			requestID = id
			taskID = entry.taskID
		}
		s.pendingMu.Unlock()
		if requestID != "" {
			break
		}
		select {
		case <-deadline:
			t.Fatal("未等待桌面确认")
		default:
			time.Sleep(10 * time.Millisecond)
		}
	}
	accepted := settingsCall(s.routes(), "POST", "/chat/tasks/"+taskID+"/workspace/"+requestID, `{"result":{"entries":["a.txt"]}}`, "")
	if accepted.Code != 200 {
		t.Fatalf("审批结果未接收：%d %s", accepted.Code, accepted.Body)
	}
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("工具审批后未继续")
	}
	if !strings.Contains(response.Body.String(), `"type":"workspace_request"`) ||
		!strings.Contains(response.Body.String(), `"entries":["a.txt"]`) ||
		!strings.Contains(response.Body.String(), `"type":"done"`) {
		t.Fatal(response.Body.String())
	}
}
