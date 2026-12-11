package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"

	"github.com/go-chi/chi/v5"
)

type chatInput struct {
	Messages          []ChatTurn        `json:"messages"`
	ConversationID    string            `json:"conversation_id"`
	WebSearch         *bool             `json:"web_search"`
	Thinking          bool              `json:"thinking"`
	AttachmentIDs     []string          `json:"attachment_ids"`
	ProjectContext    json.RawMessage   `json:"project_context"`
	WorkspaceEnabled  bool              `json:"workspace_enabled"`
	ProjectReadDenied bool              `json:"project_read_denied"`
	AllowedDrive      string            `json:"allowed_drive"`
	DevelopmentTaskID string            `json:"development_task_id"`
	DevelopmentPlan   string            `json:"-"`
	SkillContext      string            `json:"-"`
	PreviousAttempt   json.RawMessage   `json:"-"`
	RunID             string            `json:"-"`
	ApprovedMemories  approvedMemoryIDs `json:"approved_memories"`
	RetrievedMemory   string            `json:"-"`
}
type chatResult struct {
	Reply          string `json:"reply"`
	ConversationID string `json:"conversation_id"`
	ToolSteps      []any  `json:"tool_steps"`
	Reasoning      string `json:"reasoning"`
	Provider       string `json:"provider"`
	Model          string `json:"model"`
	OutputFormat   string `json:"output_format"`
}
type activeTask struct {
	cancel  context.CancelFunc
	stopped atomic.Bool
}

func (s *Server) validateChat(r *http.Request) (chatInput, Settings, int, string) {
	var input chatInput
	if err := decodeJSONLimit(r, &input, 1_000_000); err != nil {
		return input, Settings{}, 422, "聊天参数无效"
	}
	if len(input.Messages) < 1 || len(input.Messages) > 50 {
		return input, Settings{}, 422, "消息数量无效"
	}
	for _, message := range input.Messages {
		if (message.Role != "user" && message.Role != "assistant") || len([]rune(message.Content)) > 10000 ||
			strings.TrimSpace(message.Content) == "" {
			return input, Settings{}, 422, "消息内容无效"
		}
	}
	if input.Messages[len(input.Messages)-1].Role != "user" {
		return input, Settings{}, 422, "最后一条必须是用户消息"
	}
	if input.ConversationID != "" && !uuidPattern.MatchString(input.ConversationID) {
		return input, Settings{}, 422, "聊天编号无效"
	}
	if input.AllowedDrive != "" && (len(input.AllowedDrive) != 3 || input.AllowedDrive[0] < 'A' || input.AllowedDrive[0] > 'Z' || input.AllowedDrive[1:] != ":\\") {
		return input, Settings{}, 422, "允许磁盘格式无效"
	}
	if input.DevelopmentTaskID != "" {
		if !uuidPattern.MatchString(input.DevelopmentTaskID) || input.ConversationID == "" {
			return input, Settings{}, 422, "开发任务编号无效"
		}
		item, err := s.store.devTask(r.Context(), input.ConversationID, input.DevelopmentTaskID)
		if err != nil || item.Status != "active" {
			return input, Settings{}, 422, "开发任务不存在或已完成"
		}
		raw, _ := json.Marshal(item)
		input.DevelopmentPlan = string(raw)
	}
	if input.ConversationID != "" {
		var err error
		input.SkillContext, err = s.store.skillContext(r.Context(), input.ConversationID)
		if err != nil {
			return input, Settings{}, 500, "读取当前聊天技能失败"
		}
	}
	if len(input.AttachmentIDs) > 20 {
		return input, Settings{}, 422, "附件数量无效"
	}
	for _, id := range input.AttachmentIDs {
		if !uuidPattern.MatchString(id) {
			return input, Settings{}, 422, "附件编号无效"
		}
		var found int
		err := s.store.db.QueryRowContext(r.Context(), "SELECT 1 FROM attachments WHERE id=? AND conversation_id=?", id, input.ConversationID).Scan(&found)
		if err != nil {
			return input, Settings{}, 422, "附件不属于当前聊天"
		}
	}
	if len(input.ProjectContext) > 800000 {
		return input, Settings{}, 422, "项目快照过大"
	}
	config, err := s.settings.load()
	if err != nil {
		return input, Settings{}, 503, "无法读取 Windows 凭据"
	}
	if config.chatKey() == "" {
		return input, config, 422, "请先在 API 设置中填写当前聊天服务的密钥。"
	}
	limit, err := s.store.tokenLimit(r.Context())
	if err != nil {
		return input, config, 500, "读取用量限制失败"
	}
	if limit > 0 {
		used, err := s.store.dailyTokenTotal(r.Context())
		if err != nil {
			return input, config, 500, "读取今日用量失败"
		}
		if used >= limit {
			return input, config, 429, "已达到你设置的每日 token 上限，可在用量面板调整"
		}
	}
	search := true
	if input.WebSearch != nil {
		search = *input.WebSearch
	}
	if search && config.SearchEnabled && config.searchKey() == "" {
		return input, config, 422, "请配置当前搜索服务密钥，或关闭联网搜索"
	}
	if input.ConversationID == "" {
		if !input.ApprovedMemories.empty() {
			return input, config, 422, "新聊天没有可使用的旧记忆"
		}
		id, err := newUUID()
		if err != nil {
			return input, config, 500, "无法创建聊天编号"
		}
		input.ConversationID = id
	}
	if !input.ApprovedMemories.empty() {
		if !localSettingsRequest(r) {
			return input, config, 403, "拒绝跨来源记忆请求"
		}
		chat, err := s.store.getConversation(r.Context(), input.ConversationID)
		if err != nil {
			return input, config, 422, "当前聊天不存在，无法使用记忆"
		}
		input.RetrievedMemory, err = s.store.approvedMemoryContext(r.Context(), chat,
			input.Messages[len(input.Messages)-1].Content, input.ApprovedMemories)
		if err != nil {
			return input, config, 422, "记忆已变化，请重新预览后发送"
		}
	} else if input.ConversationID != "" {
		chat, err := s.store.getConversation(r.Context(), input.ConversationID)
		if err == nil && (chat.IsolatedMemoryEnabled || chat.SharedMemoryEnabled) {
			input.RetrievedMemory, err = s.store.automaticMemoryContext(r.Context(), chat,
				input.Messages[len(input.Messages)-1].Content)
			if err != nil {
				return input, config, 500, "检索记忆失败"
			}
		}
	}
	return input, config, 0, ""
}
func modelError(err error, config Settings) string {
	var provider providerError
	if errors.As(err, &provider) {
		switch provider.Status {
		case 401, 403:
			return "聊天服务鉴权失败，请检查 API 密钥与模型权限。"
		case 429:
			if config.Provider == "zhipu" && provider.Code == "1305" {
				return "智谱模型当前繁忙（1305），请稍后重试或切换聊天模型。"
			}
			if provider.Code != "" {
				return config.Provider + " 返回 429；业务错误码：" + provider.Code + "。请检查余额、限额或服务状态。"
			}
			return config.Provider + " 返回 429，请检查余额、限额或服务状态。"
		case 400:
			return "聊天服务拒绝请求，请检查模型编号。"
		default:
			return fmt.Sprintf("聊天服务暂不可用（HTTP %d）。", provider.Status)
		}
	}
	if errors.Is(err, context.Canceled) {
		return "对话内容被主动停止"
	}
	return "模型连接或响应失败，请稍后重试。"
}
func (s *Server) runChat(ctx context.Context, input chatInput, config Settings, taskID string, emit func(map[string]any) error) (chatResult, error) {
	result := chatResult{ConversationID: input.ConversationID, ToolSteps: []any{},
		Provider: config.Provider, Model: config.modelName(), OutputFormat: "markdown"}
	chatID := input.ConversationID
	if input.DevelopmentTaskID != "" {
		s.store.recordDevEvent(context.Background(), input.DevelopmentTaskID, "run_start", "开始执行开发任务", map[string]any{"model": config.modelName()})
	}
	chat, err := s.store.getConversation(ctx, chatID)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			return result, err
		}
		// 不存在的会话按旧版规则在保存第一条用户消息时创建。
		chat = nil
	}
	inputFormat := "markdown"
	if chat != nil {
		inputFormat = chat.InputFormat
		result.OutputFormat = chat.OutputFormat
	}
	text := input.Messages[len(input.Messages)-1].Content
	messageID, err := s.store.saveUserTurn(ctx, chatID, text, inputFormat)
	if err != nil {
		return result, err
	}
	runID := taskID
	if runID == "" {
		runID, err = newUUID()
		if err != nil {
			return result, err
		}
	}
	if err := s.store.beginRun(ctx, runID, chatID, messageID); err != nil {
		return result, err
	}
	input.RunID = runID
	runStatus, runError := "failed", "任务未完成"
	defer func() { s.store.finishRun(context.Background(), runID, runStatus, runError) }()
	if err := s.appendRecord(chatID, "用户", text); err != nil {
		_ = s.store.failUserTurn(context.Background(), messageID, "Markdown 记录写入失败")
		return result, err
	}
	if err := s.appendRecord(chatID, "API 使用说明", fmt.Sprintf("聊天：%s / %s", config.Provider, config.modelName())+string([]byte{10, 10})+"搜索权限：按本轮设置；实际调用见工具记录。"); err != nil {
		_ = s.store.failUserTurn(context.Background(), messageID, "Markdown 记录写入失败")
		return result, err
	}
	thinking := input.Thinking && config.Provider == "deepseek"
	history, err := s.store.recentTurns(ctx, chatID, thinking)
	if err != nil {
		return result, err
	}
	previous, err := s.store.previousAttempt(ctx, chatID, messageID)
	if err != nil {
		return result, err
	}
	if previous != nil {
		raw, _ := json.Marshal(previous)
		input.PreviousAttempt = raw
	}
	modelResult, steps, err := s.runAgent(ctx, history, input, chat, config, chatID, result.OutputFormat, taskID, emit)
	s.store.recordUsage(context.Background(), chatID, config.Provider, config.modelName(), modelResult.Usage)
	for _, step := range steps {
		result.ToolSteps = append(result.ToolSteps, step)
	}
	if err != nil {
		if errors.Is(ctx.Err(), context.Canceled) {
			runStatus, runError = "stopped", "用户停止本轮执行"
			s.store.recordDevEvent(context.Background(), input.DevelopmentTaskID, "stopped", "用户停止本轮执行", map[string]any{})
			if modelResult.Reply != "" {
				_ = s.appendRecord(chatID, "助手（已停止，内容不完整）", modelResult.Reply)
			}
			_ = s.appendRecord(chatID, "状态", "用户停止生成")
			_ = s.store.saveAssistantWithSteps(context.Background(), chatID, "对话内容被主动停止", "", "", "", result.OutputFormat, steps, false)
			_ = s.appendRecord(chatID, "助手", "对话内容被主动停止")
			return result, context.Canceled
		}
		_ = s.store.failUserTurn(context.Background(), messageID, modelError(err, config))
		runError = modelError(err, config)
		s.store.recordDevEvent(context.Background(), input.DevelopmentTaskID, "failed", "本轮执行失败", map[string]any{})
		_ = s.appendRecord(chatID, "错误", "Agent 执行失败")
		return result, err
	}
	result.Reply, result.Reasoning = modelResult.Reply, modelResult.Reasoning
	if result.OutputFormat == "json" {
		var parsed any
		if json.Unmarshal([]byte(result.Reply), &parsed) != nil {
			parsed = map[string]any{"answer": result.Reply}
		} else if _, ok := parsed.(map[string]any); !ok {
			parsed = map[string]any{"answer": parsed}
		}
		encoded, _ := json.Marshal(parsed)
		result.Reply = string(encoded)
	}
	toolFailed := false
	for _, step := range steps {
		if failedToolResult(step.Result) {
			toolFailed = true
			_ = s.store.failUserTurn(ctx, messageID, "工具 "+step.Name+" 执行失败")
			break
		}
	}
	if err := s.store.saveAssistantWithSteps(ctx, chatID, result.Reply, result.Reasoning, config.Provider, config.modelName(), result.OutputFormat, steps, toolFailed); err != nil {
		return result, err
	}
	if toolFailed {
		runError = "工具调用失败"
	}
	if result.Reasoning != "" {
		if err := s.appendRecord(chatID, "思考过程", result.Reasoning); err != nil {
			return result, err
		}
	}
	if err := s.appendRecord(chatID, "助手", result.Reply); err != nil {
		return result, err
	}
	s.store.recordDevEvent(context.Background(), input.DevelopmentTaskID, "run_done", "本轮回答已完成", map[string]any{"tool_count": len(steps)})
	if !toolFailed {
		runStatus, runError = "done", ""
	}
	return result, nil
}
func (s *Server) plainChat(w http.ResponseWriter, r *http.Request) {
	input, config, status, detail := s.validateChat(r)
	if status != 0 {
		sendError(w, status, detail)
		return
	}
	result, err := s.runChat(r.Context(), input, config, "", func(map[string]any) error { return nil })
	if err != nil {
		sendError(w, 502, modelError(err, config))
		return
	}
	sendJSON(w, 200, result)
}
func writeSSE(w http.ResponseWriter, event map[string]any) error {
	raw, err := json.Marshal(event)
	if err != nil {
		return err
	}
	if _, err = w.Write(append(append([]byte("data: "), raw...), 10, 10)); err != nil {
		return err
	}
	if flusher, ok := w.(http.Flusher); ok {
		flusher.Flush()
	}
	return nil
}
func (s *Server) streamChat(w http.ResponseWriter, r *http.Request) {
	input, config, status, detail := s.validateChat(r)
	if status != 0 {
		sendError(w, status, detail)
		return
	}
	ctx, cancel := context.WithCancel(r.Context())
	defer cancel()
	taskID, err := newUUID()
	if err != nil {
		sendError(w, 500, "无法创建任务编号")
		return
	}
	task := &activeTask{cancel: cancel}
	s.taskMu.Lock()
	s.tasks[taskID] = task
	s.taskMu.Unlock()
	defer func() { s.taskMu.Lock(); delete(s.tasks, taskID); s.taskMu.Unlock() }()
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	if writeSSE(w, map[string]any{"type": "start", "task_id": taskID}) != nil {
		return
	}
	result, err := s.runChat(ctx, input, config, taskID, func(event map[string]any) error { return writeSSE(w, event) })
	if err != nil {
		if task.stopped.Load() {
			_ = writeSSE(w, map[string]any{"type": "cancelled", "task_id": taskID, "tool_steps": result.ToolSteps})
			return
		}
		_ = writeSSE(w, map[string]any{"type": "error", "message": modelError(err, config)})
		return
	}
	_ = writeSSE(w, map[string]any{"type": "done", "data": result})
}
func (s *Server) cancelTask(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "task_id")
	if !uuidPattern.MatchString(id) {
		sendError(w, 422, "任务编号无效")
		return
	}
	s.taskMu.Lock()
	task := s.tasks[id]
	if task != nil {
		task.stopped.Store(true)
		task.cancel()
	}
	s.taskMu.Unlock()
	if task == nil {
		sendJSON(w, 202, map[string]string{"status": "not_running"})
		return
	}
	sendJSON(w, 202, map[string]string{"status": "cancelling"})
}
