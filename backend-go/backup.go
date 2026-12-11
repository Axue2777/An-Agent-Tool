package main

import (
	"archive/zip"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
)

const maxBackupBytes int64 = 500 * 1024 * 1024
const maxArchiveBytes int64 = 256 * 1024 * 1024

var desktopBackupNames = []string{"projects.json", "permissions.json", "theme.json", "workspace.json"}
var themeImageNames = []string{"theme-background.png", "theme-background.jpg", "theme-background.webp"}

func (s *Server) allowedBackup(r *http.Request) bool {
	return s.backupToken != "" && r.Header.Get("X-Agent-Backup-Token") == s.backupToken && localSettingsRequest(r)
}

func writeBackupEntry(writer *zip.Writer, source, name string, total *int64, count *int) error {
	info, err := os.Lstat(source)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return nil
	}
	*count++
	*total += info.Size()
	if *count > 5000 || *total > maxBackupBytes {
		return fmt.Errorf("备份超过 5000 个文件或 500 MB")
	}
	input, err := os.Open(source)
	if err != nil {
		return err
	}
	defer input.Close()
	header := &zip.FileHeader{Name: name, Method: zip.Deflate}
	header.SetMode(0600)
	output, err := writer.CreateHeader(header)
	if err != nil {
		return err
	}
	_, err = io.Copy(output, input)
	return err
}

func addBackupTree(writer *zip.Writer, root, prefix string, total *int64, count *int) error {
	if _, err := os.Stat(root); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	return filepath.WalkDir(root, func(current string, entry os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if entry.Type()&os.ModeSymlink != 0 {
			if entry.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if entry.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(root, current)
		if err != nil {
			return err
		}
		return writeBackupEntry(writer, current, prefix+"/"+filepath.ToSlash(rel), total, count)
	})
}

func (s *Server) exportBackup(w http.ResponseWriter, r *http.Request) {
	if !s.allowedBackup(r) {
		sendError(w, 403, "备份只能从当前桌面程序执行")
		return
	}
	working, err := os.MkdirTemp(s.dataRoot, "backup-working-")
	if err != nil {
		sendError(w, 500, "创建备份暂存区失败")
		return
	}
	defer os.RemoveAll(working)
	// SQLite 在线快照避免直接复制正在写入的数据库文件。
	dbSnapshot := filepath.Join(working, "agent.db")
	if _, err = s.store.db.ExecContext(r.Context(), "VACUUM INTO ?", dbSnapshot); err != nil {
		sendError(w, 500, "数据库快照失败")
		return
	}
	archivePath := filepath.Join(working, "backup.zip")
	output, err := os.Create(archivePath)
	if err != nil {
		sendError(w, 500, "创建备份包失败")
		return
	}
	archive := zip.NewWriter(output)
	count := 0
	var total int64
	add := func(source, name string) error { return writeBackupEntry(archive, source, name, &total, &count) }
	err = add(dbSnapshot, "agent.db")
	if err == nil {
		err = addBackupTree(archive, filepath.Join(s.dataRoot, "records"), "records", &total, &count)
	}
	desktop := os.Getenv("AGENT_DESKTOP_DATA")
	if err == nil && desktop != "" {
		for _, name := range append(append([]string{}, desktopBackupNames...), themeImageNames...) {
			if _, statErr := os.Stat(filepath.Join(desktop, name)); statErr == nil {
				err = add(filepath.Join(desktop, name), "desktop/"+name)
				if err != nil {
					break
				}
			}
		}
		if err == nil {
			err = addBackupTree(archive, filepath.Join(desktop, "project-checkpoints"), "desktop/project-checkpoints", &total, &count)
		}
	}
	if err == nil {
		metadata, _ := json.Marshal(map[string]any{"format": "agent-workspace-backup-v1",
			"created_at": utcNow(), "api_keys_included": false})
		var entry io.Writer
		entry, err = archive.Create("manifest.json")
		if err == nil {
			_, err = entry.Write(metadata)
		}
	}
	if closeErr := archive.Close(); err == nil {
		err = closeErr
	}
	if closeErr := output.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		sendError(w, 500, "备份失败："+err.Error())
		return
	}
	w.Header().Set("Content-Type", "application/zip")
	w.Header().Set("Content-Disposition", "attachment; filename=AgentWorkspace-backup.zip")
	http.ServeFile(w, r, archivePath)
}

func validBackupName(name string) bool {
	if name == "" || strings.ContainsAny(name, "\\:\x00") || path.Clean(name) != name || strings.HasPrefix(name, "/") || strings.HasPrefix(name, "../") {
		return false
	}
	if name == "agent.db" || name == "manifest.json" {
		return true
	}
	if strings.HasPrefix(name, "records/") {
		parts := strings.Split(name, "/")
		return len(parts) >= 3 && uuidPattern.MatchString(parts[1])
	}
	if strings.HasPrefix(name, "desktop/") {
		rel := strings.TrimPrefix(name, "desktop/")
		for _, allowed := range append(append([]string{}, desktopBackupNames...), themeImageNames...) {
			if rel == allowed {
				return true
			}
		}
		parts := strings.Split(rel, "/")
		return len(parts) == 3 && parts[0] == "project-checkpoints" && uuidPattern.MatchString(parts[1]) && strings.HasSuffix(parts[2], ".json")
	}
	return false
}

func (s *Server) stageRestore(w http.ResponseWriter, r *http.Request) {
	if !s.allowedBackup(r) {
		sendError(w, 403, "恢复只能从当前桌面程序执行")
		return
	}
	pending := filepath.Join(s.dataRoot, "restore-pending")
	if _, err := os.Stat(pending); err == nil {
		sendError(w, 409, "已有待恢复备份，请先重启软件")
		return
	}
	stage, err := os.MkdirTemp(s.dataRoot, "restore-staging-")
	if err != nil {
		sendError(w, 500, "创建恢复暂存区失败")
		return
	}
	defer os.RemoveAll(stage)
	archivePath := filepath.Join(stage, "upload.zip")
	archiveFile, err := os.Create(archivePath)
	if err != nil {
		sendError(w, 500, "接收备份失败")
		return
	}
	bytes, err := io.Copy(archiveFile, io.LimitReader(r.Body, maxArchiveBytes+1))
	archiveFile.Close()
	if err != nil || bytes > maxArchiveBytes {
		sendError(w, 413, "备份包超过 256 MB")
		return
	}
	archive, err := zip.OpenReader(archivePath)
	if err != nil {
		sendError(w, 422, "备份 ZIP 无效")
		return
	}
	defer archive.Close()
	if len(archive.File) > 5001 {
		sendError(w, 422, "备份文件数量过多")
		return
	}
	var total int64
	seen := map[string]bool{}
	for _, file := range archive.File {
		name := file.Name
		if !validBackupName(name) || seen[name] || !file.Mode().IsRegular() {
			sendError(w, 422, "备份中包含不允许的路径或文件")
			return
		}
		seen[name] = true
		total += int64(file.UncompressedSize64)
		if total > maxBackupBytes {
			sendError(w, 413, "备份展开后超过 500 MB")
			return
		}
		dest := filepath.Join(stage, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(dest), 0700); err != nil {
			sendError(w, 500, "暂存目录失败")
			return
		}
		input, openErr := file.Open()
		if openErr != nil {
			sendError(w, 422, "备份文件损坏")
			return
		}
		output, createErr := os.OpenFile(dest, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if createErr != nil {
			input.Close()
			sendError(w, 500, "暂存文件失败")
			return
		}
		written, copyErr := io.Copy(output, io.LimitReader(input, int64(file.UncompressedSize64)+1))
		input.Close()
		output.Close()
		if copyErr != nil || written != int64(file.UncompressedSize64) {
			sendError(w, 422, "备份文件损坏")
			return
		}
	}
	if !seen["agent.db"] || !seen["manifest.json"] {
		sendError(w, 422, "不是 Agent 工作台备份")
		return
	}
	if err := os.MkdirAll(filepath.Join(stage, "records"), 0700); err != nil {
		sendError(w, 500, "暂存聊天文件失败")
		return
	}
	var manifest struct {
		Format string `json:"format"`
	}
	meta, err := os.ReadFile(filepath.Join(stage, "manifest.json"))
	if err != nil || json.Unmarshal(meta, &manifest) != nil || manifest.Format != "agent-workspace-backup-v1" {
		sendError(w, 422, "备份格式不兼容")
		return
	}
	check, err := sql.Open("sqlite", filepath.Join(stage, "agent.db"))
	if err != nil {
		sendError(w, 422, "备份数据库无效")
		return
	}
	var name string
	err = check.QueryRow("SELECT name FROM sqlite_master WHERE type='table' AND name='conversations'").Scan(&name)
	check.Close()
	if err != nil {
		sendError(w, 422, "备份数据库缺少聊天记录")
		return
	}
	archive.Close()
	if err := os.Remove(archivePath); err != nil {
		sendError(w, 500, "整理暂存区失败")
		return
	}
	if err := os.Rename(stage, pending); err != nil {
		sendError(w, 500, "安排恢复失败")
		return
	}
	sendJSON(w, 200, map[string]any{"status": "restart_required", "files": len(archive.File) - 1})
}

// 服务启动前替换文件；原数据移入 pre-restore 目录，失败则回滚。
func applyPendingRestore(dataRoot, desktopRoot string) error {
	pending := filepath.Join(dataRoot, "restore-pending")
	if _, err := os.Stat(filepath.Join(pending, "manifest.json")); errors.Is(err, os.ErrNotExist) {
		return nil
	} else if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(pending, "agent.db")); err != nil {
		return err
	}
	backup := filepath.Join(dataRoot, "pre-restore-"+time.Now().UTC().Format("20060102-150405"))
	if err := os.MkdirAll(backup, 0700); err != nil {
		return err
	}
	type transfer struct{ from, to string }
	old, fresh := []transfer{}, []transfer{}
	items := []struct{ source, destination, oldPath string }{
		{filepath.Join(pending, "agent.db"), filepath.Join(dataRoot, "agent.db"), filepath.Join(backup, "agent.db")},
		{filepath.Join(pending, "records"), filepath.Join(dataRoot, "records"), filepath.Join(backup, "records")},
	}
	if desktopRoot != "" {
		for _, name := range append(append([]string{}, desktopBackupNames...), themeImageNames...) {
			items = append(items, struct{ source, destination, oldPath string }{
				filepath.Join(pending, "desktop", name), filepath.Join(desktopRoot, name), filepath.Join(backup, "desktop", name)})
		}
		items = append(items, struct{ source, destination, oldPath string }{
			filepath.Join(pending, "desktop", "project-checkpoints"), filepath.Join(desktopRoot, "project-checkpoints"), filepath.Join(backup, "desktop", "project-checkpoints")})
	}
	rollback := func() {
		for i := len(fresh) - 1; i >= 0; i-- {
			_ = os.Rename(fresh[i].to, fresh[i].from)
		}
		for i := len(old) - 1; i >= 0; i-- {
			_ = os.Rename(old[i].to, old[i].from)
		}
	}
	for _, item := range items {
		if _, err := os.Stat(item.source); errors.Is(err, os.ErrNotExist) {
			continue
		} else if err != nil {
			rollback()
			return err
		}
		if _, err := os.Stat(item.destination); err == nil {
			if err := os.MkdirAll(filepath.Dir(item.oldPath), 0700); err != nil {
				rollback()
				return err
			}
			if err := os.Rename(item.destination, item.oldPath); err != nil {
				rollback()
				return err
			}
			old = append(old, transfer{item.destination, item.oldPath})
		} else if !errors.Is(err, os.ErrNotExist) {
			rollback()
			return err
		}
		if err := os.MkdirAll(filepath.Dir(item.destination), 0700); err != nil {
			rollback()
			return err
		}
		if err := os.Rename(item.source, item.destination); err != nil {
			rollback()
			return err
		}
		fresh = append(fresh, transfer{item.source, item.destination})
	}
	return os.RemoveAll(pending)
}
