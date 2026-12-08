package main

import (
	"strings"
	"testing"
)

// 失败回答不作为成功历史；下一轮仍应知道刚才失败的原因与已经执行的步骤。
func TestFailedAttemptIsExplainedToNextModelTurn(t *testing.T) {
	s, cleanup := testServer(t)
	defer cleanup()
	model := &memoryCaptureModel{}
	s.model = model
	id := createTestChat(t, s)
	previousID, err := s.store.saveUserTurn(t.Context(), id, "读取 src/vue.md", "markdown")
	if err != nil {
		t.Fatal(err)
	}
	if err := s.store.failUserTurn(t.Context(), previousID, "文件桥接不能克隆参数"); err != nil {
		t.Fatal(err)
	}
	steps := []ToolStep{{Name: "workspace_action", Result: map[string]any{"error": "An object could not be cloned."}}}
	if err := s.store.saveAssistantWithSteps(t.Context(), id, "这次读取未完成", "", "deepseek", "deepseek-flash", "markdown", steps, true); err != nil {
		t.Fatal(err)
	}
	result, err := s.runChat(t.Context(), chatInput{ConversationID: id,
		Messages: []ChatTurn{{Role: "user", Content: "再试一次"}}},
		Settings{Provider: "deepseek", Keys: map[string]string{}}, "", func(map[string]any) error { return nil })
	if err != nil || result.Reply != "已回答" {
		t.Fatal(err, result)
	}
	if len(model.prompts) != 1 || !strings.Contains(model.prompts[0], "文件桥接不能克隆参数") ||
		!strings.Contains(model.prompts[0], "An object could not be cloned.") ||
		!strings.Contains(model.prompts[0], "只有已执行成功的步骤可以作为既有结果") {
		t.Fatal("下一轮模型没有得到失败上下文", model.prompts)
	}
	turns, err := s.store.recentTurns(t.Context(), id, false)
	if err != nil {
		t.Fatal(err)
	}
	for _, turn := range turns {
		if turn.Content == "这次读取未完成" {
			t.Fatal("失败回答被当作完成结果", turns)
		}
	}
}
