package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

type devStep struct {
	Title  string `json:"title"`
	Status string `json:"status"`
}

type devTask struct {
	ID             string    `json:"id"`
	ConversationID string    `json:"conversation_id"`
	Goal           string    `json:"goal"`
	Status         string    `json:"status"`
	Steps          []devStep `json:"steps"`
	CreatedAt      string    `json:"created_at"`
	UpdatedAt      string    `json:"updated_at"`
}

func validDevSteps(steps []devStep) bool {
	if len(steps) < 1 || len(steps) > 12 {
		return false
	}
	active := 0
	for _, item := range steps {
		if strings.TrimSpace(item.Title) == "" || len([]rune(item.Title)) > 160 {
			return false
		}
		switch item.Status {
		case "pending", "done", "blocked":
		case "in_progress":
			active++
		default:
			return false
		}
	}
	return active <= 1
}

func (s *Store) devTask(ctx context.Context, chatID, taskID string) (*devTask, error) {
	var item devTask
	var raw string
	err := s.db.QueryRowContext(ctx, `SELECT id,conversation_id,goal,status,steps_json,created_at,updated_at
		FROM dev_tasks WHERE id=? AND conversation_id=?`, taskID, chatID).
		Scan(&item.ID, &item.ConversationID, &item.Goal, &item.Status, &raw, &item.CreatedAt, &item.UpdatedAt)
	if err != nil {
		return nil, err
	}
	if err := json.Unmarshal([]byte(raw), &item.Steps); err != nil {
		return nil, err
	}
	return &item, nil
}

func (s *Store) recordDevEvent(ctx context.Context, taskID, kind, summary string, detail any) {
	if taskID == "" || !uuidPattern.MatchString(taskID) {
		return
	}
	if len([]rune(summary)) > 300 {
		summary = string([]rune(summary)[:300])
	}
	raw, err := json.Marshal(detail)
	if err != nil || len(raw) > 4000 {
		raw = []byte("{}")
	}
	_, _ = s.db.ExecContext(ctx, `INSERT INTO dev_events(task_id,kind,summary,detail_json,created_at)
		VALUES(?,?,?,?,?)`, taskID, kind, summary, string(raw), time.Now().UTC().Format(time.RFC3339))
}

func (s *Server) listDevTasks(w http.ResponseWriter, r *http.Request) {
	chatID, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	rows, err := s.store.db.QueryContext(r.Context(), `SELECT id FROM dev_tasks WHERE conversation_id=? ORDER BY updated_at DESC LIMIT 20`, chatID)
	if err != nil {
		sendError(w, 500, "读取开发任务失败")
		return
	}
	ids := []string{}
	for rows.Next() {
		var id string
		if rows.Scan(&id) == nil {
			ids = append(ids, id)
		}
	}
	rows.Close()
	tasks := []devTask{}
	for _, id := range ids {
		item, err := s.store.devTask(r.Context(), chatID, id)
		if err == nil {
			tasks = append(tasks, *item)
		}
	}
	sendJSON(w, 200, map[string]any{"tasks": tasks})
}

func (s *Server) createDevTask(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源开发任务请求")
		return
	}
	chatID, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	var input struct {
		Goal string `json:"goal"`
	}
	if decodeJSON(r, &input) != nil || strings.TrimSpace(input.Goal) == "" || len([]rune(input.Goal)) > 500 {
		sendError(w, 422, "开发任务目标无效")
		return
	}
	if _, err := s.store.getConversation(r.Context(), chatID); err != nil {
		sendError(w, 404, "聊天不存在")
		return
	}
	var active int
	if err := s.store.db.QueryRowContext(r.Context(), `SELECT COUNT(*) FROM dev_tasks WHERE conversation_id=? AND status='active'`, chatID).Scan(&active); err != nil {
		sendError(w, 500, "检查开发任务失败")
		return
	}
	if active > 0 {
		sendError(w, 409, "请先完成当前开发任务")
		return
	}
	id, err := newUUID()
	if err != nil {
		sendError(w, 500, "创建任务编号失败")
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	steps := []devStep{{Title: "理解项目与目标", Status: "pending"},
		{Title: "在隔离工作区实施改动", Status: "pending"},
		{Title: "运行检查并修复失败", Status: "pending"},
		{Title: "预览差异并交付", Status: "pending"}}
	raw, _ := json.Marshal(steps)
	_, err = s.store.db.ExecContext(r.Context(), `INSERT INTO dev_tasks(id,conversation_id,goal,status,steps_json,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?)`, id, chatID, strings.TrimSpace(input.Goal), "active", string(raw), now, now)
	if err != nil {
		sendError(w, 500, "保存开发任务失败")
		return
	}
	s.store.recordDevEvent(r.Context(), id, "created", "创建开发任务", map[string]any{})
	sendJSON(w, 201, devTask{ID: id, ConversationID: chatID, Goal: strings.TrimSpace(input.Goal),
		Status: "active", Steps: steps, CreatedAt: now, UpdatedAt: now})
}

func (s *Server) getDevTask(w http.ResponseWriter, r *http.Request) {
	chatID, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	id := chi.URLParam(r, "dev_task_id")
	if !uuidPattern.MatchString(id) {
		sendError(w, 422, "任务编号无效")
		return
	}
	item, err := s.store.devTask(r.Context(), chatID, id)
	if errors.Is(err, sql.ErrNoRows) {
		sendError(w, 404, "开发任务不存在")
		return
	}
	if err != nil {
		sendError(w, 500, "读取开发任务失败")
		return
	}
	sendJSON(w, 200, item)
}

func (s *Server) listDevEvents(w http.ResponseWriter, r *http.Request) {
	chatID, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	id := chi.URLParam(r, "dev_task_id")
	if !uuidPattern.MatchString(id) {
		sendError(w, 422, "任务编号无效")
		return
	}
	if _, err := s.store.devTask(r.Context(), chatID, id); err != nil {
		sendError(w, 404, "开发任务不存在")
		return
	}
	rows, err := s.store.db.QueryContext(r.Context(), `SELECT id,kind,summary,detail_json,created_at
		FROM dev_events WHERE task_id=? ORDER BY id DESC LIMIT 100`, id)
	if err != nil {
		sendError(w, 500, "读取执行记录失败")
		return
	}
	defer rows.Close()
	events := []map[string]any{}
	for rows.Next() {
		var eventID int64
		var kind, summary, raw, created string
		if rows.Scan(&eventID, &kind, &summary, &raw, &created) != nil {
			sendError(w, 500, "执行记录损坏")
			return
		}
		var detail any
		_ = json.Unmarshal([]byte(raw), &detail)
		events = append(events, map[string]any{"id": eventID, "kind": kind, "summary": summary,
			"detail": detail, "created_at": created})
	}
	sendJSON(w, 200, map[string]any{"events": events})
}

func (s *Server) finishDevTask(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源开发任务请求")
		return
	}
	chatID, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	id := chi.URLParam(r, "dev_task_id")
	if !uuidPattern.MatchString(id) {
		sendError(w, 422, "任务编号无效")
		return
	}
	result, err := s.store.db.ExecContext(r.Context(), `UPDATE dev_tasks SET status='completed',updated_at=? WHERE id=? AND conversation_id=?`,
		time.Now().UTC().Format(time.RFC3339), id, chatID)
	if err != nil {
		sendError(w, 500, "完成任务失败")
		return
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		sendError(w, 404, "开发任务不存在")
		return
	}
	s.store.recordDevEvent(r.Context(), id, "completed", "开发任务已标记完成", map[string]any{})
	sendJSON(w, 200, map[string]any{"completed": true})
}

func (s *Store) updateDevPlan(ctx context.Context, chatID, taskID string, steps []devStep) (any, error) {
	if !validDevSteps(steps) {
		return nil, errors.New("任务步骤须为 1 至 12 项，每项只允许一个进行中")
	}
	item, err := s.devTask(ctx, chatID, taskID)
	if err != nil || item.Status != "active" {
		return nil, errors.New("开发任务不存在或已完成")
	}
	raw, _ := json.Marshal(steps)
	_, err = s.db.ExecContext(ctx, `UPDATE dev_tasks SET steps_json=?,updated_at=? WHERE id=? AND conversation_id=?`,
		string(raw), time.Now().UTC().Format(time.RFC3339), taskID, chatID)
	if err != nil {
		return nil, err
	}
	s.recordDevEvent(ctx, taskID, "plan", "更新任务步骤", map[string]any{"steps": steps})
	return map[string]any{"task_id": taskID, "steps": steps}, nil
}
