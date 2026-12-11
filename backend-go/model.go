package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"sort"
	"strings"
	"time"
)

type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}
type modelResult struct {
	Reply     string
	Reasoning string
	ToolCalls []ToolCall
	Usage     tokenUsage
}
type modelStreamer interface {
	Stream(ctx context.Context, settings Settings, messages []ChatTurn, thinking bool, emit func(map[string]any) error) (modelResult, error)
}
type toolRoundModel interface {
	StreamTools(ctx context.Context, settings Settings, messages []ChatTurn, thinking bool, tools []map[string]any, choice string, emit func(map[string]any) error) (modelResult, error)
}
type httpModel struct{ client *http.Client }

func newHTTPModel() *httpModel {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil // 不继承进程代理环境变量，沿用旧版直连设置。
	transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext
	return &httpModel{client: &http.Client{Transport: transport, Timeout: 2 * time.Minute}}
}

type providerChunk struct {
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
	} `json:"usage"`
	Choices []struct {
		Delta struct {
			Content   string `json:"content"`
			Reasoning string `json:"reasoning_content"`
			ToolCalls []struct {
				Index    int    `json:"index"`
				ID       string `json:"id"`
				Function struct {
					Name      string `json:"name"`
					Arguments string `json:"arguments"`
				} `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason *string `json:"finish_reason"`
	} `json:"choices"`
}
type providerError struct {
	Status int
	Code   string
}

func (e providerError) Error() string { return "模型服务返回错误" }
func (m *httpModel) Stream(ctx context.Context, settings Settings, messages []ChatTurn, thinking bool, emit func(map[string]any) error) (modelResult, error) {
	return m.StreamTools(ctx, settings, messages, thinking, nil, "none", emit)
}
func (m *httpModel) StreamTools(ctx context.Context, settings Settings, messages []ChatTurn, thinking bool, tools []map[string]any, choice string, emit func(map[string]any) error) (modelResult, error) {
	out := modelResult{ToolCalls: []ToolCall{}}
	base := strings.TrimRight(settings.chatURL(), "/")
	payload := map[string]any{"model": settings.modelName(), "messages": messages, "stream": true}
	if tools != nil {
		payload["tools"] = tools
		payload["tool_choice"] = choice
	}
	if settings.Provider == "deepseek" {
		state := "disabled"
		if thinking {
			state = "enabled"
		}
		payload["thinking"] = map[string]string{"type": state}
	}
	body, err := json.Marshal(payload)
	if err != nil {
		return out, err
	}
	request, err := http.NewRequestWithContext(ctx, "POST", base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	request.Header.Set("Authorization", "Bearer "+settings.chatKey())
	request.Header.Set("Content-Type", "application/json")
	response, err := m.client.Do(request)
	if err != nil {
		return out, err
	}
	defer response.Body.Close()
	if response.StatusCode != 200 {
		// 只提取数字业务码，不回传供应商错误正文或请求中的密钥。
		body, _ := io.ReadAll(io.LimitReader(response.Body, 8192))
		var issue struct {
			Error struct {
				Code any `json:"code"`
			} `json:"error"`
		}
		_ = json.Unmarshal(body, &issue)
		code := fmt.Sprint(issue.Error.Code)
		if len(code) > 6 || strings.Trim(code, "0123456789") != "" {
			code = ""
		}
		return out, providerError{Status: response.StatusCode, Code: code}
	}
	if err := emit(map[string]any{"type": "round_start"}); err != nil {
		return out, err
	}
	scanner := bufio.NewScanner(response.Body)
	scanner.Buffer(make([]byte, 64*1024), 1024*1024)
	calls := map[int]*ToolCall{}
	finish := ""
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		data := strings.TrimSpace(strings.TrimPrefix(line, "data:"))
		if data == "[DONE]" {
			break
		}
		var chunk providerChunk
		if json.Unmarshal([]byte(data), &chunk) != nil {
			return out, errors.New("模型流响应格式无效")
		}
		if chunk.Usage != nil {
			out.Usage = tokenUsage{Prompt: chunk.Usage.PromptTokens,
				Completion: chunk.Usage.CompletionTokens}
		}
		for _, choice := range chunk.Choices {
			if choice.FinishReason != nil {
				finish = *choice.FinishReason
			}
			for _, part := range choice.Delta.ToolCalls {
				call := calls[part.Index]
				if call == nil {
					call = &ToolCall{Type: "function"}
					calls[part.Index] = call
				}
				if part.ID != "" {
					call.ID = part.ID
				}
				call.Function.Name += part.Function.Name
				call.Function.Arguments += part.Function.Arguments
			}
			if choice.Delta.Reasoning != "" {
				out.Reasoning += choice.Delta.Reasoning
				if err := emit(map[string]any{"type": "reasoning_delta", "text": choice.Delta.Reasoning}); err != nil {
					return out, err
				}
			}
			if choice.Delta.Content != "" {
				out.Reply += choice.Delta.Content
				if err := emit(map[string]any{"type": "text_delta", "text": choice.Delta.Content}); err != nil {
					return out, err
				}
			}
		}
	}
	if err := scanner.Err(); err != nil {
		return out, err
	}
	if finish != "stop" && finish != "tool_calls" {
		return out, errors.New("模型流提前结束")
	}
	if finish == "tool_calls" && len(calls) == 0 {
		return out, errors.New("模型声明工具调用但没有参数")
	}
	indexes := make([]int, 0, len(calls))
	for index := range calls {
		indexes = append(indexes, index)
	}
	sort.Ints(indexes)
	for _, index := range indexes {
		call := *calls[index]
		if call.ID == "" || call.Function.Name == "" {
			return out, errors.New("模型工具调用缺少编号或名称")
		}
		out.ToolCalls = append(out.ToolCalls, call)
	}
	return out, nil
}
