package main

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"

	"github.com/go-chi/chi/v5"
)

var uuidPattern = regexp.MustCompile("^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$")

type Server struct {
	store       *Store
	dataRoot    string
	staticDir   string
	backupToken string
	settings    *settingsService
	model       modelStreamer
	taskMu      sync.Mutex
	draftMu     sync.Mutex
	pendingMu   sync.Mutex
	pending     map[string]*pendingWorkspace
	tasks       map[string]*activeTask
}

func newServer(store *Store, dataRoot, staticDir string) *Server {
	return &Server{store: store, dataRoot: dataRoot, staticDir: staticDir, backupToken: os.Getenv("AGENT_BACKUP_TOKEN"), settings: &settingsService{vault: defaultVault()}, model: newHTTPModel(), tasks: map[string]*activeTask{}, pending: map[string]*pendingWorkspace{}}
}

func (s *Server) routes() http.Handler {
	router := chi.NewRouter()
	router.Post("/chat", s.plainChat)
	router.Post("/chat/stream", s.streamChat)
	router.Post("/chat/upload/{conversation_id}", s.uploadAttachment)
	router.Post("/chat/tasks/{task_id}/cancel", s.cancelTask)
	router.Post("/chat/tasks/{task_id}/workspace/{request_id}", s.resolveWorkspace)
	router.Get("/chat/settings", s.readSettings)
	router.Post("/chat/settings", s.writeSettings)
	router.Post("/chat/settings/test", s.testSettings)
	router.Get("/chat/usage", s.getUsage)
	router.Post("/chat/usage/limit", s.setUsageLimit)
	router.Get("/chat/backup", s.exportBackup)
	router.Post("/chat/backup/restore", s.stageRestore)
	router.Post("/chat/permissions/score", s.scorePermission)
	router.Get("/chat/skills", s.listSkills)
	router.Post("/chat/skills", s.createSkill)
	router.Patch("/chat/skills/{skill_id}", s.updateSkill)
	router.Delete("/chat/skills/{skill_id}", s.deleteSkill)
	router.Get("/chat/memories/shared", s.listSharedMemories)
	router.Post("/chat/memories/shared", s.createSharedMemory)
	router.Patch("/chat/memories/shared/{memory_id}", s.updateSharedMemory)
	router.Delete("/chat/memories/shared/{memory_id}", s.deleteSharedMemory)
	router.Get("/health", func(w http.ResponseWriter, r *http.Request) {
		sendJSON(w, 200, map[string]string{"status": "ok", "service": "agent-workspace"})
	})
	router.Route("/chat/history", func(r chi.Router) {
		r.Get("/", s.listHistory)
		r.Post("/", s.createHistory)
		r.Route("/{conversation_id}", func(r chi.Router) {
			r.Get("/runs", s.listRuns)
			r.Get("/skills", s.chatSkills)
			r.Put("/skills", s.setChatSkills)
			r.Get("/dev-tasks", s.listDevTasks)
			r.Post("/dev-tasks", s.createDevTask)
			r.Get("/dev-tasks/{dev_task_id}", s.getDevTask)
			r.Get("/dev-tasks/{dev_task_id}/events", s.listDevEvents)
			r.Post("/dev-tasks/{dev_task_id}/finish", s.finishDevTask)
			r.Get("/", s.getHistory)
			r.Patch("/", s.renameHistory)
			r.Delete("/", s.deleteHistory)
			r.Patch("/assistant", s.updateAssistant)
			r.Patch("/formats", s.updateFormats)
			r.Patch("/memory-settings", s.updateMemorySettings)
			r.Get("/memories", s.listIsolatedMemories)
			r.Post("/memory-preview", s.previewMemoryRequest)
			r.Get("/files", s.getFiles)
			r.Post("/analyze-image", s.analyzeImage)
			r.Get("/knowledge", s.getKnowledge)
			r.Post("/knowledge", s.uploadKnowledge)
			r.Delete("/knowledge/{file_id}", s.deleteKnowledge)
			r.Delete("/attachments/{file_id}", s.deleteAttachment)
			r.Get("/export", s.exportHistory)
		})
	})
	router.Get("/chat/files/{conversation_id}/{file_id}", s.downloadArtifact)
	router.Get("/chat/projects/{conversation_id}/{file_id}", s.projectManifest)
	router.Get("/chat/project-changes/{conversation_id}/{file_id}", s.projectChangeManifest)
	router.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/chat") || s.staticDir == "" {
			sendError(w, 404, "接口不存在")
			return
		}
		s.serveStatic(w, r)
	})
	return router
}

func sendJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}
func sendError(w http.ResponseWriter, status int, detail string) {
	sendJSON(w, status, map[string]string{"detail": detail})
}
func decodeJSON(r *http.Request, out any) error {
	return decodeJSONLimit(r, out, 65536)
}

// 聊天快照可能包含较多项目文件；仅聊天入口使用更大的上限，设置类接口保持原限制。
func decodeJSONLimit(r *http.Request, out any, limit int64) error {
	if r.Body == nil {
		return io.EOF
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, limit+1))
	if err != nil {
		return err
	}
	if int64(len(raw)) > limit {
		return errors.New("JSON 请求体过大")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return err
	}
	var trailing any
	if decoder.Decode(&trailing) != io.EOF {
		return errors.New("JSON 后有多余内容")
	}
	return nil
}
func newUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = value[6]&0x0f | 0x40
	value[8] = value[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", value[:4], value[4:6], value[6:8], value[8:10], value[10:]), nil
}
func chatID(r *http.Request) (string, bool) {
	id := chi.URLParam(r, "conversation_id")
	return id, uuidPattern.MatchString(id)
}
func updateError(w http.ResponseWriter, err error) bool {
	if errors.Is(err, sql.ErrNoRows) {
		sendError(w, 404, "聊天记录不存在")
		return true
	}
	if err != nil {
		sendError(w, 500, "数据库操作失败")
		return true
	}
	return false
}

func (s *Server) listHistory(w http.ResponseWriter, r *http.Request) {
	chats, err := s.store.listConversations(r.Context())
	if err != nil {
		sendError(w, 500, "读取聊天列表失败")
		return
	}
	sendJSON(w, 200, map[string]any{"conversations": chats})
}
func (s *Server) createHistory(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Title         *string `json:"title"`
		Persona       string  `json:"persona"`
		AssistantName string  `json:"assistant_name"`
	}
	input.AssistantName = "助手"
	if r.ContentLength != 0 && decodeJSON(r, &input) != nil {
		sendError(w, 422, "新建聊天参数无效")
		return
	}
	title := ""
	if input.Title != nil {
		title = strings.TrimSpace(*input.Title)
	}
	name := strings.TrimSpace(input.AssistantName)
	if len([]rune(title)) > 60 || len([]rune(input.Persona)) > 2000 || name == "" || len([]rune(name)) > 30 {
		sendError(w, 422, "标题或助手设定无效")
		return
	}
	id, err := newUUID()
	if err != nil {
		sendError(w, 500, "创建聊天编号失败")
		return
	}
	chat, err := s.store.createConversation(r.Context(), id, title, strings.TrimSpace(input.Persona), name)
	if err != nil {
		sendError(w, 500, "创建聊天失败")
		return
	}
	sendJSON(w, 201, chat)
}
func (s *Server) getHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	chat, err := s.store.getConversation(r.Context(), id)
	if updateError(w, err) {
		return
	}
	sendJSON(w, 200, chat)
}
func (s *Server) renameHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	var input struct {
		Title string `json:"title"`
	}
	if decodeJSON(r, &input) != nil {
		sendError(w, 422, "标题参数无效")
		return
	}
	title := strings.TrimSpace(input.Title)
	if title == "" || len([]rune(title)) > 60 {
		sendError(w, 422, "标题无效")
		return
	}
	err := s.store.updateConversation(r.Context(), id, "UPDATE conversations SET title=?,title_locked=1,updated_at=? WHERE id=?", title, utcNow())
	if updateError(w, err) {
		return
	}
	sendJSON(w, 200, map[string]string{"id": id, "title": title})
}
func (s *Server) updateAssistant(w http.ResponseWriter, r *http.Request) {
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	var input struct {
		Persona       string `json:"persona"`
		AssistantName string `json:"assistant_name"`
	}
	input.AssistantName = "助手"
	if decodeJSON(r, &input) != nil {
		sendError(w, 422, "助手设定无效")
		return
	}
	name, persona := strings.TrimSpace(input.AssistantName), strings.TrimSpace(input.Persona)
	if name == "" || len([]rune(name)) > 30 || len([]rune(persona)) > 2000 {
		sendError(w, 422, "助手设定无效")
		return
	}
	err := s.store.updateConversation(r.Context(), id, "UPDATE conversations SET persona=?,assistant_name=?,updated_at=? WHERE id=?", persona, name, utcNow())
	if updateError(w, err) {
		return
	}
	sendJSON(w, 200, map[string]string{"id": id, "persona": persona, "assistant_name": name})
}
func (s *Server) updateFormats(w http.ResponseWriter, r *http.Request) {
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	var input struct {
		Input  string `json:"input_format"`
		Output string `json:"output_format"`
	}
	input.Input, input.Output = "markdown", "markdown"
	if decodeJSON(r, &input) != nil || (input.Input != "markdown" && input.Input != "plain") ||
		(input.Output != "markdown" && input.Output != "plain" && input.Output != "json") {
		sendError(w, 422, "聊天格式无效")
		return
	}
	err := s.store.updateConversation(r.Context(), id, "UPDATE conversations SET input_format=?,output_format=? WHERE id=?", input.Input, input.Output)
	if updateError(w, err) {
		return
	}
	sendJSON(w, 200, map[string]string{"id": id, "input_format": input.Input, "output_format": input.Output})
}
func (s *Server) deleteHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	if updateError(w, s.store.deleteConversation(r.Context(), id)) {
		return
	}
	sendJSON(w, 200, map[string]any{"deleted": true, "id": id})
}
func (s *Server) getFiles(w http.ResponseWriter, r *http.Request) {
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	if _, err := s.store.getConversation(r.Context(), id); updateError(w, err) {
		return
	}
	attachments, err := s.store.listFiles(r.Context(), "attachments", id)
	if err != nil {
		sendError(w, 500, "读取附件失败")
		return
	}
	knowledge, err := s.store.listFiles(r.Context(), "knowledge_files", id)
	if err != nil {
		sendError(w, 500, "读取资料失败")
		return
	}
	sendJSON(w, 200, map[string]any{"attachments": attachments, "knowledge": knowledge})
}
func (s *Server) getKnowledge(w http.ResponseWriter, r *http.Request) {
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	if _, err := s.store.getConversation(r.Context(), id); updateError(w, err) {
		return
	}
	files, err := s.store.listFiles(r.Context(), "knowledge_files", id)
	if err != nil {
		sendError(w, 500, "读取资料失败")
		return
	}
	sendJSON(w, 200, map[string]any{"files": files})
}
func (s *Server) exportHistory(w http.ResponseWriter, r *http.Request) {
	id, ok := chatID(r)
	if !ok {
		sendError(w, 422, "聊天编号无效")
		return
	}
	if _, err := s.store.getConversation(r.Context(), id); updateError(w, err) {
		return
	}
	path := filepath.Join(s.dataRoot, "records", id, "chat.md")
	if _, err := os.Stat(path); err != nil {
		sendError(w, 404, "暂无可导出的记录")
		return
	}
	w.Header().Set("Content-Disposition", "attachment; filename=chat-"+id+".md")
	w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
	http.ServeFile(w, r, path)
}
func (s *Server) serveStatic(w http.ResponseWriter, r *http.Request) {
	root := filepath.Clean(s.staticDir)
	candidate := filepath.Join(root, filepath.FromSlash(strings.TrimPrefix(r.URL.Path, "/")))
	part, err := filepath.Rel(root, candidate)
	if err != nil || part == ".." || strings.HasPrefix(part, ".."+string(filepath.Separator)) {
		sendError(w, 404, "页面不存在")
		return
	}
	if info, err := os.Stat(candidate); err != nil || info.IsDir() {
		candidate = filepath.Join(root, "index.html")
	}
	http.ServeFile(w, r, candidate)
}
