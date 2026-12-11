package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"time"
)

var permissionOperations = map[string]bool{
	"find_project": true, "select_project": true, "create_project_folder": true,
	"list": true, "search": true, "read": true, "write": true, "mkdir": true,
	"move": true, "copy": true, "delete": true, "save_artifact": true,
	"run": true, "terminal": true,
}

var permissionTags = map[string]bool{
	"sensitive_path": true, "hidden_path": true, "many_files": true,
	"overwrite": true, "network_possible": true, "code_execution": true,
	"destructive": true, "large_content": true,
}

// 评分请求只包含固定类别标签；路径、命令、文件内容和用途不离开本机。
func (s *Server) scorePermission(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源权限评分请求")
		return
	}
	var input struct {
		Operation string   `json:"operation"`
		Tags      []string `json:"tags"`
	}
	if decodeJSON(r, &input) != nil || !permissionOperations[input.Operation] || len(input.Tags) > 8 {
		sendError(w, 422, "权限评分参数无效")
		return
	}
	for _, tag := range input.Tags {
		if !permissionTags[tag] {
			sendError(w, 422, "权限风险标签无效")
			return
		}
	}
	settings, err := s.settings.load()
	if err != nil || settings.chatKey() == "" {
		sendError(w, 503, "聊天模型未配置，无法进行 AI 权限评分")
		return
	}
	data, _ := json.Marshal(input)
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
	defer cancel()
	result, err := s.model.Stream(ctx, settings, []ChatTurn{
		{Role: "system", Content: "你是 Windows 操作权限风险评估器。输入只有固定操作类别和风险标签，没有真实文件路径或内容。按 0 到 10 的整数评分，10 最高；不确定就评 10。只返回 JSON 对象，字段 score 为整数、reason 为一句简短中文理由。"},
		{Role: "user", Content: string(data)},
	}, false, func(map[string]any) error { return nil })
	if err != nil {
		sendError(w, 503, "AI 权限评分暂不可用")
		return
	}
	text := strings.TrimSpace(result.Reply)
	text = strings.TrimPrefix(text, "```json")
	text = strings.TrimPrefix(text, "```")
	text = strings.TrimSuffix(strings.TrimSpace(text), "```")
	var rating struct {
		Score  int    `json:"score"`
		Reason string `json:"reason"`
	}
	decoder := json.NewDecoder(strings.NewReader(strings.TrimSpace(text)))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&rating) != nil || decoder.Decode(new(any)) != io.EOF ||
		rating.Score < 0 || rating.Score > 10 || len([]rune(rating.Reason)) > 120 || strings.TrimSpace(rating.Reason) == "" {
		sendError(w, 503, "AI 权限评分格式无效")
		return
	}
	sendJSON(w, 200, rating)
}
