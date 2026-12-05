package main

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"
)

var deviceName = regexp.MustCompile("(?i)^(CON|PRN|AUX|NUL|COM[1-9]|LPT[1-9])(\\.|$)")
var hashName = regexp.MustCompile("^[0-9a-f]{64}$")

type ProjectFile struct {
	Path    string `json:"path"`
	Content string `json:"content"`
}
type ProjectChange struct {
	Path         string  `json:"path"`
	Content      *string `json:"content"`
	BeforeSHA256 *string `json:"before_sha256"`
}
type projectDraft struct {
	ProjectName  string         `json:"project_name"`
	PlannedFiles []string       `json:"planned_files"`
	Files        []ProjectFile  `json:"files"`
	Status       string         `json:"status,omitempty"`
	Result       map[string]any `json:"result,omitempty"`
}

func validPart(part string) bool {
	if part == "" || part == "." || part == ".." || len([]rune(part)) > 100 || strings.EqualFold(part, ".git") || strings.HasSuffix(part, ".") || strings.HasSuffix(part, " ") || deviceName.MatchString(part) {
		return false
	}
	for _, ch := range part {
		if ch < 32 || strings.ContainsRune(string([]rune{60, 62, 58, 34, 124, 63, 42, 47, 92}), ch) {
			return false
		}
	}
	return true
}
func validProjectPath(value string) bool {
	if value == "" || len(value) > 240 || strings.HasPrefix(value, "/") || strings.ContainsRune(value, 92) {
		return false
	}
	for _, part := range strings.Split(value, "/") {
		if !validPart(part) {
			return false
		}
	}
	return true
}
func validateProjectFiles(name string, files []ProjectFile, min, max, limit int) error {
	if !validPart(name) || len(files) < min || len(files) > max {
		return errors.New("项目名称或文件数量无效")
	}
	seen := map[string]bool{}
	total := 0
	for _, file := range files {
		if !validProjectPath(file.Path) || !utf8.ValidString(file.Content) {
			return errors.New("项目文件路径或内容无效")
		}
		lower := strings.ToLower(file.Path)
		if seen[lower] {
			return errors.New("项目文件路径重复")
		}
		for other := range seen {
			if strings.HasPrefix(lower, other+"/") || strings.HasPrefix(other, lower+"/") {
				return errors.New("项目文件与目录重名")
			}
		}
		seen[lower] = true
		size := len([]byte(file.Content))
		if size > 100000 {
			return errors.New("单个项目文件超过 100 KB")
		}
		total += size
		if total > limit {
			return errors.New("项目总内容超过限制")
		}
	}
	return nil
}
func (s *Server) createProject(chatID, name string, files []ProjectFile, max, limit int) (map[string]any, error) {
	if err := validateProjectFiles(name, files, 2, max, limit); err != nil {
		return nil, err
	}
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	for _, file := range files {
		entry, err := writer.Create(name + "/" + file.Path)
		if err != nil {
			return nil, err
		}
		if _, err := entry.Write([]byte(file.Content)); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	id, err := newUUID()
	if err != nil {
		return nil, err
	}
	folder, err := s.artifactFolder(chatID)
	if err != nil {
		return nil, err
	}
	manifest, _ := json.Marshal(map[string]any{"project_name": name, "files": files})
	if err := os.WriteFile(filepath.Join(folder, id+".json"), manifest, 0600); err != nil {
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(folder, id+".zip"), archive.Bytes(), 0600); err != nil {
		return nil, err
	}
	names := []string{}
	for _, file := range files {
		names = append(names, file.Path)
	}
	return map[string]any{"download_url": "/chat/files/" + chatID + "/" + id, "manifest_url": "/chat/projects/" + chatID + "/" + id, "filename": name + ".zip", "project_name": name, "files": names, "file_count": len(files)}, nil
}
func (s *Server) draftPath(chatID, draftID string) (string, error) {
	if !uuidPattern.MatchString(draftID) {
		return "", errors.New("项目草稿编号无效")
	}
	return filepath.Join(s.dataRoot, "records", chatID, "project_drafts", draftID+".json"), nil
}
func (s *Server) readDraft(chatID, draftID string) (projectDraft, string, error) {
	path, err := s.draftPath(chatID, draftID)
	if err != nil {
		return projectDraft{}, "", err
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return projectDraft{}, "", errors.New("项目草稿不存在")
	}
	var draft projectDraft
	if json.Unmarshal(raw, &draft) != nil {
		return projectDraft{}, "", errors.New("项目草稿损坏")
	}
	return draft, path, nil
}
func writeDraft(path string, draft projectDraft) error {
	raw, err := json.Marshal(draft)
	if err != nil {
		return err
	}
	temp := path + ".tmp"
	if err := os.WriteFile(temp, raw, 0600); err != nil {
		return err
	}
	return os.Rename(temp, path)
}
func (s *Server) beginProject(chatID, name string, planned []string) (map[string]any, error) {
	if !validPart(name) || len(planned) < 2 || len(planned) > 200 {
		return nil, errors.New("项目名称或计划文件数量无效")
	}
	seen := map[string]bool{}
	for _, path := range planned {
		if !validProjectPath(path) {
			return nil, errors.New("计划文件路径无效")
		}
		lower := strings.ToLower(path)
		if seen[lower] {
			return nil, errors.New("计划文件重复")
		}
		for other := range seen {
			if strings.HasPrefix(lower, other+"/") || strings.HasPrefix(other, lower+"/") {
				return nil, errors.New("计划文件与目录重名")
			}
		}
		seen[lower] = true
	}
	id, err := newUUID()
	if err != nil {
		return nil, err
	}
	path, _ := s.draftPath(chatID, id)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return nil, err
	}
	if err := writeDraft(path, projectDraft{ProjectName: name, PlannedFiles: planned, Files: []ProjectFile{}}); err != nil {
		return nil, err
	}
	return map[string]any{"draft_id": id, "project_name": name, "file_count": 0, "planned_count": len(planned), "status": "draft"}, nil
}
func (s *Server) addProjectFiles(chatID, draftID string, files []ProjectFile) (map[string]any, error) {
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	draft, path, err := s.readDraft(chatID, draftID)
	if err != nil {
		return nil, err
	}
	if draft.Status == "complete" || len(files) < 1 || len(files) > 30 {
		return nil, errors.New("草稿已完成或本批文件数量无效")
	}
	combined := append(append([]ProjectFile{}, draft.Files...), files...)
	if err := validateProjectFiles(draft.ProjectName, combined, 1, 200, 2_000_000); err != nil {
		return nil, err
	}
	draft.Files = combined
	if err := writeDraft(path, draft); err != nil {
		return nil, err
	}
	existing := map[string]bool{}
	for _, file := range combined {
		existing[strings.ToLower(file.Path)] = true
	}
	remaining := []string{}
	for _, path := range draft.PlannedFiles {
		if !existing[strings.ToLower(path)] {
			remaining = append(remaining, path)
		}
	}
	preview := remaining
	if len(preview) > 40 {
		preview = preview[:40]
	}
	added := []string{}
	for _, file := range files {
		added = append(added, file.Path)
	}
	return map[string]any{"draft_id": draftID, "project_name": draft.ProjectName, "file_count": len(combined), "added": added, "remaining_count": len(remaining), "remaining_paths": preview, "status": "draft"}, nil
}
func (s *Server) finishProject(chatID, draftID string) (map[string]any, error) {
	s.draftMu.Lock()
	defer s.draftMu.Unlock()
	draft, path, err := s.readDraft(chatID, draftID)
	if err != nil {
		return nil, err
	}
	if draft.Status == "complete" {
		return draft.Result, nil
	}
	existing := map[string]bool{}
	for _, file := range draft.Files {
		existing[strings.ToLower(file.Path)] = true
	}
	for _, path := range draft.PlannedFiles {
		if !existing[strings.ToLower(path)] {
			return nil, errors.New("项目仍缺少计划文件")
		}
	}
	result, err := s.createProject(chatID, draft.ProjectName, draft.Files, 200, 2_000_000)
	if err != nil {
		return nil, err
	}
	result["draft_id"] = draftID
	result["status"] = "complete"
	draft.Status = "complete"
	draft.Result = result
	if err := writeDraft(path, draft); err != nil {
		return nil, err
	}
	return result, nil
}
func (s *Server) proposeChanges(chatID, name string, files []ProjectChange) (map[string]any, error) {
	if !validPart(name) || len(files) < 1 || len(files) > 20 {
		return nil, errors.New("项目名称或改动数量无效")
	}
	seen := map[string]bool{}
	total := 0
	paths := []string{}
	for _, file := range files {
		if !validProjectPath(file.Path) {
			return nil, errors.New("改动路径无效")
		}
		lower := strings.ToLower(file.Path)
		if seen[lower] {
			return nil, errors.New("改动路径重复")
		}
		seen[lower] = true
		if file.BeforeSHA256 != nil && !hashName.MatchString(*file.BeforeSHA256) {
			return nil, errors.New("原文件校验值无效")
		}
		if file.Content == nil && file.BeforeSHA256 == nil {
			return nil, errors.New("删除文件必须提供原文件校验值")
		}
		if file.Content != nil {
			size := len([]byte(*file.Content))
			if size > 100000 {
				return nil, errors.New("单个改动文件超过 100 KB")
			}
			total += size
			if total > 300000 {
				return nil, errors.New("本次改动超过 300 KB")
			}
		}
		paths = append(paths, file.Path)
	}
	id, err := newUUID()
	if err != nil {
		return nil, err
	}
	folder, err := s.artifactFolder(chatID)
	if err != nil {
		return nil, err
	}
	raw, _ := json.Marshal(map[string]any{"project_name": name, "files": files})
	if err := os.WriteFile(filepath.Join(folder, id+".patch.json"), raw, 0600); err != nil {
		return nil, err
	}
	return map[string]any{"changes_url": "/chat/project-changes/" + chatID + "/" + id, "project_name": name, "files": paths, "file_count": len(files)}, nil
}
