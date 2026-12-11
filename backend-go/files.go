package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"time"

	"github.com/go-chi/chi/v5"
)

// artifactTypes 只允许下载已知扩展名；路径仅由通过 UUID 验证的编号组成。
var artifactTypes = []struct{ suffix, media, name string }{
	{".md", "text/markdown; charset=utf-8", "report.md"},
	{".pptx", "application/vnd.openxmlformats-officedocument.presentationml.presentation", "presentation.pptx"},
	{".png", "image/png", "generated.png"},
	{".jpg", "image/jpeg", "generated.jpg"},
	{".docx", "application/vnd.openxmlformats-officedocument.wordprocessingml.document", "document.docx"},
	{".xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", "spreadsheet.xlsx"},
	{".pdf", "application/pdf", "document.pdf"},
	{".zip", "application/zip", "project.zip"},
	{".txt", "text/plain; charset=utf-8", "file.txt"},
	{".csv", "text/plain; charset=utf-8", "file.csv"},
	{".json", "text/plain; charset=utf-8", "file.json"},
	{".py", "text/plain; charset=utf-8", "file.py"},
	{".js", "text/plain; charset=utf-8", "file.js"},
	{".ts", "text/plain; charset=utf-8", "file.ts"},
	{".vue", "text/plain; charset=utf-8", "file.vue"},
	{".html", "text/plain; charset=utf-8", "file.html"},
	{".css", "text/plain; charset=utf-8", "file.css"},
	{".xml", "text/plain; charset=utf-8", "file.xml"},
	{".yaml", "text/plain; charset=utf-8", "file.yaml"},
	{".yml", "text/plain; charset=utf-8", "file.yml"},
	{".sql", "text/plain; charset=utf-8", "file.sql"},
}

func twoIDs(r *http.Request) (string, string, bool) {
	chat, file := chi.URLParam(r, "conversation_id"), chi.URLParam(r, "file_id")
	return chat, file, uuidPattern.MatchString(chat) && uuidPattern.MatchString(file)
}
func (s *Server) artifactPath(chat, file, suffix string) string {
	return filepath.Join(s.dataRoot, "records", chat, "artifacts", file+suffix)
}
func (s *Server) downloadArtifact(w http.ResponseWriter, r *http.Request) {
	chat, file, ok := twoIDs(r)
	if !ok {
		sendError(w, 422, "文件编号无效")
		return
	}
	for _, kind := range artifactTypes {
		path := s.artifactPath(chat, file, kind.suffix)
		if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
			disposition := "attachment"
			if kind.suffix == ".png" || kind.suffix == ".jpg" {
				disposition = "inline"
			}
			w.Header().Set("Content-Type", kind.media)
			w.Header().Set("Content-Disposition", fmt.Sprintf("%s; filename=%q", disposition, kind.name))
			http.ServeFile(w, r, path)
			return
		}
	}
	sendError(w, 404, "成果文件不存在")
}

func (s *Server) readManifest(w http.ResponseWriter, r *http.Request, suffix, missing string, requireZip bool) {
	chat, file, ok := twoIDs(r)
	if !ok {
		sendError(w, 422, "文件编号无效")
		return
	}
	path := s.artifactPath(chat, file, suffix)
	if requireZip {
		if info, err := os.Stat(s.artifactPath(chat, file, ".zip")); err != nil || !info.Mode().IsRegular() {
			sendError(w, 404, missing)
			return
		}
	}
	raw, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		sendError(w, 404, missing)
		return
	}
	if err != nil || !json.Valid(raw) {
		sendError(w, 500, "项目清单读取失败")
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	_, _ = w.Write(raw)
}
func (s *Server) projectManifest(w http.ResponseWriter, r *http.Request) {
	s.readManifest(w, r, ".json", "项目不存在", true)
}
func (s *Server) projectChangeManifest(w http.ResponseWriter, r *http.Request) {
	s.readManifest(w, r, ".patch.json", "项目改动不存在", false)
}

// appendRecord 与 Python 版共用 records/<会话>/chat.md 的格式。
func (s *Server) appendRecord(chat, role, content string) error {
	folder := filepath.Join(s.dataRoot, "records", chat)
	if err := os.MkdirAll(folder, 0700); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(folder, "chat.md"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if info.Size() == 0 {
		if _, err := fmt.Fprintf(f, "# 聊天记录\n\n会话编号：%s\n", chat); err != nil {
			return err
		}
	}
	shanghai, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		shanghai = time.FixedZone("CST", 8*3600)
	}
	_, err = fmt.Fprintf(f, "\n## %s｜%s\n\n%s\n", role, time.Now().In(shanghai).Format("2006-01-02T15:04:05+08:00"), content)
	return err
}

func (s *Store) deleteOwnedFile(r *http.Request, table, chat, file string) error {
	if table != "attachments" && table != "knowledge_files" {
		return errors.New("无效文件表")
	}
	result, err := s.db.ExecContext(r.Context(), "DELETE FROM "+table+" WHERE conversation_id=? AND id=?", chat, file)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count == 0 {
		return sql.ErrNoRows
	}
	return nil
}
func (s *Server) deleteKnowledge(w http.ResponseWriter, r *http.Request) {
	chat, file, ok := twoIDs(r)
	if !ok {
		sendError(w, 422, "文件编号无效")
		return
	}
	if err := s.store.deleteOwnedFile(r, "knowledge_files", chat, file); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			sendError(w, 404, "资料不存在")
		} else {
			sendError(w, 500, "删除资料失败")
		}
		return
	}
	if err := s.appendRecord(chat, "资料库删除", "编号："+file); err != nil {
		sendError(w, 500, "资料已删除，但记录写入失败")
		return
	}
	sendJSON(w, 200, map[string]bool{"deleted": true})
}
func (s *Server) deleteAttachment(w http.ResponseWriter, r *http.Request) {
	chat, file, ok := twoIDs(r)
	if !ok {
		sendError(w, 422, "文件编号无效")
		return
	}
	if err := s.store.deleteOwnedFile(r, "attachments", chat, file); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			sendError(w, 404, "当前聊天没有这个附件")
		} else {
			sendError(w, 500, "删除附件失败")
		}
		return
	}
	folder := filepath.Join(s.dataRoot, "records", chat, "attachments")
	for _, suffix := range []string{".txt", ".bin", ".png", ".jpg", ".jpeg"} {
		if err := os.Remove(filepath.Join(folder, file+suffix)); err != nil && !errors.Is(err, os.ErrNotExist) {
			sendError(w, 500, "附件记录已删除，但磁盘文件清理失败")
			return
		}
	}
	if err := s.appendRecord(chat, "删除附件", "编号："+file); err != nil {
		sendError(w, 500, "附件已删除，但记录写入失败")
		return
	}
	sendJSON(w, 200, map[string]bool{"deleted": true})
}
