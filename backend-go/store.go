package main

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite"
)

// Store 复用 Python 版的 agent.db；迁移只补缺失字段，不删除旧聊天。
type Store struct{ db *sql.DB }

// 从数据库打开东西
func openStore(path string) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil { //err是创建失败的时候才有值
		return nil, err
	}
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1) // 限制数据库最大打开连接数

	for _, pragma := range []string{"PRAGMA busy_timeout=10000", "PRAGMA foreign_keys=ON"} { // 给数据库改设置的开关
		if _, err = db.Exec(pragma); err != nil {
			db.Close()
			return nil, err
		}
	}
	store := &Store{db: db}
	if err = store.migrate(); err != nil {
		db.Close()
		return nil, err
	}
	return store, nil
}

// 连接管理

// db.Open / sql.Open——注意是包函数 sql.Open，不是 db.Open
// db.Ping()——真正连一下库，检测可用
// db.Close()
// db.SetMaxOpenConns(n)、db.SetMaxIdleConns(n)、db.SetConnMaxLifetime(d)、db.SetConnMaxIdleTime(d)
// db.Stats()——看连接池状态
// 执行 SQL

// db.Exec(q, args...)——INSERT/UPDATE/DELETE/DDL，返回 sql.Result
// db.Query(q, args...)——返回多行 *sql.Rows
// db.QueryRow(q, args...)——最多一行，返回 *sql.Row
// db.QueryContext / QueryRowContext / ExecContext——带 context，能超时取消，实际项目更推荐
// 预处理语句

// db.Prepare(q) → *sql.Stmt，返回 .Exec / .Query / .QueryRow
// db.PrepareContext
// 事务

// db.Begin() → *sql.Tx
// db.BeginTx(ctx, &sql.TxOptions{})——可设隔离级别
// sql.Tx 上对应的是 tx.Exec / tx.Query / tx.QueryRow / tx.Commit() / tx.Rollback()。

// sql.Result 只有两个方法：LastInsertId()、RowsAffected()
func (s *Store) close() error { return s.db.Close() }

func (s *Store) migrate() error {
	statements := []string{
		"CREATE TABLE IF NOT EXISTS conversations (id TEXT PRIMARY KEY, title TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)",
		"CREATE TABLE IF NOT EXISTS messages (id INTEGER PRIMARY KEY AUTOINCREMENT, conversation_id TEXT NOT NULL, role TEXT NOT NULL CHECK(role IN ('user','assistant')), content TEXT NOT NULL, tool_steps_json TEXT NOT NULL DEFAULT '[]', created_at TEXT NOT NULL, FOREIGN KEY(conversation_id) REFERENCES conversations(id))",
		"CREATE INDEX IF NOT EXISTS idx_messages_conversation ON messages(conversation_id,id)",
		"CREATE TABLE IF NOT EXISTS attachments (id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL, filename TEXT NOT NULL, kind TEXT NOT NULL, created_at TEXT NOT NULL, FOREIGN KEY(conversation_id) REFERENCES conversations(id) ON DELETE CASCADE)",
		"CREATE TABLE IF NOT EXISTS knowledge_files (id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL, filename TEXT NOT NULL, kind TEXT NOT NULL CHECK(kind IN ('document','inventory')), created_at TEXT NOT NULL, FOREIGN KEY(conversation_id) REFERENCES conversations(id) ON DELETE CASCADE)",
		"CREATE TABLE IF NOT EXISTS knowledge_chunks (id INTEGER PRIMARY KEY AUTOINCREMENT, file_id TEXT NOT NULL, chunk_index INTEGER NOT NULL, content TEXT NOT NULL, FOREIGN KEY(file_id) REFERENCES knowledge_files(id) ON DELETE CASCADE)",
		"CREATE INDEX IF NOT EXISTS idx_knowledge_chat ON knowledge_files(conversation_id)",
		"CREATE TABLE IF NOT EXISTS inventory_items (conversation_id TEXT NOT NULL, product_name TEXT NOT NULL, stock INTEGER NOT NULL CHECK(stock>=0), file_id TEXT NOT NULL, PRIMARY KEY(conversation_id,product_name), FOREIGN KEY(conversation_id) REFERENCES conversations(id) ON DELETE CASCADE, FOREIGN KEY(file_id) REFERENCES knowledge_files(id) ON DELETE CASCADE)",
		// 记忆目录只保存关键词和消息编号；原文仍留在当前聊天的 messages 表。
		"CREATE TABLE IF NOT EXISTS memory_index (conversation_id TEXT NOT NULL, message_id INTEGER NOT NULL, term TEXT NOT NULL, PRIMARY KEY(message_id,term), FOREIGN KEY(message_id) REFERENCES messages(id) ON DELETE CASCADE)",
		"CREATE INDEX IF NOT EXISTS idx_memory_index_chat_term ON memory_index(conversation_id,term)",
		"CREATE TABLE IF NOT EXISTS memory_index_state (id INTEGER PRIMARY KEY CHECK(id=1), last_message_id INTEGER NOT NULL DEFAULT 0)",
		"CREATE TABLE IF NOT EXISTS shared_memories (id TEXT PRIMARY KEY, content TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)",
		// 开发任务和技能均按聊天关联，避免不同聊天误用项目上下文。
		"CREATE TABLE IF NOT EXISTS dev_tasks (id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL, goal TEXT NOT NULL, status TEXT NOT NULL, steps_json TEXT NOT NULL DEFAULT '[]', created_at TEXT NOT NULL, updated_at TEXT NOT NULL, FOREIGN KEY(conversation_id) REFERENCES conversations(id) ON DELETE CASCADE)",
		"CREATE INDEX IF NOT EXISTS idx_dev_tasks_chat ON dev_tasks(conversation_id,updated_at)",
		"CREATE TABLE IF NOT EXISTS dev_events (id INTEGER PRIMARY KEY AUTOINCREMENT, task_id TEXT NOT NULL, kind TEXT NOT NULL, summary TEXT NOT NULL, detail_json TEXT NOT NULL DEFAULT '{}', created_at TEXT NOT NULL, FOREIGN KEY(task_id) REFERENCES dev_tasks(id) ON DELETE CASCADE)",
		"CREATE TABLE IF NOT EXISTS agent_skills (id TEXT PRIMARY KEY, name TEXT NOT NULL, description TEXT NOT NULL, instructions TEXT NOT NULL, created_at TEXT NOT NULL, updated_at TEXT NOT NULL)",
		"CREATE TABLE IF NOT EXISTS chat_skills (conversation_id TEXT NOT NULL, skill_id TEXT NOT NULL, PRIMARY KEY(conversation_id,skill_id), FOREIGN KEY(conversation_id) REFERENCES conversations(id) ON DELETE CASCADE, FOREIGN KEY(skill_id) REFERENCES agent_skills(id) ON DELETE CASCADE)",
		// 每轮操作即时记录，进程异常退出后可以从已完成步骤继续核对。
		"CREATE TABLE IF NOT EXISTS execution_runs (id TEXT PRIMARY KEY, conversation_id TEXT NOT NULL, user_message_id INTEGER NOT NULL, status TEXT NOT NULL, steps_json TEXT NOT NULL DEFAULT '[]', error TEXT NOT NULL DEFAULT '', started_at TEXT NOT NULL, updated_at TEXT NOT NULL, FOREIGN KEY(conversation_id) REFERENCES conversations(id) ON DELETE CASCADE)",
		"CREATE INDEX IF NOT EXISTS idx_execution_runs_chat ON execution_runs(conversation_id,started_at)",
		"CREATE TABLE IF NOT EXISTS usage_events (id INTEGER PRIMARY KEY AUTOINCREMENT, conversation_id TEXT NOT NULL, provider TEXT NOT NULL, model TEXT NOT NULL, prompt_tokens INTEGER NOT NULL, completion_tokens INTEGER NOT NULL, estimated INTEGER NOT NULL, created_at TEXT NOT NULL, FOREIGN KEY(conversation_id) REFERENCES conversations(id) ON DELETE CASCADE)",
		"CREATE INDEX IF NOT EXISTS idx_usage_events_time ON usage_events(created_at,provider)",
		"CREATE TABLE IF NOT EXISTS app_preferences (key TEXT PRIMARY KEY, value TEXT NOT NULL)",
	}
	for _, statement := range statements {
		if _, err := s.db.Exec(statement); err != nil {
			return fmt.Errorf("创建数据库结构: %w", err)
		}
	}
	// 2 维哈希表
	columns := map[string]map[string]string{
		"conversations": {
			"persona": "TEXT NOT NULL DEFAULT ''", "title_locked": "INTEGER NOT NULL DEFAULT 0",
			"assistant_name": "TEXT NOT NULL DEFAULT '助手'",
			"input_format":   "TEXT NOT NULL DEFAULT 'markdown'", "output_format": "TEXT NOT NULL DEFAULT 'markdown'",
			"isolated_memory_enabled": "INTEGER NOT NULL DEFAULT 1", "shared_memory_enabled": "INTEGER NOT NULL DEFAULT 0",
		},
		"messages": {
			"reasoning": "TEXT NOT NULL DEFAULT ''", "provider": "TEXT NOT NULL DEFAULT ''",
			"model": "TEXT NOT NULL DEFAULT ''", "failed": "INTEGER NOT NULL DEFAULT 0",
			"failure_reason": "TEXT NOT NULL DEFAULT ''", "input_format": "TEXT NOT NULL DEFAULT 'markdown'",
			"output_format": "TEXT NOT NULL DEFAULT 'markdown'",
		},
	}

	for table, fields := range columns {
		existing, err := s.columns(table)
		if err != nil {
			return err
		}
		for name, definition := range fields {
			if existing[name] {
				continue
			}
			if _, err := s.db.Exec("ALTER TABLE " + table + " ADD COLUMN " + name + " " + definition); err != nil {
				return fmt.Errorf("迁移字段 %s.%s: %w", table, name, err)
			}
		}
	}
	// 运行中的请求无法跨进程恢复网络连接，但已完成步骤仍可供下一轮核对。
	if _, err := s.db.Exec("UPDATE execution_runs SET status='interrupted',error='软件在任务完成前关闭',updated_at=? WHERE status='running'", utcNow()); err != nil {
		return err
	}
	return nil
}

func (s *Store) columns(table string) (map[string]bool, error) {
	rows, err := s.db.Query("PRAGMA table_info(" + table + ")")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := map[string]bool{}
	for rows.Next() {
		var index, notNull, primary int
		var name, kind string
		var defaultValue sql.NullString
		if err := rows.Scan(&index, &name, &kind, &notNull, &defaultValue, &primary); err != nil {
			// 将数据按顺序塞进你给的变量之中
			return nil, err
		}
		result[name] = true
	}
	return result, rows.Err()
}

func utcNow() string { return time.Now().UTC().Format(time.RFC3339Nano) } // 生成时间字符串

type Conversation struct {
	ID                    string    `json:"id"`    // 对话ID
	Title                 string    `json:"title"` //对话标题
	Persona               string    `json:"persona"`
	AssistantName         string    `json:"assistant_name"`          //助手设定名字
	TitleLocked           int       `json:"title_locked"`            //确定标题
	InputFormat           string    `json:"input_format"`            //输入格式
	OutputFormat          string    `json:"output_format"`           //输出格式
	IsolatedMemoryEnabled bool      `json:"isolated_memory_enabled"` // 当前聊天内自动检索旧消息
	SharedMemoryEnabled   bool      `json:"shared_memory_enabled"`   // 当前聊天是否使用通开记忆
	CreatedAt             string    `json:"created_at"`              //对话创建时间
	UpdatedAt             string    `json:"updated_at"`              //对话更新时间
	Messages              []Message `json:"messages"`                //内部文本内容
}

type Message struct {
	ID            int64             `json:"id"`         //id
	Role          string            `json:"role"`       // 发言对象
	Content       string            `json:"content"`    //	文本内容
	ToolSteps     []json.RawMessage `json:"tool_steps"` // 工具文本
	Reasoning     string            `json:"reasoning"`
	Provider      string            `json:"provider"`
	Model         string            `json:"model"` // 使用模型
	Failed        bool              `json:"failed"`
	InputFormat   string            `json:"input_format"`
	OutputFormat  string            `json:"output_format"`
	FailureReason string            `json:"failure_reason"`
	CreatedAt     string            `json:"created_at"`
}

// 这是方法签名，结构是 func (接收者) 方法名(参数) (返回值)。
func (s *Store) listConversations(ctx context.Context) ([]map[string]string, error) {
	rows, err := s.db.QueryContext(ctx, "SELECT id,title,created_at,updated_at FROM conversations ORDER BY updated_at DESC,id")
	// ctx 超时就可以取消哦
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	result := []map[string]string{}
	for rows.Next() { // rows调用一行就前进一行
		var id, title, created, updated string
		if err := rows.Scan(&id, &title, &created, &updated); err != nil { // 一一录入
			return nil, err
		}
		result = append(result, map[string]string{"id": id, "title": title, "created_at": created, "updated_at": updated})
	}
	return result, rows.Err()
}

func (s *Store) getConversation(ctx context.Context, id string) (*Conversation, error) { // 得到对话
	chat := &Conversation{Messages: []Message{}}
	var isolatedMemoryEnabled, sharedMemoryEnabled int
	err := s.db.QueryRowContext(ctx, "SELECT id,title,persona,assistant_name,title_locked,input_format,output_format,isolated_memory_enabled,shared_memory_enabled,created_at,updated_at FROM conversations WHERE id=?", id).
		Scan(&chat.ID, &chat.Title, &chat.Persona, &chat.AssistantName, &chat.TitleLocked, &chat.InputFormat, &chat.OutputFormat, &isolatedMemoryEnabled, &sharedMemoryEnabled, &chat.CreatedAt, &chat.UpdatedAt)
	if err != nil {
		return nil, err
	}
	chat.IsolatedMemoryEnabled = isolatedMemoryEnabled != 0
	chat.SharedMemoryEnabled = sharedMemoryEnabled != 0
	rows, err := s.db.QueryContext(ctx, "SELECT id,role,content,tool_steps_json,reasoning,provider,model,failed,input_format,output_format,failure_reason,created_at FROM messages WHERE conversation_id=? ORDER BY id", id)
	if err != nil {
		return nil, err
	}

	defer rows.Close()
	for rows.Next() {
		var message Message
		var raw string
		var failed int
		if err := rows.Scan(&message.ID, &message.Role, &message.Content, &raw, &message.Reasoning,
			&message.Provider, &message.Model, &failed, &message.InputFormat, &message.OutputFormat,
			&message.FailureReason, &message.CreatedAt); err != nil {
			return nil, err
		}
		message.Failed = failed != 0
		if err := json.Unmarshal([]byte(raw), &message.ToolSteps); err != nil {
			return nil, err
		}
		if message.ToolSteps == nil {
			message.ToolSteps = []json.RawMessage{}
		}
		chat.Messages = append(chat.Messages, message)
	}
	return chat, rows.Err()
}

func (s *Store) createConversation(ctx context.Context, id, title, persona, assistantName string) (*Conversation, error) {
	display, locked := title, 1
	if display == "" {
		display, locked = "新建聊天", 0
	}
	stamp := utcNow() // 现在时间点啊
	_, err := s.db.ExecContext(ctx, "INSERT INTO conversations(id,title,persona,assistant_name,title_locked,created_at,updated_at) VALUES (?,?,?,?,?,?,?)", id, display, persona, assistantName, locked, stamp, stamp)
	if err != nil {
		return nil, err
	}
	return s.getConversation(ctx, id)
}

func (s *Store) updateConversation(ctx context.Context, id, query string, args ...any) error {
	args = append(args, id)
	result, err := s.db.ExecContext(ctx, query, args...)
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

func (s *Store) deleteConversation(ctx context.Context, id string) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, "DELETE FROM messages WHERE conversation_id=?", id); err != nil {
		return err
	}
	result, err := tx.ExecContext(ctx, "DELETE FROM conversations WHERE id=?", id)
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
	return tx.Commit()
}

func (s *Store) listFiles(ctx context.Context, table, id string) ([]map[string]string, error) {
	if table != "attachments" && table != "knowledge_files" {
		return nil, errors.New("无效文件表")
	}
	order := "created_at,id"
	if table == "knowledge_files" {
		order = "created_at DESC,id"
	}
	rows, err := s.db.QueryContext(ctx, "SELECT id,filename,kind,created_at FROM "+table+" WHERE conversation_id=? ORDER BY "+order, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	files := []map[string]string{}
	for rows.Next() {
		var fileID, filename, kind, created string
		if err := rows.Scan(&fileID, &filename, &kind, &created); err != nil {
			return nil, err
		}
		files = append(files, map[string]string{"id": fileID, "filename": filename, "kind": kind, "created_at": created})
	}
	return files, rows.Err()
}

func normalizeTitle(input string, max int) string {
	title := strings.Join(strings.Fields(input), " ")
	runes := []rune(title)
	if len(runes) > max {
		title = string(runes[:max])
	}
	return title
}
