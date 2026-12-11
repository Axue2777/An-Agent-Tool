package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"errors"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/go-chi/chi/v5"
)

const maxUploadBytes = 10 * 1024 * 1024

func readUpload(w http.ResponseWriter, r *http.Request) (string, []byte, bool) {
	reader, err := r.MultipartReader()
	if err != nil {
		sendError(w, 422, "请上传文件")
		return "", nil, false
	}
	for {
		part, err := reader.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			sendError(w, 400, "上传格式错误")
			return "", nil, false
		}
		if part.FormName() != "file" {
			part.Close()
			continue
		}
		name := part.FileName()
		if name == "" {
			name = "attachment.txt"
		}
		content, err := io.ReadAll(io.LimitReader(part, maxUploadBytes+1))
		part.Close()
		if err != nil {
			sendError(w, 400, "无法读取上传文件")
			return "", nil, false
		}
		if len(content) > maxUploadBytes {
			sendError(w, 413, "文件不能超过 10 MB")
			return "", nil, false
		}
		clean := strings.Join(strings.Fields(name), " ")
		runes := []rune(clean)
		if len(runes) > 120 {
			clean = string(runes[:120])
		}
		return clean, content, true
	}
	sendError(w, 422, "缺少 file 文件")
	return "", nil, false
}
func (s *Server) checkUploadChat(w http.ResponseWriter, r *http.Request) (string, bool) {
	id := chi.URLParam(r, "conversation_id")
	if !uuidPattern.MatchString(id) {
		sendError(w, 422, "聊天编号无效")
		return "", false
	}
	if _, err := s.store.getConversation(r.Context(), id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			sendError(w, 404, "聊天不存在")
		} else {
			sendError(w, 500, "读取聊天失败")
		}
		return "", false
	}
	return id, true
}
func (s *Server) uploadAttachment(w http.ResponseWriter, r *http.Request) {
	chatID, ok := s.checkUploadChat(w, r)
	if !ok {
		return
	}
	name, content, ok := readUpload(w, r)
	if !ok {
		return
	}
	suffix := documentSuffix(name)
	isImage := suffix == ".png" || suffix == ".jpg" || suffix == ".jpeg"
	if isImage {
		info, format, err := image.DecodeConfig(bytes.NewReader(content))
		expected := "jpeg"
		if suffix == ".png" {
			expected = "png"
		}
		if err != nil || format != expected || int64(info.Width)*int64(info.Height) > 40_000_000 {
			sendError(w, 400, "无效图片或图片像素过大")
			return
		}
	}
	text, err := parseDocument(content, suffix)
	if err != nil && !isImage {
		sendError(w, 400, err.Error())
		return
	}
	if !isImage && strings.TrimSpace(text) == "" {
		sendError(w, 400, "没有提取到可用文字")
		return
	}
	id, err := newUUID()
	if err != nil {
		sendError(w, 500, "附件编号生成失败")
		return
	}
	folder := filepath.Join(s.dataRoot, "records", chatID, "attachments")
	if err := os.MkdirAll(folder, 0700); err != nil {
		sendError(w, 500, "保存附件失败")
		return
	}
	if isImage {
		if err := os.WriteFile(filepath.Join(folder, id+suffix), content, 0600); err != nil {
			sendError(w, 500, "保存图片失败")
			return
		}
	} else {
		// 保留用户明确上传的原始字节；二进制可按需分段查看，不执行文件。
		if err := os.WriteFile(filepath.Join(folder, id+".bin"), content, 0600); err != nil {
			sendError(w, 500, "保存附件原文件失败")
			return
		}
	}
	if strings.TrimSpace(text) != "" {
		if err := os.WriteFile(filepath.Join(folder, id+".txt"), []byte(text), 0600); err != nil {
			sendError(w, 500, "保存附件文字失败")
			return
		}
	}
	kind := "document"
	if isImage {
		kind = "image"
	}
	_, err = s.store.db.ExecContext(r.Context(), "INSERT INTO attachments(id,conversation_id,filename,kind,created_at) VALUES(?,?,?,?,?)", id, chatID, name, kind, utcNow())
	if err != nil {
		sendError(w, 500, "保存附件记录失败")
		return
	}
	_ = s.appendRecord(chatID, "上传附件", "名称："+name+string([]byte{10, 10})+"编号："+id)
	sendJSON(w, 200, map[string]any{"file_id": id, "filename": name, "characters": len([]rune(text)), "kind": kind})
}
func (s *Server) uploadKnowledge(w http.ResponseWriter, r *http.Request) {
	chatID, ok := s.checkUploadChat(w, r)
	if !ok {
		return
	}
	name, content, ok := readUpload(w, r)
	if !ok {
		return
	}
	suffix := documentSuffix(name)
	if suffix == ".png" || suffix == ".jpg" || suffix == ".jpeg" {
		sendError(w, 400, "资料库不支持这种文件格式")
		return
	}
	var result map[string]any
	var err error
	if suffix == ".csv" && inventoryCSV(content) {
		result, err = s.addInventoryCSV(r.Context(), chatID, name, content)
	} else {
		var text string
		text, err = parseDocument(content, suffix)
		if err == nil {
			result, err = s.addDocumentKnowledge(r.Context(), chatID, name, text)
		}
	}
	if err != nil {
		sendError(w, 400, err.Error())
		return
	}
	_ = s.appendRecord(chatID, "资料库上传", "名称："+name+string([]byte{10, 10})+"类型："+result["kind"].(string)+string([]byte{10, 10})+"编号："+result["id"].(string))
	sendJSON(w, 201, result)
}

// 库存模板才按商品库存导入；普通 CSV 作为可检索表格文字处理。
func inventoryCSV(content []byte) bool {
	content = bytes.TrimPrefix(content, []byte{0xef, 0xbb, 0xbf})
	reader := csv.NewReader(bytes.NewReader(content))
	header, err := reader.Read()
	return err == nil && len(header) >= 2 &&
		strings.EqualFold(strings.TrimSpace(header[0]), "product_name") &&
		strings.EqualFold(strings.TrimSpace(header[1]), "stock")
}
func (s *Server) addDocumentKnowledge(ctx context.Context, chatID, name, text string) (map[string]any, error) {
	runes := []rune(text)
	if strings.TrimSpace(text) == "" {
		return nil, errors.New("资料中没有可用文字")
	}
	if len(runes) > 200000 {
		return nil, errors.New("单份资料解析后最多 20 万字")
	}
	id, err := newUUID()
	if err != nil {
		return nil, err
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO knowledge_files(id,conversation_id,filename,kind,created_at) VALUES(?,?,?,'document',?)", id, chatID, name, utcNow()); err != nil {
		return nil, err
	}
	for start, index := 0, 0; start < len(runes); start, index = start+1200, index+1 {
		end := start + 1200
		if end > len(runes) {
			end = len(runes)
		}
		if _, err := tx.ExecContext(ctx, "INSERT INTO knowledge_chunks(file_id,chunk_index,content) VALUES(?,?,?)", id, index, string(runes[start:end])); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "filename": name, "kind": "document"}, nil
}
func (s *Server) addInventoryCSV(ctx context.Context, chatID, name string, content []byte) (map[string]any, error) {
	content = bytes.TrimPrefix(content, []byte{0xef, 0xbb, 0xbf})
	if !utf8.Valid(content) {
		return nil, errors.New("库存 CSV 必须使用 UTF-8 编码")
	}
	reader := csv.NewReader(bytes.NewReader(content))
	reader.FieldsPerRecord = 2
	header, err := reader.Read()
	if err != nil || len(header) != 2 || header[0] != "product_name" || header[1] != "stock" {
		return nil, errors.New("库存 CSV 表头必须是 product_name,stock")
	}
	type item struct {
		name  string
		stock int
	}
	items := []item{}
	seen := map[string]bool{}
	for {
		row, err := reader.Read()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, errors.New("库存 CSV 格式错误")
		}
		if len(items) >= 1000 {
			return nil, errors.New("库存 CSV 最多 1000 行")
		}
		product := strings.TrimSpace(row[0])
		stockText := strings.TrimSpace(row[1])
		if product == "" || len([]rune(product)) > 100 || seen[product] {
			return nil, errors.New("商品名为空、过长或重复")
		}
		if stockText == "" {
			return nil, errors.New("库存必须是非负整数")
		}
		for _, char := range stockText {
			if char < '0' || char > '9' {
				return nil, errors.New("库存必须是非负整数")
			}
		}
		stock, err := strconv.Atoi(stockText)
		if err != nil || stock > 1_000_000_000 {
			return nil, errors.New("库存数值过大")
		}
		items = append(items, item{product, stock})
		seen[product] = true
	}
	if len(items) == 0 {
		return nil, errors.New("库存 CSV 不能为空")
	}
	id, err := newUUID()
	if err != nil {
		return nil, err
	}
	tx, err := s.store.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "INSERT INTO knowledge_files(id,conversation_id,filename,kind,created_at) VALUES(?,?,?,'inventory',?)", id, chatID, name, utcNow()); err != nil {
		return nil, err
	}
	for _, item := range items {
		_, err := tx.ExecContext(ctx, "INSERT INTO inventory_items(conversation_id,product_name,stock,file_id) VALUES(?,?,?,?) ON CONFLICT(conversation_id,product_name) DO UPDATE SET stock=excluded.stock,file_id=excluded.file_id", chatID, item.name, item.stock, id)
		if err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return map[string]any{"id": id, "filename": name, "kind": "inventory", "count": len(items)}, nil
}
