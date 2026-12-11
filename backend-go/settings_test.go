package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type memoryVault struct{ values map[string]string }

func (v *memoryVault) Read(name string) (string, error) { return v.values[name], nil }
func (v *memoryVault) Write(name, value string) error   { v.values[name] = value; return nil }
func (v *memoryVault) Delete(name string) error         { delete(v.values, name); return nil }

func settingsCall(handler http.Handler, method, path, body, origin string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, bytes.NewBufferString(body))
	request.Host = "127.0.0.1:8000"
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if origin != "" {
		request.Header.Set("Origin", origin)
	}
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	return recorder
}
func TestSettingsReadWriteKeepsSecretsAcrossReload(t *testing.T) {
	t.Setenv("DEEPSEEK_API_KEY", "test-secret")
	server, cleanup := testServer(t)
	defer cleanup()
	vault := &memoryVault{values: map[string]string{}}
	server.settings = &settingsService{vault: vault}
	handler := server.routes()
	initial := settingsCall(handler, "GET", "/chat/settings", "", "")
	if initial.Code != 200 {
		t.Fatal(initial.Code, initial.Body)
	}
	if strings.Contains(initial.Body.String(), "test-secret") {
		t.Fatal("secret leaked")
	}
	var public map[string]any
	if err := json.Unmarshal(initial.Body.Bytes(), &public); err != nil {
		t.Fatal(err)
	}
	if public["chat_configured"] != true {
		t.Fatal(public)
	}
	payload := defaultSettings()
	raw, err := json.Marshal(payload)
	if err != nil {
		t.Fatal(err)
	}
	saved := settingsCall(handler, "POST", "/chat/settings", string(raw), "http://127.0.0.1:8000")
	if saved.Code != 200 {
		t.Fatal(saved.Code, saved.Body)
	}
	if vault.values["deepseek_key"] != "test-secret" {
		t.Fatal("first save lost env key")
	}
	if strings.Contains(saved.Body.String(), "test-secret") {
		t.Fatal("secret leaked after save")
	}
	// 模拟重启：不再依赖环境变量，直接从同一凭据读取设置。
	t.Setenv("DEEPSEEK_API_KEY", "")
	reloaded, err := (&settingsService{vault: vault}).load()
	if err != nil || reloaded.chatKey() != "test-secret" {
		t.Fatalf("reload lost key: %v", err)
	}
	if response := settingsCall(handler, "POST", "/chat/settings", string(raw), ""); response.Code != 409 {
		t.Fatalf("stale revision: %d", response.Code)
	}
}
func TestSettingsRejectCrossOriginAndUnsafeURL(t *testing.T) {
	server, cleanup := testServer(t)
	defer cleanup()
	server.settings = &settingsService{vault: &memoryVault{values: map[string]string{}}}
	handler := server.routes()
	if response := settingsCall(handler, "GET", "/chat/settings", "", "http://evil.example"); response.Code != 403 {
		t.Fatalf("cross origin: %d", response.Code)
	}
	for _, address := range []string{"http://example.com/v1", "https://localhost/v1", "https://127.0.0.1/v1", "https://10.0.0.1/v1"} {
		if isValidAPIURL(address, false) {
			t.Fatalf("accepted unsafe URL %s", address)
		}
	}
	if !isValidAPIURL("https://api.example.com/v1", false) {
		t.Fatal("rejected valid URL")
	}
}

type okModel struct{}

func (okModel) Stream(_ context.Context, _ Settings, _ []ChatTurn, _ bool, _ func(map[string]any) error) (modelResult, error) {
	return modelResult{Reply: "OK"}, nil
}
func TestSettingsConnectionTestRoute(t *testing.T) {
	server, cleanup := testServer(t)
	defer cleanup()
	server.settings = &settingsService{vault: &memoryVault{values: map[string]string{
		"settings": `{"provider":"deepseek","search_enabled":false}`, "deepseek_key": "test-only",
	}}}
	server.model = okModel{}
	t.Setenv("DEEPSEEK_API_KEY", "test-only")
	handler := server.routes()
	chat := settingsCall(handler, "POST", "/chat/settings/test", `{"kind":"chat"}`, "http://127.0.0.1:8000")
	if chat.Code != 200 || !strings.Contains(chat.Body.String(), `"ok":true`) {
		t.Fatal(chat.Code, chat.Body)
	}
	search := settingsCall(handler, "POST", "/chat/settings/test", `{"kind":"search"}`, "")
	if search.Code != 422 {
		t.Fatal(search.Code, search.Body)
	}
}
