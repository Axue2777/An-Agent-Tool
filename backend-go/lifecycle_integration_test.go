package main

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
)

// 模拟用户关闭软件后重开，再删除一个有记忆、开发任务和技能的聊天。
func TestRestartAndDeleteKeepChatDataIsolated(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "agent.db")
	store, err := openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	s := newServer(store, root, "")
	first, second := createTestChat(t, s), createTestChat(t, s)
	if _, err := store.saveUserTurn(t.Context(), first, "只属于甲的蓝色风筝 31415", "markdown"); err != nil {
		t.Fatal(err)
	}
	if err := store.syncMemoryIndex(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := settingsCall(s.routes(), "PATCH", "/chat/history/"+first+"/memory-settings",
		`{"isolated_memory_enabled":true,"shared_memory_enabled":true}`, ""); got.Code != 200 {
		t.Fatal(got.Code, got.Body)
	}
	shared := settingsCall(s.routes(), "POST", "/chat/memories/shared", `{"content":"所有聊天可选的测试事实"}`, "")
	if shared.Code != 201 {
		t.Fatal(shared.Code, shared.Body)
	}
	task := settingsCall(s.routes(), "POST", "/chat/history/"+first+"/dev-tasks", `{"goal":"测试重启保留任务"}`, "")
	if task.Code != 201 {
		t.Fatal(task.Code, task.Body)
	}
	var createdTask devTask
	if err := json.Unmarshal(task.Body.Bytes(), &createdTask); err != nil {
		t.Fatal(err)
	}
	skill := settingsCall(s.routes(), "POST", "/chat/skills",
		`{"name":"测试技能","description":"隔离验证","instructions":"只在甲聊天生效"}`, "")
	if skill.Code != 201 {
		t.Fatal(skill.Code, skill.Body)
	}
	var createdSkill agentSkill
	if err := json.Unmarshal(skill.Body.Bytes(), &createdSkill); err != nil {
		t.Fatal(err)
	}
	selection, _ := json.Marshal(map[string]any{"skill_ids": []string{createdSkill.ID}})
	if got := settingsCall(s.routes(), "PUT", "/chat/history/"+first+"/skills", string(selection), ""); got.Code != 200 {
		t.Fatal(got.Code, got.Body)
	}
	if err := store.close(); err != nil {
		t.Fatal(err)
	}

	// 新进程重新打开同一数据库，检验界面依赖的数据仍可查询。
	store, err = openStore(path)
	if err != nil {
		t.Fatal(err)
	}
	defer store.close()
	s = newServer(store, root, "")
	chat, err := store.getConversation(t.Context(), first)
	if err != nil || !chat.IsolatedMemoryEnabled || !chat.SharedMemoryEnabled || len(chat.Messages) != 1 {
		t.Fatalf("重启后聊天丢失：%v %+v", err, chat)
	}
	if got := settingsCall(s.routes(), "GET", "/chat/history/"+first+"/dev-tasks/"+createdTask.ID, "", ""); got.Code != 200 {
		t.Fatal("重启后任务丢失", got.Code, got.Body)
	}
	if context, err := store.skillContext(t.Context(), first); err != nil || !strings.Contains(context, "只在甲聊天生效") {
		t.Fatal("重启后技能丢失", err, context)
	}
	if context, err := store.skillContext(t.Context(), second); err != nil || context != "" {
		t.Fatal("技能泄漏到乙聊天", err, context)
	}
	if got := settingsCall(s.routes(), "DELETE", "/chat/history/"+first, "", ""); got.Code != 200 {
		t.Fatal("删除聊天失败", got.Code, got.Body)
	}
	for _, table := range []string{"messages", "memory_index", "dev_tasks", "chat_skills"} {
		var count int
		if err := store.db.QueryRow("SELECT COUNT(*) FROM "+table+" WHERE conversation_id=?", first).Scan(&count); err != nil || count != 0 {
			t.Fatalf("删除后 %s 残留：%v %d", table, err, count)
		}
	}
	var count int
	if err := store.db.QueryRow("SELECT COUNT(*) FROM shared_memories").Scan(&count); err != nil || count != 1 {
		t.Fatal("通开记忆被误删", err, count)
	}
	if _, err := store.getConversation(t.Context(), second); err != nil {
		t.Fatal("乙聊天被误删", err)
	}
}
