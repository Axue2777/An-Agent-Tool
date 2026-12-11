package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
)

func directClient(timeout time.Duration) *http.Client {
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	return &http.Client{Transport: transport, Timeout: timeout, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
}
func postZhipu(ctx context.Context, key, endpoint string, payload any, timeout time.Duration) ([]byte, int, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, 0, err
	}
	request, err := http.NewRequestWithContext(ctx, "POST", endpoint, bytes.NewReader(raw))
	if err != nil {
		return nil, 0, err
	}
	request.Header.Set("Authorization", "Bearer "+key)
	request.Header.Set("Content-Type", "application/json")
	resp, err := directClient(timeout).Do(request)
	if err != nil {
		return nil, 0, err
	}
	defer resp.Body.Close()
	content, err := io.ReadAll(io.LimitReader(resp.Body, 2*1024*1024+1))
	if err != nil || len(content) > 2*1024*1024 {
		return nil, resp.StatusCode, errors.New("响应过大")
	}
	return content, resp.StatusCode, nil
}
func zhipuImageURL(raw string) bool {
	address, err := url.Parse(raw)
	if err != nil || address.Scheme != "https" || address.User != nil || address.Hostname() == "" {
		return false
	}
	host := strings.ToLower(address.Hostname())
	return strings.HasSuffix(host, ".bigmodel.cn") || strings.HasSuffix(host, ".chatglm.cn")
}
func (s *Server) generateImage(ctx context.Context, chatID, prompt, key string) map[string]any {
	if key == "" {
		return toolError("请先配置智谱标准 API 密钥")
	}
	if strings.TrimSpace(prompt) == "" || len([]rune(prompt)) > 1000 {
		return toolError("生图描述不能为空且不能超过 1000 字")
	}
	raw, status, err := postZhipu(ctx, key, "https://open.bigmodel.cn/api/paas/v4/images/generations", map[string]any{
		"model": "glm-image", "prompt": prompt, "size": "1280x1280",
	}, 120*time.Second)
	if err != nil {
		return toolError("智谱生图连接失败或超时")
	}
	if status != 200 {
		return toolError(fmt.Sprintf("智谱生图 HTTP %d：请检查额度、模型权限或服务状态", status))
	}
	var payload struct {
		Data []struct {
			URL string `json:"url"`
		} `json:"data"`
	}
	if json.Unmarshal(raw, &payload) != nil || len(payload.Data) == 0 || !zhipuImageURL(payload.Data[0].URL) {
		return toolError("智谱返回了不支持的图片地址，未保存")
	}
	request, err := http.NewRequestWithContext(ctx, "GET", payload.Data[0].URL, nil)
	if err != nil {
		return toolError("图片下载地址无效")
	}
	resp, err := directClient(120 * time.Second).Do(request)
	if err != nil {
		return toolError("图片下载失败")
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return toolError("图片下载失败")
	}
	content, err := io.ReadAll(io.LimitReader(resp.Body, 15*1024*1024+1))
	if err != nil || len(content) > 15*1024*1024 {
		return toolError("图片超过 15 MB，未保存")
	}
	_, format, err := image.DecodeConfig(bytes.NewReader(content))
	if err != nil || format != "png" && format != "jpeg" {
		return toolError("智谱返回的文件不是有效的 PNG/JPEG")
	}
	suffix := ".png"
	if format == "jpeg" {
		suffix = ".jpg"
	}
	id, err := newUUID()
	if err != nil {
		return toolError("图片编号生成失败")
	}
	folder, err := s.artifactFolder(chatID)
	if err != nil {
		return toolError("图片保存目录失败")
	}
	if err := os.WriteFile(filepath.Join(folder, id+suffix), content, 0600); err != nil {
		return toolError("图片保存失败")
	}
	return map[string]any{"image_url": "/chat/files/" + chatID + "/" + id, "provider": "zhipu", "model": "glm-image", "filename": "generated" + suffix}
}
func (s *Server) analyzeImage(w http.ResponseWriter, r *http.Request) {
	if !localSettingsRequest(r) {
		sendError(w, 403, "拒绝跨来源识图请求")
		return
	}
	chatID := chi.URLParam(r, "conversation_id")
	if !uuidPattern.MatchString(chatID) {
		sendError(w, 422, "聊天编号无效")
		return
	}
	if _, err := s.store.getConversation(r.Context(), chatID); err != nil {
		sendError(w, 404, "聊天不存在")
		return
	}
	var input struct {
		FileID   string `json:"file_id"`
		Question string `json:"question"`
	}
	if decodeJSON(r, &input) != nil || !uuidPattern.MatchString(input.FileID) {
		sendError(w, 422, "识图参数无效")
		return
	}
	if input.Question == "" {
		input.Question = "请描述这张图片的内容。"
	}
	if strings.TrimSpace(input.Question) == "" || len([]rune(input.Question)) > 2000 {
		sendError(w, 422, "识图问题无效")
		return
	}
	var filename, kind string
	err := s.store.db.QueryRowContext(r.Context(), "SELECT filename,kind FROM attachments WHERE id=? AND conversation_id=?", input.FileID, chatID).Scan(&filename, &kind)
	if err != nil || kind != "image" {
		sendError(w, 404, "当前聊天没有这张图片")
		return
	}
	config, err := s.settings.load()
	if err != nil {
		sendError(w, 503, "无法读取 API 设置")
		return
	}
	provider := config.capabilityProvider("vision")
	if provider == "" {
		sendError(w, 422, "当前服务没有已接入的识图能力；请配置密钥或开启跨服务商辅助")
		return
	}
	model, endpoint, key := "glm-5.3-flash", "https://open.bigmodel.cn/api/paas/v4/chat/completions", config.Keys["zhipu_key"]
	if provider == "deepseek" {
		model, endpoint = "deepseek-flash", "https://api.deepseek.com/chat/completions"
		key = config.Keys["deepseek_key"]
	} else if provider != "zhipu" {
		model, endpoint, key = config.modelName(), strings.TrimRight(config.chatURL(), "/")+"/chat/completions", config.chatKey()
	}
	if key == "" {
		sendError(w, 422, "请先配置识图服务的 API 密钥")
		return
	}
	folder := filepath.Join(s.dataRoot, "records", chatID, "attachments")
	var content []byte
	mime := "image/png"
	for _, suffix := range []string{".png", ".jpg", ".jpeg"} {
		content, err = os.ReadFile(filepath.Join(folder, input.FileID+suffix))
		if err == nil {
			if suffix != ".png" {
				mime = "image/jpeg"
			}
			break
		}
	}
	if err != nil {
		sendError(w, 404, "图片文件不存在")
		return
	}
	dataURL := "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(content)
	payload := map[string]any{"model": model, "messages": []any{map[string]any{
		"role": "user", "content": []any{map[string]any{"type": "text", "text": input.Question},
			map[string]any{"type": "image_url", "image_url": map[string]any{"url": dataURL}}},
	}}}
	raw, status, err := postZhipu(r.Context(), key, endpoint, payload, 90*time.Second)
	// 当前模型明确拒绝图片输入时，才按用户已开启的跨商设置重试智谱；鉴权、额度和繁忙错误不自动转发。
	if err == nil && (status == 400 || status == 422) && provider != "zhipu" && config.FallbackEnabled && config.Keys["zhipu_key"] != "" {
		provider, model, endpoint, key = "zhipu", "glm-5.3-flash", "https://open.bigmodel.cn/api/paas/v4/chat/completions", config.Keys["zhipu_key"]
		payload["model"] = model
		raw, status, err = postZhipu(r.Context(), key, endpoint, payload, 90*time.Second)
	}
	if err != nil || status != 200 {
		sendError(w, 502, provider+" 识图失败，请检查密钥、模型和服务状态")
		return
	}
	var answer struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if json.Unmarshal(raw, &answer) != nil || len(answer.Choices) == 0 || strings.TrimSpace(answer.Choices[0].Message.Content) == "" {
		sendError(w, 502, provider+" 识图没有返回内容")
		return
	}
	text := "识图：" + filename + "（" + input.FileID + "）" + string([]byte{10}) + input.Question
	if _, err := s.store.saveUserTurn(r.Context(), chatID, text, "markdown"); err != nil {
		sendError(w, 500, "保存识图问题失败")
		return
	}
	if err := s.store.saveAssistantTurn(r.Context(), chatID, answer.Choices[0].Message.Content, "", provider, model, "markdown"); err != nil {
		sendError(w, 500, "保存识图结果失败")
		return
	}
	_ = s.appendRecord(chatID, "用户", text)
	_ = s.appendRecord(chatID, "API 使用说明", "识图："+provider+" / "+model)
	_ = s.appendRecord(chatID, "助手", answer.Choices[0].Message.Content)
	sendJSON(w, 200, map[string]any{"reply": answer.Choices[0].Message.Content, "provider": provider, "model": model})
}
