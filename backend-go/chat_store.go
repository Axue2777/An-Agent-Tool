package main

import (
	"context"
	"database/sql"
	"encoding/json"
)

// 只把紧邻的失败或中断尝试交给下一轮，避免模型误以为上次已完成。
func (s *Store) previousAttempt(ctx context.Context, chatID string, beforeID int64) (map[string]any, error) {
	var id int64
	var request, reason string
	var failed int
	err := s.db.QueryRowContext(ctx, "SELECT id,content,failed,failure_reason FROM messages WHERE conversation_id=? AND role='user' AND id<? ORDER BY id DESC LIMIT 1", chatID, beforeID).Scan(&id, &request, &failed, &reason)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var reply, steps string
	err = s.db.QueryRowContext(ctx, "SELECT content,tool_steps_json FROM messages WHERE conversation_id=? AND role='assistant' AND id>? AND id<? ORDER BY id DESC LIMIT 1", chatID, id, beforeID).Scan(&reply, &steps)
	if err != nil && err != sql.ErrNoRows {
		return nil, err
	}
	status := ""
	if failed != 0 {
		status = "failed"
	} else if err == sql.ErrNoRows {
		status = "incomplete"
	} else if reply == "对话内容被主动停止" {
		status = "stopped"
	}
	if status == "" {
		return nil, nil
	}
	// 异常退出前已完成的工具步骤即时保存在 execution_runs，优先交给继续任务核对。
	var runStatus, runSteps, runReason string
	if runErr := s.db.QueryRowContext(ctx, `SELECT status,steps_json,error FROM execution_runs
		WHERE conversation_id=? AND user_message_id=? ORDER BY started_at DESC LIMIT 1`, chatID, id).
		Scan(&runStatus, &runSteps, &runReason); runErr == nil {
		if runStatus == "interrupted" {
			status = "interrupted"
		}
		if runSteps != "[]" {
			steps = runSteps
		}
		if reason == "" {
			reason = runReason
		}
	}
	if steps == "" {
		steps = "[]"
	}
	return map[string]any{"status": status, "request": request, "reason": reason, "tool_steps": json.RawMessage(steps)}, nil
}

type ChatTurn struct {
	Role       string     `json:"role"`
	Content    string     `json:"content"`
	Reasoning  string     `json:"reasoning_content,omitempty"`
	ToolCalls  []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID string     `json:"tool_call_id,omitempty"`
}

// 保存用户问题和首次自动命名在同一个事务中完成，避免列表出现空白标题。
func (s *Store) saveUserTurn(ctx context.Context, chatID, content, inputFormat string) (int64, error) {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback()
	stamp := utcNow()
	title := normalizeTitle(content, 30)
	if title == "" {
		title = "新建聊天"
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO conversations(id,title,created_at,updated_at) VALUES(?,?,?,?)
		ON CONFLICT(id) DO UPDATE SET
		title=CASE WHEN conversations.title_locked=0 AND NOT EXISTS
		(SELECT 1 FROM messages WHERE conversation_id=excluded.id AND role='user')
		THEN excluded.title ELSE conversations.title END,
		updated_at=excluded.updated_at`, chatID, title, stamp, stamp)
	if err != nil {
		return 0, err
	}
	result, err := tx.ExecContext(ctx, "INSERT INTO messages(conversation_id,role,content,input_format,created_at) VALUES(?,'user',?,?,?)", chatID, content, inputFormat, stamp)
	if err != nil {
		return 0, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(); err != nil {
		return 0, err
	}
	return id, nil
}
func (s *Store) recentTurns(ctx context.Context, chatID string, thinking bool) ([]ChatTurn, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT role,content,reasoning FROM messages WHERE conversation_id=? AND failed=0 ORDER BY id DESC LIMIT 21", chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	reversed := []ChatTurn{}
	for rows.Next() {
		var item ChatTurn
		if err := rows.Scan(&item.Role, &item.Content, &item.Reasoning); err != nil {
			return nil, err
		}
		if !thinking || item.Role != "assistant" {
			item.Reasoning = ""
		}
		reversed = append(reversed, item)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	history := make([]ChatTurn, 0, len(reversed))
	for i := len(reversed) - 1; i >= 0; i-- {
		history = append(history, reversed[i])
	}
	for len(history) > 0 && history[0].Role == "assistant" {
		history = history[1:]
	}
	return history, nil
}
func (s *Store) failUserTurn(ctx context.Context, id int64, reason string) error {
	runes := []rune(reason)
	if len(runes) > 500 {
		reason = string(runes[:500])
	}
	_, err := s.db.ExecContext(ctx, "UPDATE messages SET failed=1,failure_reason=? WHERE id=? AND role='user'", reason, id)
	return err
}
func (s *Store) saveAssistantTurn(ctx context.Context, chatID, content, reasoning, provider, model, format string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stamp := utcNow()
	steps, _ := json.Marshal([]any{})
	_, err = tx.ExecContext(ctx, `
		INSERT INTO messages(conversation_id,role,content,tool_steps_json,reasoning,provider,model,output_format,created_at)
		VALUES(?,'assistant',?,?,?,?,?,?,?)`, chatID, content, string(steps), reasoning, provider, model, format, stamp)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE conversations SET updated_at=? WHERE id=?", stamp, chatID)
	if err != nil {
		return err
	}
	return tx.Commit()
}
func (s *Store) conversationFormats(ctx context.Context, chatID string) (string, string, error) {
	var input, output string
	err := s.db.QueryRowContext(ctx, "SELECT input_format,output_format FROM conversations WHERE id=?", chatID).Scan(&input, &output)
	if err == sql.ErrNoRows {
		return "markdown", "markdown", nil
	}
	return input, output, err
}

func (s *Store) saveAssistantWithSteps(ctx context.Context, chatID, content, reasoning, provider, model, format string, steps []ToolStep, failed bool) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	raw, err := json.Marshal(steps)
	if err != nil {
		return err
	}
	stamp := utcNow()
	_, err = tx.ExecContext(ctx, `
		INSERT INTO messages(conversation_id,role,content,tool_steps_json,reasoning,provider,model,failed,output_format,created_at)
		VALUES(?,'assistant',?,?,?,?,?,?,?,?)`, chatID, content, string(raw), reasoning, provider, model, failed, format, stamp)
	if err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, "UPDATE conversations SET updated_at=? WHERE id=?", stamp, chatID)
	if err != nil {
		return err
	}
	return tx.Commit()
}
