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

func TestCompatibleModelStream(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/chat/completions" || r.Header.Get("Authorization") != "Bearer test-key" {
			t.Errorf("bad request path or auth")
			w.WriteHeader(400)
			return
		}
		var payload map[string]any
		if err := json.NewDecoder(r.Body).Decode(&payload); err != nil {
			t.Error(err)
		}
		if payload["model"] != "test-model" || payload["stream"] != true {
			t.Errorf("bad payload: %v", payload)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"reasoning_content":"思考"},"finish_reason":null}]}`)
		fmt.Fprintln(w)
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"回答"},"finish_reason":"stop"}]}`)
		fmt.Fprintln(w)
		fmt.Fprintln(w, "data: [DONE]")
		fmt.Fprintln(w)
	}))
	defer provider.Close()
	settings := defaultSettings()
	settings.Provider = "custom"
	settings.CustomBaseURL = provider.URL + "/v1"
	settings.CustomModel = "test-model"
	settings.Keys["custom_key"] = "test-key"
	events := []string{}
	result, err := newHTTPModel().Stream(context.Background(), settings, []ChatTurn{{Role: "user", Content: "你好"}}, false, func(event map[string]any) error {
		events = append(events, event["type"].(string))
		return nil
	})
	if err != nil || result.Reply != "回答" || result.Reasoning != "思考" {
		t.Fatalf("stream result: %+v %v", result, err)
	}
	if strings.Join(events, ",") != "round_start,reasoning_delta,text_delta" {
		t.Fatal(events)
	}
}
func TestIncompleteModelStreamFails(t *testing.T) {
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintln(w, `data: {"choices":[{"delta":{"content":"半句"},"finish_reason":null}]}`)
		fmt.Fprintln(w)
	}))
	defer provider.Close()
	settings := defaultSettings()
	settings.Provider = "custom"
	settings.CustomBaseURL = provider.URL
	settings.Keys["custom_key"] = "test-key"
	_, err := newHTTPModel().Stream(context.Background(), settings, []ChatTurn{{Role: "user", Content: "问题"}}, false, func(map[string]any) error { return nil })
	if err == nil {
		t.Fatal("accepted incomplete stream")
	}
}
