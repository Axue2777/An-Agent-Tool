package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

type pendingWorkspace struct {
	taskID string
	result chan map[string]any
}

func checkedWorkspaceArgs(args map[string]json.RawMessage) (string, error) {
	operation, ok := textArg(args, "operation")
	if !ok {
		return "", errors.New("文件操作缺少 operation")
	}
	path, ok := textArg(args, "path")
	if !ok || path == "" || len(path) > 500 {
		return "", errors.New("文件操作路径无效")
	}
	purpose, ok := textArg(args, "purpose")
	if !ok || strings.TrimSpace(purpose) == "" || len([]rune(purpose)) > 300 {
		return "", errors.New("文件操作需要简短用途")
	}
	allowed := map[string][]string{
		"find_project": {"query"}, "select_project": {}, "create_project_folder": {},
		"list": {}, "search": {"query"}, "read": {"offset"}, "write": {"content", "expected_sha256"},
		"mkdir": {}, "move": {"destination"}, "copy": {"destination"}, "delete": {},
		"save_artifact": {"artifact_url"}, "run": {"runtime", "run_action", "entry"},
		"terminal": {"command", "timeout_seconds"},
	}
	extras, exists := allowed[operation]
	if !exists {
		return "", errors.New("不支持的文件操作")
	}
	keys := map[string]bool{"operation": true, "path": true, "purpose": true}
	for _, name := range extras {
		keys[name] = true
	}
	for key := range args {
		if !keys[key] {
			return "", errors.New("文件操作包含多余参数")
		}
	}
	switch operation {
	case "search", "find_project":
		query, ok := textArg(args, "query")
		if !ok || len([]rune(strings.TrimSpace(query))) < 1 || len([]rune(query)) > 120 {
			return "", errors.New("搜索文字无效")
		}
	case "read":
		if raw, ok := args["offset"]; ok {
			var offset int
			if json.Unmarshal(raw, &offset) != nil || offset < 0 {
				return "", errors.New("读取偏移量无效")
			}
		}
	case "write":
		var content string
		if json.Unmarshal(args["content"], &content) != nil || len([]byte(content)) > 500000 {
			return "", errors.New("写入内容无效")
		}
		raw, ok := args["expected_sha256"]
		if !ok {
			// 新建文件可省略校验值，桌面端仍只会在目标不存在时写入。
			// 覆盖已有文件必须提供与原文匹配的哈希，不能静默覆盖。
			raw = json.RawMessage("null")
			args["expected_sha256"] = raw
		}
		if string(raw) != "null" {
			var hash string
			if json.Unmarshal(raw, &hash) != nil || !hashName.MatchString(hash) {
				return "", errors.New("原文件校验值无效")
			}
		}
	case "move", "copy":
		if _, ok := textArg(args, "destination"); !ok {
			return "", errors.New("目标路径无效")
		}
	case "save_artifact":
		if _, ok := textArg(args, "artifact_url"); !ok {
			return "", errors.New("成果地址无效")
		}
	case "run":
		runtime, okRuntime := textArg(args, "runtime")
		action, okAction := textArg(args, "run_action")
		if !okRuntime || !okAction || (runtime != "node" && runtime != "python") ||
			(action != "install" && action != "start" && action != "test" && action != "status" && action != "stop") {
			return "", errors.New("运行参数无效")
		}
		if runtime == "python" && action == "start" {
			if _, ok := textArg(args, "entry"); !ok {
				return "", errors.New("Python 启动需要入口文件")
			}
		} else if _, ok := args["entry"]; ok {
			return "", errors.New("只有 Python 启动可指定入口")
		}
	case "terminal":
		command, ok := textArg(args, "command")
		if !ok || strings.TrimSpace(command) == "" || len(command) > 2000 || strings.ContainsRune(command, 0) {
			return "", errors.New("终端命令无效")
		}
		var timeout int
		if json.Unmarshal(args["timeout_seconds"], &timeout) != nil || timeout < 1 || timeout > 180 {
			return "", errors.New("命令超时无效")
		}
	}
	return operation, nil
}
func (s *Server) requestWorkspace(ctx context.Context, taskID, chatID string, args map[string]json.RawMessage, emit func(map[string]any) error) any {
	operation, err := checkedWorkspaceArgs(args)
	if err != nil {
		return toolError(err.Error())
	}
	if taskID == "" {
		return toolError("当前请求没有桌面工作文件夹权限")
	}
	requestID, err := newUUID()
	if err != nil {
		return toolError("文件操作编号生成失败")
	}
	entry := &pendingWorkspace{taskID: taskID, result: make(chan map[string]any, 1)}
	s.pendingMu.Lock()
	s.pending[requestID] = entry
	s.pendingMu.Unlock()
	defer func() { s.pendingMu.Lock(); delete(s.pending, requestID); s.pendingMu.Unlock() }()
	var decoded map[string]any
	raw, _ := json.Marshal(args)
	_ = json.Unmarshal(raw, &decoded)
	if err := emit(map[string]any{"type": "workspace_request", "task_id": taskID, "request_id": requestID,
		"conversation_id": chatID, "operation": operation, "arguments": decoded}); err != nil {
		return toolError("文件操作确认事件发送失败")
	}
	timer := time.NewTimer(10 * time.Minute)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return toolError("用户停止文件操作")
	case <-timer.C:
		return toolError("等待文件操作确认超时")
	case result := <-entry.result:
		return result
	}
}
func (s *Server) resolveWorkspace(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源文件操作结果")
		return
	}
	taskID, requestID := chi.URLParam(r, "task_id"), chi.URLParam(r, "request_id")
	if !uuidPattern.MatchString(taskID) || !uuidPattern.MatchString(requestID) {
		sendError(w, 422, "文件操作编号无效")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 120001))
	if err != nil || len(raw) > 120000 {
		sendError(w, 413, "文件操作结果过大")
		return
	}
	var input struct {
		Result map[string]any `json:"result"`
	}
	if json.Unmarshal(raw, &input) != nil || input.Result == nil {
		sendError(w, 422, "文件操作结果无效")
		return
	}
	s.pendingMu.Lock()
	entry := s.pending[requestID]
	if entry == nil || entry.taskID != taskID {
		s.pendingMu.Unlock()
		sendError(w, 404, "文件操作请求已结束或不存在")
		return
	}
	select {
	case entry.result <- input.Result:
		delete(s.pending, requestID)
		s.pendingMu.Unlock()
		sendJSON(w, 200, map[string]bool{"accepted": true})
	default:
		s.pendingMu.Unlock()
		sendError(w, 404, "文件操作请求已结束或不存在")
	}
}
