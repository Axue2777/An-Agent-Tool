package main

import (
	"context"
	"database/sql"
	"strings"
)

// 每次最多补齐 400 条消息；既能迁移旧库，也能跟上新聊天，避免每轮扫描整本历史。
func (s *Store) syncMemoryIndex(ctx context.Context) error {
	for {
		tx, err := s.db.BeginTx(ctx, nil)
		if err != nil {
			return err
		}
		var last int64
		err = tx.QueryRowContext(ctx, "SELECT last_message_id FROM memory_index_state WHERE id=1").Scan(&last)
		if err != nil && err != sql.ErrNoRows {
			_ = tx.Rollback()
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT id,conversation_id,content FROM messages
			WHERE id>? ORDER BY id LIMIT 400`, last)
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		type entry struct {
			id            int64
			chat, content string
		}
		batch := []entry{}
		for rows.Next() {
			var item entry
			if err := rows.Scan(&item.id, &item.chat, &item.content); err != nil {
				rows.Close()
				_ = tx.Rollback()
				return err
			}
			batch = append(batch, item)
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			_ = tx.Rollback()
			return err
		}
		for _, item := range batch {
			for _, term := range indexedMemoryTerms(item.content) {
				if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO memory_index(conversation_id,message_id,term)
					VALUES(?,?,?)`, item.chat, item.id, term); err != nil {
					_ = tx.Rollback()
					return err
				}
			}
			last = item.id
		}
		if _, err := tx.ExecContext(ctx, `INSERT INTO memory_index_state(id,last_message_id) VALUES(1,?)
			ON CONFLICT(id) DO UPDATE SET last_message_id=excluded.last_message_id`, last); err != nil {
			_ = tx.Rollback()
			return err
		}
		if err := tx.Commit(); err != nil {
			return err
		}
		if len(batch) < 400 {
			return nil
		}
	}
}

func indexedMemoryTerms(content string) []string {
	runes := []rune(content)
	if len(runes) > 2000 {
		runes = runes[:2000]
	}
	seen, terms := map[string]bool{}, []string{}
	for start := 0; start < len(runes) && len(terms) < 120; start += 300 {
		end := start + 300
		if end > len(runes) {
			end = len(runes)
		}
		for _, term := range memoryTerms(string(runes[start:end])) {
			term = strings.TrimSpace(term)
			if !seen[term] {
				seen[term] = true
				terms = append(terms, term)
			}
			if len(terms) == 120 {
				break
			}
		}
	}
	return terms
}
