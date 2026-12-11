package main

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
)

func TestInterruptedRunKeepsCompletedStepsForNextRequest(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "agent.db")
	store, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	chatID := "22222222-2222-4222-8222-222222222222"
	first, err := store.saveUserTurn(context.Background(), chatID, "生成项目", "markdown")
	if err != nil {
		t.Fatal(err)
	}
	runID := "33333333-3333-4333-8333-333333333333"
	if err := store.beginRun(context.Background(), runID, chatID, first); err != nil {
		t.Fatal(err)
	}
	if err := store.recordRunStep(context.Background(), runID, ToolStep{
		Name: "workspace_action", Arguments: `{"operation":"read","path":"app.js"}`,
		Result: map[string]any{"sha256": "abc"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.close(); err != nil {
		t.Fatal(err)
	}
	store, err = openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	second, err := store.saveUserTurn(context.Background(), chatID, "继续", "markdown")
	if err != nil {
		t.Fatal(err)
	}
	previous, err := store.previousAttempt(context.Background(), chatID, second)
	if err != nil {
		t.Fatal(err)
	}
	if previous["status"] != "interrupted" {
		t.Fatalf("status: %+v", previous)
	}
	steps, ok := previous["tool_steps"].(json.RawMessage)
	if !ok || len(steps) < 20 {
		t.Fatalf("steps missing: %+v", previous)
	}
}

func TestUsageLimitAndSummary(t *testing.T) {
	root := t.TempDir()
	store, err := openStore(filepath.Join(root, "agent.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	chatID := "44444444-4444-4444-8444-444444444444"
	if _, err := store.createConversation(context.Background(), chatID, "测试", "", "助手"); err != nil {
		t.Fatal(err)
	}
	server := newServer(store, root, "")
	set := httptest.NewRequest("POST", "/chat/usage/limit", strings.NewReader(`{"daily_token_limit":200}`))
	set.Host = "127.0.0.1:8000"
	set.Header.Set("Content-Type", "application/json")
	result := httptest.NewRecorder()
	server.routes().ServeHTTP(result, set)
	if result.Code != 200 {
		t.Fatalf("set limit %d: %s", result.Code, result.Body.String())
	}
	store.recordUsage(context.Background(), chatID, "deepseek", "deepseek-chat", tokenUsage{Prompt: 35, Completion: 15})
	if used, err := store.dailyTokenTotal(context.Background()); err != nil || used != 50 {
		t.Fatalf("used %d %v", used, err)
	}
	get := httptest.NewRequest("GET", "/chat/usage?conversation_id="+chatID, nil)
	get.Host = "127.0.0.1:8000"
	summary := httptest.NewRecorder()
	server.routes().ServeHTTP(summary, get)
	if summary.Code != 200 || !strings.Contains(summary.Body.String(), `"daily_token_limit":200`) ||
		!strings.Contains(summary.Body.String(), `"prompt_tokens":35`) {
		t.Fatalf("summary %d: %s", summary.Code, summary.Body.String())
	}
}
