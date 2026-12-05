package main

import (
	"context"
	"strings"
	"testing"
)

type permissionModel struct {
	answer   string
	received []ChatTurn
}

func (m *permissionModel) Stream(_ context.Context, _ Settings, messages []ChatTurn, _ bool, _ func(map[string]any) error) (modelResult, error) {
	m.received = messages
	return modelResult{Reply: m.answer}, nil
}

func TestPermissionScoreUsesOnlyFixedTags(t *testing.T) {
	server, cleanup := testServer(t)
	defer cleanup()
	t.Setenv("DEEPSEEK_API_KEY", "test-only")
	server.settings = &settingsService{vault: &memoryVault{values: map[string]string{}}}
	model := &permissionModel{answer: `{"score":5,"reason":"普通读取"}`}
	server.model = model
	handler := server.routes()
	result := settingsCall(handler, "POST", "/chat/permissions/score",
		`{"operation":"read","tags":["hidden_path"]}`, "")
	if result.Code != 200 || !strings.Contains(result.Body.String(), `"score":5`) {
		t.Fatal(result.Code, result.Body)
	}
	if len(model.received) != 2 || strings.Contains(model.received[1].Content, "C:\\") {
		t.Fatal("权限评分传入了非抽象数据")
	}
	for _, body := range []string{
		`{"operation":"read","tags":["C:\\secret"]}`,
		`{"operation":"read","tags":[],"path":"C:\\secret"}`,
	} {
		if response := settingsCall(handler, "POST", "/chat/permissions/score", body, ""); response.Code != 422 {
			t.Fatal(response.Code, response.Body)
		}
	}
	if response := settingsCall(handler, "POST", "/chat/permissions/score",
		`{"operation":"read","tags":[]}`, "http://evil.example"); response.Code != 403 {
		t.Fatal(response.Code, response.Body)
	}
	model.answer = `{"score":11,"reason":"错误"}`
	if response := settingsCall(handler, "POST", "/chat/permissions/score",
		`{"operation":"read","tags":[]}`, ""); response.Code != 503 {
		t.Fatal(response.Code, response.Body)
	}
}
