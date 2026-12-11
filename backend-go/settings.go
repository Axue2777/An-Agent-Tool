package main

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"strings"
	"sync"
	"unicode"
)

type credentialVault interface {
	Read(user string) (string, error)
	Write(user, value string) error
	Delete(user string) error
}

var (
	providers = map[string]string{
		"deepseek": "https://api.deepseek.com",
		"zhipu":    "https://open.bigmodel.cn/api/paas/v4/",
		"qwen":     "https://dashscope.aliyuncs.com/compatible-mode/v1",
		"openai":   "https://api.openai.com/v1",
		"gemini":   "https://generativelanguage.googleapis.com/v1beta/openai/",
		"custom":   "",
	}
	modelPattern = regexp.MustCompile(`^[A-Za-z0-9_.:-]+$`)
	modelFields  = []string{"deepseek_model", "zhipu_model", "qwen_model", "openai_model", "gemini_model", "custom_model"}
	keyFields    = []string{"deepseek_key", "zhipu_key", "qwen_key", "openai_key", "gemini_key", "custom_key", "search_key"}
)

type Settings struct {
	Revision        string            `json:"revision"`
	Provider        string            `json:"provider"`
	DeepSeekModel   string            `json:"deepseek_model"`
	ZhipuModel      string            `json:"zhipu_model"`
	QwenModel       string            `json:"qwen_model"`
	OpenAIModel     string            `json:"openai_model"`
	GeminiModel     string            `json:"gemini_model"`
	CustomModel     string            `json:"custom_model"`
	QwenBaseURL     string            `json:"qwen_base_url"`
	CustomBaseURL   string            `json:"custom_base_url"`
	SearchEnabled   bool              `json:"search_enabled"`
	FallbackEnabled bool              `json:"fallback_enabled"`
	ShareChatKey    bool              `json:"share_chat_key"`
	Keys            map[string]string `json:"-"`
}

func defaultSettings() Settings {
	return Settings{
		Revision: "initial", Provider: "deepseek", DeepSeekModel: "deepseek-flash",
		ZhipuModel: "glm-4.7-flash", QwenModel: "qwen-plus", OpenAIModel: "gpt-5-mini",
		GeminiModel: "gemini-3.8-flash", CustomModel: "custom-model",
		QwenBaseURL: providers["qwen"], Keys: map[string]string{},
	}
}
func (s Settings) modelName() string {
	switch s.Provider {
	case "deepseek":
		return s.DeepSeekModel
	case "zhipu":
		return s.ZhipuModel
	case "qwen":
		return s.QwenModel
	case "openai":
		return s.OpenAIModel
	case "gemini":
		return s.GeminiModel
	default:
		return s.CustomModel
	}
}
func (s Settings) chatKey() string { return s.Keys[s.Provider+"_key"] }

// 先选当前服务商已接入的能力；跨服务商调用必须由用户主动开启。
func (s Settings) capabilityProvider(capability string) string {
	switch capability {
	case "search":
		if s.Provider == "deepseek" && s.Keys["deepseek_key"] != "" {
			return "deepseek"
		}
		if s.Provider == "zhipu" && s.Keys["zhipu_key"] != "" {
			return "zhipu"
		}
	case "vision":
		if s.Provider != "custom" && s.chatKey() != "" {
			return s.Provider
		}
	case "image":
		if s.Provider == "zhipu" && s.Keys["zhipu_key"] != "" {
			return "zhipu"
		}
	}
	if s.FallbackEnabled && s.Keys["zhipu_key"] != "" {
		return "zhipu"
	}
	return ""
}

func (s Settings) searchKey() string {
	if s.capabilityProvider("search") == "deepseek" {
		return s.Keys["deepseek_key"]
	}
	if s.capabilityProvider("search") == "zhipu" {
		return s.Keys["zhipu_key"]
	}
	return ""
}
func (s Settings) chatURL() string {
	if s.Provider == "qwen" {
		return s.QwenBaseURL
	}
	if s.Provider == "custom" {
		return s.CustomBaseURL
	}
	return providers[s.Provider]
}
func (s Settings) public() map[string]any {
	data := map[string]any{}
	raw, _ := json.Marshal(s)
	_ = json.Unmarshal(raw, &data)
	data["chat_configured"] = s.chatKey() != ""
	data["search_configured"] = s.searchKey() != ""
	data["search_provider"] = s.capabilityProvider("search")
	data["vision_provider"] = s.capabilityProvider("vision")
	data["image_provider"] = s.capabilityProvider("image")
	data["share_chat_key"] = s.Provider == "zhipu"
	for _, name := range keyFields {
		data["has_"+name] = s.Keys[name] != ""
	}
	return data
}

type settingsService struct {
	mu    sync.Mutex
	vault credentialVault
}

func (service *settingsService) load() (Settings, error) {
	config := defaultSettings()
	raw, err := service.vault.Read("settings")
	if err != nil {
		return config, err
	}
	if raw != "" {
		if err := json.Unmarshal([]byte(raw), &config); err != nil {
			return config, err
		}
	} else {
		config.Keys["deepseek_key"] = strings.TrimSpace(os.Getenv("DEEPSEEK_API_KEY"))
		config.Keys["zhipu_key"] = strings.TrimSpace(os.Getenv("ZHIPU_API_KEY"))
		config.Keys["qwen_key"] = strings.TrimSpace(os.Getenv("DASHSCOPE_API_KEY"))
		config.Keys["openai_key"] = strings.TrimSpace(os.Getenv("OPENAI_API_KEY"))
		config.Keys["gemini_key"] = strings.TrimSpace(os.Getenv("GEMINI_API_KEY"))
		config.SearchEnabled = config.searchKey() != ""
	}
	if config.Keys == nil {
		config.Keys = map[string]string{}
	}
	if raw != "" {
		for _, name := range keyFields {
			config.Keys[name], err = service.vault.Read(name)
			if err != nil {
				return config, err
			}
		}
	}
	return config, nil
}
func isValidAPIURL(raw string, qwen bool) bool {
	if raw == "" || len(raw) > 2048 || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return false
	}
	host := strings.ToLower(u.Hostname())
	if qwen {
		return host == "dashscope.aliyuncs.com" || host == "dashscope-intl.aliyuncs.com" ||
			host == "dashscope-us.aliyuncs.com" || strings.HasSuffix(host, ".dashscope.aliyuncs.com") ||
			strings.HasSuffix(host, ".maas.aliyuncs.com")
	}
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return false
	}
	if ip := net.ParseIP(host); ip != nil {
		return ip.IsGlobalUnicast() && !ip.IsPrivate() && !ip.IsLoopback()
	}
	return true
}
func validateSettings(c Settings) bool {
	if _, ok := providers[c.Provider]; !ok {
		return false
	}
	for _, name := range []string{c.DeepSeekModel, c.ZhipuModel, c.QwenModel, c.OpenAIModel, c.GeminiModel, c.CustomModel} {
		if len(name) < 1 || len(name) > 80 || !modelPattern.MatchString(name) {
			return false
		}
	}
	if !isValidAPIURL(c.QwenBaseURL, true) || len(c.QwenBaseURL) > 512 || len(c.CustomBaseURL) > 512 {
		return false
	}
	if c.CustomBaseURL != "" && !isValidAPIURL(c.CustomBaseURL, false) {
		return false
	}
	if c.Provider == "custom" && c.CustomBaseURL == "" {
		return false
	}
	return true
}
func (service *settingsService) save(payload map[string]json.RawMessage) (Settings, int, error) {
	service.mu.Lock()
	defer service.mu.Unlock()
	current, err := service.load()
	if err != nil {
		return current, 503, err
	}
	allowed := map[string]bool{"revision": true, "provider": true, "qwen_base_url": true, "custom_base_url": true, "search_enabled": true, "fallback_enabled": true, "share_chat_key": true}
	for _, name := range modelFields {
		allowed[name] = true
	}
	for _, name := range keyFields {
		allowed[name] = true
	}
	for name := range payload {
		if !allowed[name] {
			return current, 422, errors.New("未知设置字段")
		}
	}
	revision, ok := payload["revision"]
	if !ok {
		return current, 422, errors.New("缺少版本号")
	}
	var requestedRevision string
	if json.Unmarshal(revision, &requestedRevision) != nil {
		return current, 422, errors.New("版本号无效")
	}
	if requestedRevision != current.Revision {
		return current, 409, errors.New("设置已被其他窗口修改，请关闭后重新打开设置。")
	}
	// 只覆盖本次提供的字段；空密钥明确删除，null 则保留原值。
	next := current
	raw, _ := json.Marshal(current)
	data := map[string]json.RawMessage{}
	_ = json.Unmarshal(raw, &data)
	for name, value := range payload {
		if strings.HasSuffix(name, "_key") {
			continue
		}
		data[name] = value
	}
	raw, err = json.Marshal(data)
	if err != nil || json.Unmarshal(raw, &next) != nil {
		return current, 422, errors.New("设置字段不正确")
	}
	next.Keys = map[string]string{}
	for _, name := range keyFields {
		next.Keys[name] = current.Keys[name]
		if value, ok := payload[name]; ok && string(value) != "null" {
			var key string
			if json.Unmarshal(value, &key) != nil {
				return current, 422, errors.New("密钥字段不正确")
			}
			if len(key) > 256 || strings.TrimSpace(key) != key {
				return current, 422, errors.New("密钥格式不正确")
			}
			for _, ch := range key {
				if ch < 33 || ch > 126 {
					return current, 422, errors.New("密钥格式不正确")
				}
			}
			next.Keys[name] = key
		}
	}
	if !validateSettings(next) {
		return current, 422, errors.New("模型编号或接口地址无效")
	}
	next.ShareChatKey = next.Provider == "zhipu"
	id, err := newUUID()
	if err != nil {
		return current, 500, err
	}
	next.Revision = strings.ReplaceAll(id, "-", "")
	storedMetadata, err := service.vault.Read("settings")
	if err != nil {
		return current, 503, err
	}
	metadata, err := json.Marshal(next)
	if err != nil || len(metadata) > 2400 {
		return current, 422, errors.New("设置内容过长")
	}
	// 与 Python 版一样，密钥分条保存；最后写 metadata 表示本轮保存完成。
	for _, name := range keyFields {
		if storedMetadata != "" && next.Keys[name] == current.Keys[name] {
			continue
		}
		if next.Keys[name] == "" {
			err = service.vault.Delete(name)
		} else {
			err = service.vault.Write(name, next.Keys[name])
		}
		if err != nil {
			return current, 503, err
		}
	}
	if err := service.vault.Write("settings", string(metadata)); err != nil {
		return current, 503, err
	}
	return next, 200, nil
}
func localSettingsRequest(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	if host != "127.0.0.1" && host != "localhost" {
		return false
	}
	origin := r.Header.Get("Origin")
	if origin == "" {
		return true
	}
	parsed, err := url.Parse(origin)
	if err != nil || parsed.Scheme != "http" || parsed.Host == "" || parsed.Path != "" ||
		parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
		return false
	}
	return parsed.Host == r.Host || origin == os.Getenv("AGENT_SETTINGS_ORIGIN")
}
func (s *Server) readSettings(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源设置请求。")
		return
	}
	settings, err := s.settings.load()
	if err != nil {
		sendError(w, 503, "无法读取 Windows 凭据，请检查当前用户环境。")
		return
	}
	sendJSON(w, 200, settings.public())
}
func (s *Server) writeSettings(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源设置请求。")
		return
	}
	if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
		sendError(w, 415, "请使用 JSON 请求。")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8193))
	if err != nil {
		sendError(w, 422, "配置请求无法读取")
		return
	}
	if len(raw) > 8192 {
		sendError(w, 413, "配置请求过大。")
		return
	}
	var payload map[string]json.RawMessage
	if json.Unmarshal(raw, &payload) != nil || payload == nil {
		sendError(w, 422, "配置请求不是有效 JSON。")
		return
	}
	updated, status, err := s.settings.save(payload)
	if err != nil {
		if status == 503 {
			sendError(w, status, "保存 Windows 凭据失败；设置没有确认保存。")
		} else {
			sendError(w, status, err.Error())
		}
		return
	}
	sendJSON(w, 200, updated.public())
}

func (s *Server) testSettings(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源设置请求。")
		return
	}
	if strings.Split(r.Header.Get("Content-Type"), ";")[0] != "application/json" {
		sendError(w, 415, "请使用 JSON 请求。")
		return
	}
	raw, err := io.ReadAll(io.LimitReader(r.Body, 8193))
	if err != nil || len(raw) > 8192 {
		sendError(w, 413, "配置请求过大。")
		return
	}
	var input struct {
		Kind string `json:"kind"`
	}
	if json.Unmarshal(raw, &input) != nil || (input.Kind != "chat" && input.Kind != "search") {
		sendError(w, 422, "测试类型必须为 chat 或 search。")
		return
	}
	config, err := s.settings.load()
	if err != nil {
		sendError(w, 503, "无法读取 Windows 凭据")
		return
	}
	if input.Kind == "search" {
		if !config.SearchEnabled || config.searchKey() == "" {
			sendError(w, 422, "请开启搜索并配置当前搜索服务的密钥。")
			return
		}
		result := searchForProvider(r.Context(), "Vue 官方文档", config)
		if failedToolResult(result) {
			detail, _ := result["error"].(string)
			sendError(w, 502, detail)
			return
		}
		sendJSON(w, 200, map[string]any{"ok": true, "message": "接口调用成功；不代表工具调用、余额或所有模型均可用。"})
		return
	}
	if config.chatKey() == "" {
		sendError(w, 422, "请先配置当前聊天服务的密钥。")
		return
	}
	result, err := s.model.Stream(r.Context(), config, []ChatTurn{{Role: "user", Content: "Reply OK."}}, false, func(map[string]any) error { return nil })
	if err != nil {
		status := 502
		var provider providerError
		if errors.As(err, &provider) && provider.Status == 429 {
			status = 429
		}
		sendError(w, status, modelError(err, config))
		return
	}
	if result.Reply == "" {
		sendError(w, 502, "模型接口没有返回预期结果。")
		return
	}
	sendJSON(w, 200, map[string]any{"ok": true, "message": "接口调用成功；不代表工具调用、余额或所有模型均可用。"})
}
