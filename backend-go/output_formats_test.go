package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/signintech/gopdf"
)

func generatedPath(t *testing.T, s *Server, chat string, result map[string]any, ext string) string {
	t.Helper()
	if message, failed := result["error"]; failed {
		t.Fatalf("生成失败：%v", message)
	}
	address, ok := result["download_url"].(string)
	if !ok {
		t.Fatalf("没有下载地址：%v", result)
	}
	id := filepath.Base(address)
	if !uuidPattern.MatchString(id) {
		t.Fatalf("下载编号无效：%s", id)
	}
	path := s.artifactPath(chat, id, ext)
	if _, err := os.Stat(path); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestScannedPDFUsesRenderedPage(t *testing.T) {
	if _, err := os.Stat(filepath.Join(os.Getenv("ProgramFiles"), "Tesseract-OCR", "tesseract.exe")); err != nil {
		t.Skip("本机没有 OCR 引擎")
	}
	var document gopdf.GoPdf
	document.Start(gopdf.Config{PageSize: *gopdf.PageSizeA4})
	document.AddPage()
	_, err := parseDocument(document.GetBytesPdf(), ".pdf")
	if err == nil || !strings.Contains(err.Error(), "未识别到文字") {
		t.Fatalf("扫描页没有执行渲染与 OCR：%v", err)
	}
}

func TestGeneratedDocumentsCanBeReadBack(t *testing.T) {
	s, closeStore := testServer(t)
	defer closeStore()
	chat, _ := newUUID()
	sections := []Section{{Heading: "正文", Paragraphs: []string{"迁移到 Go 后仍能读取文件"}}}
	for _, item := range []struct {
		ext    string
		result map[string]any
		want   string
	}{
		{".docx", s.saveDocument(chat, "测试报告", sections), "迁移到 Go"},
		{".xlsx", s.saveSpreadsheet(chat, []SheetSpec{{Name: "清单", Rows: [][]any{{"项目", "数量"}, {"键盘", 12}}}}), "键盘"},
		{".pptx", s.savePresentation(chat, "测试演示", []SlideSpec{{Title: "第一页", Bullets: []string{"测试要点"}}}), "测试要点"},
	} {
		path := generatedPath(t, s, chat, item.result, item.ext)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		text, err := parseDocument(raw, item.ext)
		if err != nil || !strings.Contains(text, item.want) {
			t.Fatalf("%s 回读失败：%v，%q", item.ext, err, text)
		}
	}
	if os.Getenv("WINDIR") != "" {
		path := generatedPath(t, s, chat, s.savePDF(chat, "测试 PDF", sections), ".pdf")
		raw, err := os.ReadFile(path)
		if err != nil || len(raw) < 100 || string(raw[:4]) != "%PDF" {
			t.Fatalf("PDF 文件无效：%v", err)
		}
	}
}
