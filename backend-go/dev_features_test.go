package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestDevelopmentTaskPersistsAndStaysInItsChat(t *testing.T) {
	s, cleanup := testServer(t)
	defer cleanup()
	request := func(method, path, body string) *httptest.ResponseRecorder {
		return settingsCall(s.routes(), method, path, body, "")
	}
	first := createTestChat(t, s)
	second := createTestChat(t, s)
	create := request(http.MethodPost, "/chat/history/"+first+"/dev-tasks",
		`{"goal":"修复 Vue 页面"}`)
	if create.Code != 201 {
		t.Fatal(create.Code, create.Body)
	}
	var task devTask
	if err := json.Unmarshal(create.Body.Bytes(), &task); err != nil {
		t.Fatal(err)
	}
	if task.Goal != "修复 Vue 页面" || len(task.Steps) != 4 {
		t.Fatal(task)
	}
	if response := request(http.MethodGet,
		"/chat/history/"+second+"/dev-tasks/"+task.ID, ""); response.Code != 404 {
		t.Fatal("另一个聊天读到了任务", response.Code)
	}
	updated, err := s.store.updateDevPlan(t.Context(), first, task.ID, []devStep{
		{Title: "检查入口文件", Status: "done"},
		{Title: "运行测试", Status: "in_progress"},
	})
	if err != nil || updated == nil {
		t.Fatal(err)
	}
	list := request(http.MethodGet, "/chat/history/"+first+"/dev-tasks", "")
	if list.Code != 200 || !strings.Contains(list.Body.String(), "运行测试") {
		t.Fatal(list.Code, list.Body)
	}
	events := request(http.MethodGet,
		"/chat/history/"+first+"/dev-tasks/"+task.ID+"/events", "")
	if events.Code != 200 || !strings.Contains(events.Body.String(), "更新任务步骤") {
		t.Fatal(events.Code, events.Body)
	}
	finish := request(http.MethodPost,
		"/chat/history/"+first+"/dev-tasks/"+task.ID+"/finish", "")
	if finish.Code != 200 {
		t.Fatal(finish.Code, finish.Body)
	}
	if _, err := s.store.updateDevPlan(t.Context(), first, task.ID,
		[]devStep{{Title: "再次修改", Status: "pending"}}); err == nil {
		t.Fatal("已完成任务仍可更新")
	}
}

func TestReusableSkillSelectionIsPerChat(t *testing.T) {
	s, cleanup := testServer(t)
	defer cleanup()
	request := func(method, path, body string) *httptest.ResponseRecorder {
		return settingsCall(s.routes(), method, path, body, "")
	}
	first := createTestChat(t, s)
	second := createTestChat(t, s)
	create := request(http.MethodPost, "/chat/skills",
		`{"name":"解释代码","description":"代码学习","instructions":"每步写功能介绍"}`)
	if create.Code != 201 {
		t.Fatal(create.Code, create.Body)
	}
	var skill agentSkill
	if err := json.Unmarshal(create.Body.Bytes(), &skill); err != nil {
		t.Fatal(err)
	}
	selectSkill := request(http.MethodPut, "/chat/history/"+first+"/skills",
		`{"skill_ids":["`+skill.ID+`"]}`)
	if selectSkill.Code != 200 {
		t.Fatal(selectSkill.Code, selectSkill.Body)
	}
	context, err := s.store.skillContext(t.Context(), first)
	if err != nil || !strings.Contains(context, "每步写功能介绍") {
		t.Fatal(err, context)
	}
	other, err := s.store.skillContext(t.Context(), second)
	if err != nil || other != "" {
		t.Fatal("技能泄漏到别的聊天", err, other)
	}
}
