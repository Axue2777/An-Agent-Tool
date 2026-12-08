package main

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
)

type memoryHit struct {
	ID      int64  `json:"id"`
	Role    string `json:"role"`
	Content string `json:"content"`
	Score   int    `json:"-"`
}

type sharedMemory struct {
	ID        string `json:"id"`
	Content   string `json:"content"`
	CreatedAt string `json:"created_at"`
	UpdatedAt string `json:"updated_at"`
	Score     int    `json:"-"`
}

// 汉字按相邻两个字匹配，英文按单词匹配；本地检索无需额外 API 密钥。
func memoryTerms(query string) []string {
	query = strings.ToLower(query)
	if len([]rune(query)) > 300 {
		query = string([]rune(query)[:300])
	}
	result, seen := []string{}, map[string]bool{}
	add := func(term string) {
		if term != "" && !seen[term] {
			seen[term] = true
			result = append(result, term)
		}
	}
	var word []rune
	var han []rune
	flushWord := func() {
		if len(word) >= 2 {
			add(string(word))
		}
		word = nil
	}
	flushHan := func() {
		for i := 0; i+1 < len(han); i++ {
			add(string(han[i : i+2]))
		}
		han = nil
	}
	for _, ch := range query {
		if unicode.Is(unicode.Han, ch) {
			flushWord()
			han = append(han, ch)
		} else if unicode.IsLetter(ch) || unicode.IsDigit(ch) {
			flushHan()
			word = append(word, ch)
		} else {
			flushWord()
			flushHan()
		}
	}
	flushWord()
	flushHan()
	return result
}

func scoreMemory(query, content string, terms []string) int {
	lower := strings.ToLower(content)
	score := 0
	phrase := strings.TrimSpace(strings.ToLower(query))
	if utf8.RuneCountInString(phrase) >= 2 && utf8.RuneCountInString(phrase) <= 80 && strings.Contains(lower, phrase) {
		score += 10
	}
	for _, term := range terms {
		if strings.Contains(lower, term) {
			score += 2
		}
	}
	return score
}

func memoryExcerpt(content, query string, terms []string) string {
	runes := []rune(content)
	if len(runes) <= 650 {
		return content
	}
	lower := strings.ToLower(content)
	position := strings.Index(lower, strings.ToLower(strings.TrimSpace(query)))
	if position < 0 {
		for _, term := range terms {
			position = strings.Index(lower, term)
			if position >= 0 {
				break
			}
		}
	}
	start := 0
	if position > 0 {
		start = utf8.RuneCountInString(content[:position]) - 100
		if start < 0 {
			start = 0
		}
	}
	end := start + 650
	if end > len(runes) {
		end = len(runes)
	}
	excerpt := string(runes[start:end])
	if start > 0 {
		excerpt = "…" + excerpt
	}
	if end < len(runes) {
		excerpt += "…"
	}
	return excerpt
}

// 隔离检索直接查当前聊天已保存的旧消息；不复制别的聊天，也不索引失败轮次。
func (s *Store) isolatedMemoryHits(ctx context.Context, chatID string, beforeID int64, query string, recentOnly bool) ([]memoryHit, error) {
	terms := memoryTerms(query)
	statement := "SELECT id,role,content FROM messages WHERE conversation_id=? AND failed=0"
	args := []any{chatID}
	if query != "" {
		if len(terms) == 0 {
			return []memoryHit{}, nil
		}
		if err := s.syncMemoryIndex(ctx); err != nil {
			return nil, err
		}
		statement = `SELECT m.id,m.role,m.content FROM memory_index i
			JOIN messages m ON m.id=i.message_id
			WHERE i.conversation_id=? AND m.failed=0 AND i.term IN (` +
			strings.TrimSuffix(strings.Repeat("?,", len(terms)), ",") + `)`
		for _, term := range terms {
			args = append(args, term)
		}
		if beforeID > 0 {
			statement += " AND m.id<?"
			args = append(args, beforeID)
		}
		statement += " GROUP BY m.id ORDER BY COUNT(*) DESC,m.id DESC LIMIT 200"
	} else {
		if beforeID > 0 {
			statement += " AND id<?"
			args = append(args, beforeID)
		}
		statement += " ORDER BY id DESC LIMIT 5000"
	}
	rows, err := s.db.QueryContext(ctx, statement, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	hits := []memoryHit{}
	for rows.Next() {
		var hit memoryHit
		if err := rows.Scan(&hit.ID, &hit.Role, &hit.Content); err != nil {
			return nil, err
		}
		if hit.Content == "对话内容被主动停止" {
			continue
		}
		if query != "" {
			hit.Score = scoreMemory(query, hit.Content, terms)
			if hit.Score == 0 {
				continue
			}
			hit.Content = memoryExcerpt(hit.Content, query, terms)
		} else if len([]rune(hit.Content)) > 650 {
			hit.Content = string([]rune(hit.Content)[:650]) + "…"
		}
		hits = append(hits, hit)
		if recentOnly && query == "" && len(hits) == 20 {
			break
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	if query != "" {
		sort.SliceStable(hits, func(i, j int) bool {
			if hits[i].Score != hits[j].Score {
				return hits[i].Score > hits[j].Score
			}
			return hits[i].ID > hits[j].ID
		})
	}
	limit := 4
	if recentOnly {
		limit = 20
	}
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func (s *Store) sharedMemoryHits(ctx context.Context, query string) ([]sharedMemory, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,content,created_at,updated_at FROM shared_memories ORDER BY updated_at DESC LIMIT 1000")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	terms := memoryTerms(query)
	hits := []sharedMemory{}
	for rows.Next() {
		var item sharedMemory
		if err := rows.Scan(&item.ID, &item.Content, &item.CreatedAt, &item.UpdatedAt); err != nil {
			return nil, err
		}
		item.Score = scoreMemory(query, item.Content, terms)
		if item.Score > 0 {
			hits = append(hits, item)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	if len(hits) > 3 {
		hits = hits[:3]
	}
	return hits, nil
}

type memoryPreviewItem struct {
	Scope   string `json:"scope"`
	ID      string `json:"id"`
	Role    string `json:"role,omitempty"`
	Content string `json:"content"`
	Digest  string `json:"digest"`
}

type approvedMemoryIDs struct {
	IsolatedMessageIDs []int64           `json:"isolated_message_ids"`
	SharedMemoryIDs    []string          `json:"shared_memory_ids"`
	Digests            map[string]string `json:"digests"`
}

func (ids approvedMemoryIDs) empty() bool {
	return len(ids.IsolatedMessageIDs) == 0 && len(ids.SharedMemoryIDs) == 0
}

// 后端只接受本轮预览中出现且由界面勾选的编号；发送的是预览时看到的片段。
func (s *Store) approvedMemoryContext(ctx context.Context, chat *Conversation, query string, ids approvedMemoryIDs) (string, error) {
	if ids.empty() {
		return "", nil
	}
	if len(ids.IsolatedMessageIDs) > 4 || len(ids.SharedMemoryIDs) > 3 {
		return "", errors.New("记忆选择数量无效")
	}
	preview, err := s.previewMemories(ctx, chat, query)
	if err != nil {
		return "", err
	}
	allowed := map[string]memoryPreviewItem{}
	for _, item := range preview {
		allowed[item.Scope+":"+item.ID] = item
	}
	selected := []memoryPreviewItem{}
	seen := map[string]bool{}
	for _, id := range ids.IsolatedMessageIDs {
		key := "isolated:" + strconv.FormatInt(id, 10)
		item, ok := allowed[key]
		if !ok || seen[key] || ids.Digests[key] != item.Digest {
			return "", errors.New("隔离记忆已变化，请重新预览")
		}
		seen[key] = true
		selected = append(selected, item)
	}
	for _, id := range ids.SharedMemoryIDs {
		key := "shared:" + id
		item, ok := allowed[key]
		if !ok || seen[key] || ids.Digests[key] != item.Digest {
			return "", errors.New("通开记忆已变化，请重新预览")
		}
		seen[key] = true
		selected = append(selected, item)
	}
	raw, err := json.Marshal(selected)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

// 按关键词先查“目录”（当前聊天旧消息和已开启的通开记忆），只取最相关的短片段。
// 这样长历史不会整本发送给模型，且隔离记忆不会跨聊天。
func (s *Store) automaticMemoryContext(ctx context.Context, chat *Conversation, query string) (string, error) {
	items, err := s.previewMemories(ctx, chat, query)
	if err != nil {
		return "", err
	}
	if len(items) == 0 {
		return "", nil
	}
	type selectedItem struct {
		Scope   string `json:"scope"`
		Role    string `json:"role,omitempty"`
		Content string `json:"content"`
	}
	selected := make([]selectedItem, 0, len(items))
	for _, item := range items {
		selected = append(selected, selectedItem{Scope: item.Scope, Role: item.Role, Content: item.Content})
	}
	raw, err := json.Marshal(selected)
	return string(raw), err
}

// 这里只在本机预览，不向模型发送；调用者须在界面上逐项确认。
func (s *Store) previewMemories(ctx context.Context, chat *Conversation, query string) ([]memoryPreviewItem, error) {
	items := []memoryPreviewItem{}
	if chat.IsolatedMemoryEnabled {
		// 下一条问题尚未入库；最近 20 条旧消息加上新问题组成即时上下文。
		var oldestRecent int64
		err := s.db.QueryRowContext(ctx, "SELECT id FROM messages WHERE conversation_id=? AND failed=0 ORDER BY id DESC LIMIT 1 OFFSET 19", chat.ID).Scan(&oldestRecent)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return nil, err
		}
		if err == nil {
			hits, err := s.isolatedMemoryHits(ctx, chat.ID, oldestRecent, query, false)
			if err != nil {
				return nil, err
			}
			for _, hit := range hits {
				items = append(items, memoryPreviewItem{Scope: "isolated", ID: strconv.FormatInt(hit.ID, 10), Role: hit.Role, Content: hit.Content})
			}
		}
	}
	if chat.SharedMemoryEnabled {
		hits, err := s.sharedMemoryHits(ctx, query)
		if err != nil {
			return nil, err
		}
		for _, hit := range hits {
			items = append(items, memoryPreviewItem{Scope: "shared", ID: hit.ID, Content: hit.Content})
		}
	}
	for index := range items {
		sum := sha256.Sum256([]byte(items[index].Content))
		items[index].Digest = hex.EncodeToString(sum[:])
	}
	return items, nil
}

func (s *Server) previewMemoryRequest(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源记忆请求")
		return
	}
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	chat, err := s.store.getConversation(r.Context(), id)
	if updateError(w, err) {
		return
	}
	var input struct {
		Query string `json:"query"`
	}
	if decodeJSON(r, &input) != nil || strings.TrimSpace(input.Query) == "" || len([]rune(input.Query)) > 300 {
		sendError(w, 422, "检索词须为 1 至 300 字")
		return
	}
	items, err := s.store.previewMemories(r.Context(), chat, input.Query)
	if err != nil {
		sendError(w, 500, "记忆检索失败")
		return
	}
	sendJSON(w, 200, map[string]any{"items": items})
}

func (s *Server) updateMemorySettings(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源记忆设置请求")
		return
	}
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	var input struct {
		Isolated *bool `json:"isolated_memory_enabled"`
		Shared   *bool `json:"shared_memory_enabled"`
	}
	if decodeJSON(r, &input) != nil || input.Isolated == nil || input.Shared == nil {
		sendError(w, 422, "请明确选择两种记忆开关")
		return
	}
	if updateError(w, s.store.updateConversation(r.Context(), id,
		"UPDATE conversations SET isolated_memory_enabled=?,shared_memory_enabled=? WHERE id=?",
		*input.Isolated, *input.Shared)) {
		return
	}
	sendJSON(w, 200, map[string]bool{"isolated_memory_enabled": *input.Isolated, "shared_memory_enabled": *input.Shared})
}

func (s *Server) listIsolatedMemories(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源记忆请求")
		return
	}
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	if _, err := s.store.getConversation(r.Context(), id); updateError(w, err) {
		return
	}
	query := strings.TrimSpace(r.URL.Query().Get("q"))
	if len([]rune(query)) > 300 {
		sendError(w, 422, "检索词过长")
		return
	}
	hits, err := s.store.isolatedMemoryHits(r.Context(), id, 0, query, true)
	if err != nil {
		sendError(w, 500, "读取隔离记忆失败")
		return
	}
	sendJSON(w, 200, map[string]any{"items": hits})
}

func (s *Server) listSharedMemories(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源记忆请求")
		return
	}
	rows, err := s.store.db.QueryContext(r.Context(), "SELECT id,content,created_at,updated_at FROM shared_memories ORDER BY updated_at DESC LIMIT 1000")
	if err != nil {
		sendError(w, 500, "读取通开记忆失败")
		return
	}
	defer rows.Close()
	items := []sharedMemory{}
	for rows.Next() {
		var item sharedMemory
		if err := rows.Scan(&item.ID, &item.Content, &item.CreatedAt, &item.UpdatedAt); err != nil {
			sendError(w, 500, "读取通开记忆失败")
			return
		}
		items = append(items, item)
	}
	if rows.Err() != nil {
		sendError(w, 500, "读取通开记忆失败")
		return
	}
	sendJSON(w, 200, map[string]any{"items": items})
}

func decodeMemoryContent(r *http.Request) (string, bool) {
	var input struct {
		Content string `json:"content"`
	}
	if decodeJSON(r, &input) != nil {
		return "", false
	}
	content := strings.TrimSpace(input.Content)
	return content, content != "" && len([]rune(content)) <= 1000
}

func (s *Server) createSharedMemory(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源记忆请求")
		return
	}
	content, ok := decodeMemoryContent(r)
	if !ok {
		sendError(w, 422, "记忆内容须为 1 至 1000 字")
		return
	}
	id, err := newUUID()
	if err != nil {
		sendError(w, 500, "创建记忆失败")
		return
	}
	now := utcNow()
	if _, err := s.store.db.ExecContext(r.Context(), "INSERT INTO shared_memories(id,content,created_at,updated_at) VALUES(?,?,?,?)", id, content, now, now); err != nil {
		sendError(w, 500, "保存通开记忆失败")
		return
	}
	sendJSON(w, 201, sharedMemory{ID: id, Content: content, CreatedAt: now, UpdatedAt: now})
}

func (s *Server) updateSharedMemory(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源记忆请求")
		return
	}
	id := chi.URLParam(r, "memory_id")
	if !uuidPattern.MatchString(id) {
		sendError(w, 422, "记忆编号无效")
		return
	}
	content, ok := decodeMemoryContent(r)
	if !ok {
		sendError(w, 422, "记忆内容须为 1 至 1000 字")
		return
	}
	result, err := s.store.db.ExecContext(r.Context(), "UPDATE shared_memories SET content=?,updated_at=? WHERE id=?", content, utcNow(), id)
	if err != nil {
		sendError(w, 500, "修改通开记忆失败")
		return
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		sendError(w, 404, "记忆不存在")
		return
	}
	sendJSON(w, 200, map[string]bool{"updated": true})
}

func (s *Server) deleteSharedMemory(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源记忆请求")
		return
	}
	id := chi.URLParam(r, "memory_id")
	if !uuidPattern.MatchString(id) {
		sendError(w, 422, "记忆编号无效")
		return
	}
	result, err := s.store.db.ExecContext(r.Context(), "DELETE FROM shared_memories WHERE id=?", id)
	if err != nil {
		sendError(w, 500, "删除通开记忆失败")
		return
	}
	count, _ := result.RowsAffected()
	if count == 0 {
		sendError(w, 404, "记忆不存在")
		return
	}
	sendJSON(w, 200, map[string]bool{"deleted": true})
}
