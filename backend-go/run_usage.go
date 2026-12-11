package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"strings"
	"time"
)

type tokenUsage struct {
	Prompt     int  `json:"prompt_tokens"`
	Completion int  `json:"completion_tokens"`
	Estimated  bool `json:"estimated"`
}

func (u *tokenUsage) add(other tokenUsage) {
	u.Prompt += other.Prompt
	u.Completion += other.Completion
	u.Estimated = u.Estimated || other.Estimated
}

func (s *Store) beginRun(ctx context.Context, id, chatID string, messageID int64) error {
	now := utcNow()
	_, err := s.db.ExecContext(ctx, `INSERT INTO execution_runs(id,conversation_id,user_message_id,status,started_at,updated_at)
		VALUES(?,?,?,'running',?,?)`, id, chatID, messageID, now, now)
	return err
}

// 成功的工具步骤立即落库；重启后不依赖模型猜测哪些操作已做过。
func (s *Store) recordRunStep(ctx context.Context, id string, step ToolStep) error {
	var args map[string]json.RawMessage
	_ = json.Unmarshal([]byte(step.Arguments), &args)
	brief := map[string]any{"name": step.Name, "succeeded": !failedToolResult(step.Result)}
	for _, key := range []string{"operation", "path", "destination", "query", "run_action"} {
		if raw, ok := args[key]; ok && len(raw) <= 500 {
			brief[key] = raw
		}
	}
	if result, ok := step.Result.(map[string]any); ok {
		for _, key := range []string{"sha256", "action", "error", "next_offset"} {
			if value, exists := result[key]; exists {
				brief[key] = value
			}
		}
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var raw string
	if err := tx.QueryRowContext(ctx, "SELECT steps_json FROM execution_runs WHERE id=?", id).Scan(&raw); err != nil {
		return err
	}
	steps := []map[string]any{}
	if err := json.Unmarshal([]byte(raw), &steps); err != nil {
		return err
	}
	steps = append(steps, brief)
	encoded, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, "UPDATE execution_runs SET steps_json=?,updated_at=? WHERE id=?", string(encoded), utcNow(), id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) finishRun(ctx context.Context, id, status, detail string) {
	if id == "" {
		return
	}
	if len([]rune(detail)) > 500 {
		detail = string([]rune(detail)[:500])
	}
	_, _ = s.db.ExecContext(ctx, "UPDATE execution_runs SET status=?,error=?,updated_at=? WHERE id=?",
		status, detail, utcNow(), id)
}

func (s *Server) listRuns(w http.ResponseWriter, r *http.Request) {
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	rows, err := s.store.db.QueryContext(r.Context(), `SELECT id,user_message_id,status,steps_json,error,started_at,updated_at
		FROM execution_runs WHERE conversation_id=? ORDER BY started_at DESC LIMIT 20`, id)
	if err != nil {
		sendError(w, 500, "读取任务记录失败")
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var runID, status, raw, detail, started, updated string
		var messageID int64
		if rows.Scan(&runID, &messageID, &status, &raw, &detail, &started, &updated) != nil {
			sendError(w, 500, "读取任务记录失败")
			return
		}
		items = append(items, map[string]any{"id": runID, "user_message_id": messageID,
			"status": status, "steps": json.RawMessage(raw), "error": detail,
			"started_at": started, "updated_at": updated})
	}
	sendJSON(w, 200, map[string]any{"runs": items})
}

func (s *Store) dailyTokenTotal(ctx context.Context) (int, error) {
	now := time.Now().Local()
	start := time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()).UTC().Format(time.RFC3339)
	var total int
	err := s.db.QueryRowContext(ctx, "SELECT COALESCE(SUM(prompt_tokens+completion_tokens),0) FROM usage_events WHERE created_at>=?", start).Scan(&total)
	return total, err
}

func (s *Store) tokenLimit(ctx context.Context) (int, error) {
	var limit int
	err := s.db.QueryRowContext(ctx, "SELECT CAST(value AS INTEGER) FROM app_preferences WHERE key='daily_token_limit'").Scan(&limit)
	if err == sql.ErrNoRows {
		return 0, nil
	}
	return limit, err
}

func (s *Store) recordUsage(ctx context.Context, chatID, provider, model string, usage tokenUsage) {
	if usage.Prompt+usage.Completion <= 0 {
		return
	}
	estimated := 0
	if usage.Estimated {
		estimated = 1
	}
	_, _ = s.db.ExecContext(ctx, `INSERT INTO usage_events(conversation_id,provider,model,prompt_tokens,completion_tokens,estimated,created_at)
		VALUES(?,?,?,?,?,?,?)`, chatID, provider, model, usage.Prompt, usage.Completion, estimated, utcNow())
}

func (s *Server) getUsage(w http.ResponseWriter, r *http.Request) {
	chatFilter := r.URL.Query().Get("conversation_id")
	if chatFilter != "" && !uuidPattern.MatchString(chatFilter) {
		sendError(w, 422, "聊天编号无效")
		return
	}
	limit, err := s.store.tokenLimit(r.Context())
	if err != nil {
		sendError(w, 500, "读取用量限制失败")
		return
	}
	total, err := s.store.dailyTokenTotal(r.Context())
	if err != nil {
		sendError(w, 500, "读取用量失败")
		return
	}
	query := `SELECT provider,model,SUM(prompt_tokens),SUM(completion_tokens),SUM(estimated)
		FROM usage_events`
	args := []any{}
	if chatFilter != "" {
		query += " WHERE conversation_id=?"
		args = append(args, chatFilter)
	}
	query += ` GROUP BY provider,model ORDER BY SUM(prompt_tokens+completion_tokens) DESC LIMIT 30`
	rows, err := s.store.db.QueryContext(r.Context(), query, args...)
	if err != nil {
		sendError(w, 500, "读取用量失败")
		return
	}
	defer rows.Close()
	items := []map[string]any{}
	for rows.Next() {
		var provider, model string
		var prompt, completion, estimated int
		if rows.Scan(&provider, &model, &prompt, &completion, &estimated) != nil {
			sendError(w, 500, "读取用量失败")
			return
		}
		items = append(items, map[string]any{"provider": provider, "model": model,
			"prompt_tokens": prompt, "completion_tokens": completion, "has_estimates": estimated > 0})
	}
	sendJSON(w, 200, map[string]any{"today_tokens": total, "daily_token_limit": limit, "models": items})
}

func (s *Server) setUsageLimit(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源设置请求")
		return
	}
	var input struct {
		DailyTokenLimit int `json:"daily_token_limit"`
	}
	if decodeJSON(r, &input) != nil || input.DailyTokenLimit < 0 || input.DailyTokenLimit > 10_000_000 {
		sendError(w, 422, "每日 token 上限无效")
		return
	}
	_, err := s.store.db.ExecContext(r.Context(), `INSERT INTO app_preferences(key,value) VALUES('daily_token_limit',?)
		ON CONFLICT(key) DO UPDATE SET value=excluded.value`, input.DailyTokenLimit)
	if err != nil {
		sendError(w, 500, "保存用量限制失败")
		return
	}
	sendJSON(w, 200, map[string]any{"daily_token_limit": input.DailyTokenLimit})
}

func estimatedTokens(text string) int {
	if strings.TrimSpace(text) == "" {
		return 0
	}
	return (len([]rune(text)) + 2) / 3
}
