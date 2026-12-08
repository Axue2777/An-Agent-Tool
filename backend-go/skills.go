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

type agentSkill struct {
	ID           string `json:"id"`
	Name         string `json:"name"`
	Description  string `json:"description"`
	Instructions string `json:"instructions"`
	CreatedAt    string `json:"created_at"`
	UpdatedAt    string `json:"updated_at"`
}

func skillInput(r *http.Request) (agentSkill, bool) {
	var item agentSkill
	if decodeJSON(r, &item) != nil || strings.TrimSpace(item.Name) == "" ||
		len([]rune(item.Name)) > 60 || len([]rune(item.Description)) > 300 ||
		strings.TrimSpace(item.Instructions) == "" || len([]rune(item.Instructions)) > 4000 {
		return item, false
	}
	if item.ID != "" || item.CreatedAt != "" || item.UpdatedAt != "" {
		return item, false
	}
	item.Name = strings.TrimSpace(item.Name)
	item.Description = strings.TrimSpace(item.Description)
	item.Instructions = strings.TrimSpace(item.Instructions)
	return item, true
}

func (s *Server) listSkills(w http.ResponseWriter, r *http.Request) {
	rows, err := s.store.db.QueryContext(r.Context(), `SELECT id,name,description,instructions,created_at,updated_at
		FROM agent_skills ORDER BY name LIMIT 100`)
	if err != nil {
		sendError(w, 500, "读取技能失败")
		return
	}
	defer rows.Close()
	items := []agentSkill{}
	for rows.Next() {
		var item agentSkill
		if rows.Scan(&item.ID, &item.Name, &item.Description, &item.Instructions,
			&item.CreatedAt, &item.UpdatedAt) != nil {
			sendError(w, 500, "技能记录损坏")
			return
		}
		items = append(items, item)
	}
	sendJSON(w, 200, map[string]any{"skills": items})
}

func (s *Server) createSkill(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源技能设置")
		return
	}
	item, ok := skillInput(r)
	if !ok {
		sendError(w, 422, "技能名称或内容无效")
		return
	}
	id, err := newUUID()
	if err != nil {
		sendError(w, 500, "创建技能编号失败")
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	_, err = s.store.db.ExecContext(r.Context(), `INSERT INTO agent_skills VALUES(?,?,?,?,?,?)`,
		id, item.Name, item.Description, item.Instructions, now, now)
	if err != nil {
		sendError(w, 500, "保存技能失败")
		return
	}
	item.ID, item.CreatedAt, item.UpdatedAt = id, now, now
	sendJSON(w, 201, item)
}

func (s *Server) updateSkill(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源技能设置")
		return
	}
	id := chi.URLParam(r, "skill_id")
	if !uuidPattern.MatchString(id) {
		sendError(w, 422, "技能编号无效")
		return
	}
	item, ok := skillInput(r)
	if !ok {
		sendError(w, 422, "技能名称或内容无效")
		return
	}
	now := time.Now().UTC().Format(time.RFC3339)
	result, err := s.store.db.ExecContext(r.Context(), `UPDATE agent_skills SET name=?,description=?,instructions=?,updated_at=? WHERE id=?`,
		item.Name, item.Description, item.Instructions, now, id)
	if err != nil {
		sendError(w, 500, "更新技能失败")
		return
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		sendError(w, 404, "技能不存在")
		return
	}
	item.ID, item.UpdatedAt = id, now
	sendJSON(w, 200, item)
}

func (s *Server) deleteSkill(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源技能设置")
		return
	}
	id := chi.URLParam(r, "skill_id")
	if !uuidPattern.MatchString(id) {
		sendError(w, 422, "技能编号无效")
		return
	}
	_, err := s.store.db.ExecContext(r.Context(), `DELETE FROM agent_skills WHERE id=?`, id)
	if err != nil {
		sendError(w, 500, "删除技能失败")
		return
	}
	sendJSON(w, 200, map[string]any{"deleted": true})
}

func (s *Store) selectedSkills(ctx context.Context, chatID string) ([]agentSkill, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT a.id,a.name,a.description,a.instructions,a.created_at,a.updated_at
		FROM agent_skills a JOIN chat_skills c ON c.skill_id=a.id WHERE c.conversation_id=? ORDER BY a.name LIMIT 5`, chatID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := []agentSkill{}
	for rows.Next() {
		var item agentSkill
		if err := rows.Scan(&item.ID, &item.Name, &item.Description, &item.Instructions,
			&item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, item)
	}
	return items, rows.Err()
}

func (s *Server) chatSkills(w http.ResponseWriter, r *http.Request) {
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	if _, err := s.store.getConversation(r.Context(), id); errors.Is(err, sql.ErrNoRows) {
		sendError(w, 404, "聊天不存在")
		return
	} else if err != nil {
		sendError(w, 500, "读取聊天失败")
		return
	}
	items, err := s.store.selectedSkills(r.Context(), id)
	if err != nil {
		sendError(w, 500, "读取聊天技能失败")
		return
	}
	sendJSON(w, 200, map[string]any{"skills": items})
}

func (s *Server) setChatSkills(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源技能设置")
		return
	}
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	var input struct {
		SkillIDs []string `json:"skill_ids"`
	}
	if decodeJSON(r, &input) != nil || len(input.SkillIDs) > 5 {
		sendError(w, 422, "最多为一段聊天选择五个技能")
		return
	}
	tx, err := s.store.db.BeginTx(r.Context(), nil)
	if err != nil {
		sendError(w, 500, "保存聊天技能失败")
		return
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(r.Context(), `DELETE FROM chat_skills WHERE conversation_id=?`, id); err != nil {
		sendError(w, 500, "保存聊天技能失败")
		return
	}
	seen := map[string]bool{}
	for _, skillID := range input.SkillIDs {
		if !uuidPattern.MatchString(skillID) || seen[skillID] {
			sendError(w, 422, "技能编号无效或重复")
			return
		}
		seen[skillID] = true
		if _, err := tx.ExecContext(r.Context(), `INSERT INTO chat_skills VALUES(?,?)`, id, skillID); err != nil {
			sendError(w, 422, "技能不存在或聊天无效")
			return
		}
	}
	if tx.Commit() != nil {
		sendError(w, 500, "保存聊天技能失败")
		return
	}
	sendJSON(w, 200, map[string]any{"skill_ids": input.SkillIDs})
}

func (s *Store) skillContext(ctx context.Context, chatID string) (string, error) {
	items, err := s.selectedSkills(ctx, chatID)
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		return "", nil
	}
	brief := make([]map[string]string, 0, len(items))
	for _, item := range items {
		brief = append(brief, map[string]string{"name": item.Name,
			"description": item.Description, "instructions": item.Instructions})
	}
	raw, err := json.Marshal(brief)
	return string(raw), err
}
