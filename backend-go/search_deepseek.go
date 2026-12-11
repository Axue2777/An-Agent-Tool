package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

func searchForProvider(ctx context.Context, query string, config Settings) map[string]any {
	if config.capabilityProvider("search") == "deepseek" {
		return searchDeepSeek(ctx, query, config.Keys["deepseek_key"], "https://api.deepseek.com/v1/tools/search")
	}
	if config.capabilityProvider("search") != "zhipu" {
		return toolError("当前服务没有已接入的搜索接口；请配置密钥或开启跨服务商辅助")
	}
	return searchWeb(ctx, query, config.Keys["zhipu_key"], "https://open.bigmodel.cn/api/paas/v4/web_search")
}

// 独立搜索接口与聊天共用 DeepSeek 密钥；只向模型返回标题、真实网址和摘要。
func searchDeepSeek(ctx context.Context, query, key, endpoint string) map[string]any {
	term := strings.TrimSpace(query)
	if term == "" || len([]rune(term)) > 128 {
		return toolError("DeepSeek 搜索词须为 1 至 128 字")
	}
	if key == "" {
		return toolError("请先配置 DeepSeek API 密钥")
	}
	body, _ := json.Marshal(map[string]any{"query": term, "count": 10, "need_content": false})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return toolError("DeepSeek 搜索请求创建失败")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	resp, err := directClient(20 * time.Second).Do(req)
	if err != nil {
		return toolError("DeepSeek 搜索连接失败或超时")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return toolError(fmt.Sprintf("DeepSeek 搜索返回 HTTP %d；请检查密钥、余额或接口权限", resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if err != nil || len(raw) > 2*1024*1024 {
		return toolError("DeepSeek 搜索响应过大或无法读取")
	}
	var payload struct {
		Results []json.RawMessage `json:"results"`
	}
	if json.Unmarshal(raw, &payload) != nil || payload.Results == nil {
		return toolError("DeepSeek 没有返回预期的搜索结果列表")
	}
	sources := []map[string]any{}
	seen := map[string]bool{}
	for _, item := range payload.Results {
		if len(sources) >= 10 {
			break
		}
		var entry struct {
			Title   string  `json:"title"`
			URL     string  `json:"url"`
			Snippet string  `json:"snippet"`
			Summary string  `json:"summary"`
			Date    *string `json:"date"`
		}
		if json.Unmarshal(item, &entry) != nil || !validSearchURL(entry.URL) {
			continue
		}
		parsed, _ := url.Parse(entry.URL)
		parsed.Fragment = ""
		link := parsed.String()
		if seen[link] {
			continue
		}
		seen[link] = true
		title := entry.Title
		if title == "" {
			title = "未命名网页"
		}
		snippet := entry.Summary
		if snippet == "" {
			snippet = entry.Snippet
		}
		if len([]rune(title)) > 200 {
			title = string([]rune(title)[:200])
		}
		if len([]rune(snippet)) > 2000 {
			snippet = string([]rune(snippet)[:2000])
		}
		sources = append(sources, map[string]any{"title": title, "url": link, "snippet": snippet, "published_date": entry.Date})
	}
	return map[string]any{"provider": "deepseek", "query": term, "sources": sources}
}
