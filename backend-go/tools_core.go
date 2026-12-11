package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode"
)

func toolError(message string) map[string]any { return map[string]any{"error": message} }
func (s *Server) artifactFolder(chatID string) (string, error) {
	folder := filepath.Join(s.dataRoot, "records", chatID, "artifacts")
	if err := os.MkdirAll(folder, 0700); err != nil {
		return "", err
	}
	return folder, nil
}
func (s *Server) saveReport(chatID, content string) map[string]any {
	if strings.TrimSpace(content) == "" || len([]rune(content)) > 100000 {
		return toolError("报告正文不能为空且不能超过 10 万字符")
	}
	id, err := newUUID()
	if err != nil {
		return toolError("报告编号生成失败")
	}
	folder, err := s.artifactFolder(chatID)
	if err != nil {
		return toolError("报告目录创建失败")
	}
	if err := os.WriteFile(filepath.Join(folder, id+".md"), []byte(content), 0600); err != nil {
		return toolError("报告写入失败")
	}
	return map[string]any{"download_url": "/chat/files/" + chatID + "/" + id}
}
func (s *Server) readAttachment(ctx context.Context, chatID, fileID string, offset int) map[string]any {
	if !uuidPattern.MatchString(fileID) || offset < 0 {
		return toolError("附件编号或读取位置无效")
	}
	var exists int
	err := s.store.db.QueryRowContext(ctx, "SELECT 1 FROM attachments WHERE id=? AND conversation_id=?", fileID, chatID).Scan(&exists)
	if errors.Is(err, sql.ErrNoRows) {
		return toolError("当前会话中没有这个附件")
	}
	if err != nil {
		return toolError("读取附件记录失败")
	}
	path := filepath.Join(s.dataRoot, "records", chatID, "attachments", fileID+".txt")
	raw, err := os.ReadFile(path)
	if err != nil {
		return toolError("当前会话中没有这个文字附件")
	}
	runes := []rune(string(raw))
	if offset >= len(runes) {
		return toolError("读取位置超出文件范围")
	}
	end := offset + 8000
	if end > len(runes) {
		end = len(runes)
	}
	var next any
	if end < len(runes) {
		next = end
	}
	return map[string]any{"file_id": fileID, "content": string(runes[offset:end]), "offset": offset,
		"total_characters": len(runes), "next_offset": next, "finished": end == len(runes)}
}

// 原文件只在所属聊天内按 4 KB 读取；Base64 表示字节，不冒充已解析文本。
func (s *Server) readAttachmentBytes(ctx context.Context, chatID, fileID string, offset int64) map[string]any {
	if !uuidPattern.MatchString(fileID) || offset < 0 {
		return toolError("附件编号或字节位置无效")
	}
	var filename string
	err := s.store.db.QueryRowContext(ctx, "SELECT filename FROM attachments WHERE id=? AND conversation_id=?", fileID, chatID).Scan(&filename)
	if errors.Is(err, sql.ErrNoRows) {
		return toolError("当前会话中没有这个附件")
	}
	if err != nil {
		return toolError("读取附件记录失败")
	}
	suffix := ".bin"
	if ext := strings.ToLower(filepath.Ext(filename)); ext == ".png" || ext == ".jpg" || ext == ".jpeg" {
		suffix = ext
	}
	file, err := os.Open(filepath.Join(s.dataRoot, "records", chatID, "attachments", fileID+suffix))
	if err != nil {
		return toolError("旧附件未保存原始字节，请重新上传")
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return toolError("附件原文件无法读取")
	}
	if offset >= info.Size() {
		return toolError("字节位置超出文件范围")
	}
	buffer := make([]byte, 4096)
	n, err := file.ReadAt(buffer, offset)
	if err != nil && err != io.EOF {
		return toolError("读取附件字节失败")
	}
	var next any
	if offset+int64(n) < info.Size() {
		next = offset + int64(n)
	}
	return map[string]any{"file_id": fileID, "encoding": "base64", "content": base64.StdEncoding.EncodeToString(buffer[:n]),
		"offset": offset, "offset_unit": "byte", "total_bytes": info.Size(), "next_offset": next,
		"finished": next == nil, "note": "原始字节分段，不代表已理解二进制格式"}
}
func (s *Server) lookupInventory(ctx context.Context, chatID, product string) map[string]any {
	name := strings.TrimSpace(product)
	if name == "" || len([]rune(name)) > 100 {
		return toolError("商品名不能为空或超过 100 字")
	}
	var exact string
	var stock int
	var fileID string
	err := s.store.db.QueryRowContext(ctx, "SELECT product_name,stock,file_id FROM inventory_items WHERE conversation_id=? AND product_name=?", chatID, name).Scan(&exact, &stock, &fileID)
	if err == nil {
		return map[string]any{"found": true, "product_name": exact, "stock": stock, "file_id": fileID}
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return toolError("库存查询失败")
	}
	rows, err := s.store.db.QueryContext(ctx, "SELECT product_name FROM inventory_items WHERE conversation_id=? AND instr(product_name,?)>0 ORDER BY product_name LIMIT 10", chatID, name)
	if err != nil {
		return toolError("库存查询失败")
	}
	defer rows.Close()
	names := []string{}
	for rows.Next() {
		var value string
		if rows.Scan(&value) == nil {
			names = append(names, value)
		}
	}
	return map[string]any{"found": false, "query": name, "candidates": names}
}
func (s *Server) searchKnowledge(ctx context.Context, chatID, query string) map[string]any {
	term := strings.TrimSpace(query)
	if term == "" {
		return toolError("搜索词不能为空")
	}
	runes := []rune(term)
	if len(runes) > 100 {
		term = string(runes[:100])
	}
	rows, err := s.store.db.QueryContext(ctx, `SELECT f.id,f.filename,c.chunk_index,c.content FROM knowledge_chunks c JOIN knowledge_files f ON f.id=c.file_id WHERE f.conversation_id=? AND instr(c.content,?)>0 ORDER BY f.created_at DESC,c.chunk_index LIMIT 5`, chatID, term)
	if err != nil {
		return toolError("资料检索失败")
	}
	defer rows.Close()
	matches := []map[string]any{}
	for rows.Next() {
		var id, name, content string
		var index int
		if rows.Scan(&id, &name, &index, &content) != nil {
			return toolError("资料检索失败")
		}
		matches = append(matches, map[string]any{"file_id": id, "filename": name, "chunk_index": index, "content": content})
	}
	return map[string]any{"query": term, "matches": matches}
}

var textExtensions = map[string]bool{
	".txt": true, ".md": true, ".csv": true, ".json": true, ".py": true, ".js": true, ".ts": true,
	".vue": true, ".html": true, ".css": true, ".xml": true, ".yaml": true, ".yml": true, ".sql": true,
}

func validDisplayFilename(name string) bool {
	if name == "" || len([]rune(name)) > 100 || name == "." || name == ".." {
		return false
	}
	for _, ch := range name {
		if !(unicode.IsLetter(ch) || unicode.IsDigit(ch) || ch == ' ' || ch == '_' || ch == '.' || ch == '-' || ch == '(' || ch == ')') {
			return false
		}
	}
	return textExtensions[strings.ToLower(filepath.Ext(name))]
}
func (s *Server) saveTextFile(chatID, name, content string) map[string]any {
	if !validDisplayFilename(name) {
		return toolError("文件名或扩展名无效")
	}
	if strings.TrimSpace(content) == "" || len([]rune(content)) > 200000 {
		return toolError("文件内容不能为空且不能超过 20 万字符")
	}
	id, err := newUUID()
	if err != nil {
		return toolError("文件编号生成失败")
	}
	folder, err := s.artifactFolder(chatID)
	if err != nil {
		return toolError("成果目录创建失败")
	}
	ext := strings.ToLower(filepath.Ext(name))
	if err := os.WriteFile(filepath.Join(folder, id+ext), []byte(content), 0600); err != nil {
		return toolError("文件写入失败")
	}
	return map[string]any{"download_url": "/chat/files/" + chatID + "/" + id, "filename": name}
}
func validSearchURL(raw string) bool {
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "http" || u.Scheme == "https") && u.Hostname() != "" && u.User == nil
}
func searchWeb(ctx context.Context, query, key, endpoint string) map[string]any {
	term := strings.TrimSpace(query)
	if term == "" || len([]rune(term)) > 500 {
		return toolError("搜索词必须是 1 至 500 字符的非空字符串")
	}
	if key == "" {
		return toolError("未配置搜索密钥，请打开 API 设置。")
	}
	requestBody, _ := json.Marshal(map[string]any{
		"search_engine": "search_pro", "search_query": term, "count": 10,
		"search_recency_filter": "noLimit", "content_size": "medium",
	})
	req, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(requestBody))
	if err != nil {
		return toolError("搜索请求创建失败")
	}
	req.Header.Set("Authorization", "Bearer "+key)
	req.Header.Set("Content-Type", "application/json")
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.DialContext = (&net.Dialer{Timeout: 10 * time.Second}).DialContext
	client := &http.Client{Transport: transport, Timeout: 20 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return toolError("智谱搜索连接失败或超时")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return toolError(fmt.Sprintf("智谱搜索返回 HTTP %d，请检查控制台", resp.StatusCode))
	}
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if err != nil || len(raw) > 2*1024*1024 {
		return toolError("智谱搜索响应过大或无法读取")
	}
	var payload struct {
		Results []json.RawMessage `json:"search_result"`
	}
	if json.Unmarshal(raw, &payload) != nil || payload.Results == nil {
		return toolError("智谱没有返回预期的搜索结果列表")
	}
	sources := []map[string]any{}
	seen := map[string]bool{}
	for _, item := range payload.Results {
		if len(sources) >= 10 {
			break
		}
		var entry map[string]any
		if json.Unmarshal(item, &entry) != nil || entry == nil {
			continue
		}
		link, ok := entry["link"].(string)
		if !ok || !validSearchURL(link) {
			continue
		}
		parsed, _ := url.Parse(link)
		parsed.Fragment = ""
		link = parsed.String()
		if seen[link] {
			continue
		}
		seen[link] = true
		title, ok := entry["title"].(string)
		if !ok || title == "" {
			title = "未命名网页"
		}
		snippet, _ := entry["content"].(string)
		date, _ := entry["publish_date"].(string)
		if len([]rune(title)) > 200 {
			title = string([]rune(title)[:200])
		}
		if len([]rune(snippet)) > 2000 {
			snippet = string([]rune(snippet)[:2000])
		}
		var published any
		if date != "" {
			published = date
		}
		sources = append(sources, map[string]any{"title": title, "url": link, "snippet": snippet, "published_date": published})
	}

	return map[string]any{"provider": "zhipu", "query": term, "sources": sources}
}
