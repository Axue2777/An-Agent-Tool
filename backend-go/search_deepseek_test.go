package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestDeepSeekSearchUsesChatKeyAndMapsSources(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/tools/search" || r.Header.Get("Authorization") != "Bearer ds-test" {
			t.Error("wrong DeepSeek search endpoint or key")
		}
		var body struct {
			Query string `json:"query"`
			Count int    `json:"count"`
		}
		if json.NewDecoder(r.Body).Decode(&body) != nil || body.Query != "Vue 文档" || body.Count != 10 {
			t.Error("wrong search request")
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"results":[{"title":"Vue","url":"https://vuejs.org/guide/#intro","summary":"官方指南","date":null},{"title":"重复","url":"https://vuejs.org/guide/","snippet":"重复"},{"title":"无效","url":"file:///secret"}]}`))
	}))
	defer server.Close()
	result := searchDeepSeek(context.Background(), "Vue 文档", "ds-test", server.URL+"/v1/tools/search")
	if result["provider"] != "deepseek" {
		t.Fatalf("wrong provider: %v", result)
	}
	sources := result["sources"].([]map[string]any)
	if len(sources) != 1 || sources[0]["snippet"] != "官方指南" {
		t.Fatalf("wrong sources: %v", sources)
	}
}

func TestDeepSeekSearchKeyFollowsProvider(t *testing.T) {
	config := defaultSettings()
	config.Keys["deepseek_key"] = "ds-test"
	if config.searchKey() != "ds-test" || config.public()["search_configured"] != true {
		t.Fatal("DeepSeek search key not reused")
	}
	config.Provider = "zhipu"
	if config.searchKey() != "" || config.public()["search_configured"] != false {
		t.Fatal("Zhipu search unexpectedly used DS key")
	}
}

func TestCapabilityFallbackRequiresExplicitOptIn(t *testing.T) {
	config := defaultSettings()
	config.Keys["deepseek_key"] = "ds-test"
	config.Keys["zhipu_key"] = "zp-test"
	if config.capabilityProvider("search") != "deepseek" || config.capabilityProvider("vision") != "deepseek" || config.capabilityProvider("image") != "" {
		t.Fatal("DeepSeek mode leaked to another provider without opt-in")
	}
	config.FallbackEnabled = true
	if config.capabilityProvider("image") != "zhipu" {
		t.Fatal("image fallback unavailable after opt-in")
	}
	config.Provider = "qwen"
	config.Keys["qwen_key"] = "qwen-test"
	if config.capabilityProvider("search") != "zhipu" || config.capabilityProvider("vision") != "qwen" {
		t.Fatal("native capability should precede approved fallback")
	}
	config.FallbackEnabled = false
	if config.capabilityProvider("search") != "" {
		t.Fatal("search fallback remained enabled")
	}
}
