package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/jpeg"
	"image/png"
	_ "image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/klippa-app/go-pdfium/requests"
	"github.com/klippa-app/go-pdfium/webassembly"
	pdf "github.com/ledongthuc/pdf"
	"github.com/xuri/excelize/v2"
)

var documentSuffixes = map[string]bool{
	".txt": true, ".md": true, ".csv": true, ".json": true, ".py": true, ".js": true,
	".ts": true, ".vue": true, ".html": true, ".css": true, ".xml": true,
	".yaml": true, ".yml": true, ".sql": true, ".pdf": true, ".docx": true,
	".xlsx": true, ".pptx": true, ".png": true, ".jpg": true, ".jpeg": true,
}

func officeArchive(content []byte) (*zip.Reader, error) {
	archive, err := zip.NewReader(bytes.NewReader(content), int64(len(content)))
	if err != nil {
		return nil, err
	}
	if len(archive.File) > 2000 {
		return nil, errors.New("Office 文件包含过多条目")
	}
	var total uint64
	for _, file := range archive.File {
		total += file.UncompressedSize64
		if total > 100*1024*1024 {
			return nil, errors.New("Office 文件展开后过大")
		}
	}
	return archive, nil
}
func archiveEntry(archive *zip.Reader, name string) ([]byte, error) {
	for _, file := range archive.File {
		if file.Name != name {
			continue
		}
		reader, err := file.Open()
		if err != nil {
			return nil, err
		}
		defer reader.Close()
		return io.ReadAll(io.LimitReader(reader, 20*1024*1024+1))
	}
	return nil, errors.New("Office 文件缺少正文")
}
func xmlText(content []byte, textTag, paragraphTag string) (string, error) {
	decoder := xml.NewDecoder(bytes.NewReader(content))
	var out strings.Builder
	insideText := false
	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", err
		}
		switch item := token.(type) {
		case xml.StartElement:
			if item.Name.Local == textTag {
				insideText = true
			}
		case xml.EndElement:
			if item.Name.Local == textTag {
				insideText = false
			}
			if item.Name.Local == paragraphTag {
				out.WriteByte(10)
			}
		case xml.CharData:
			if insideText {
				out.Write([]byte(item))
			}
		}
		if out.Len() > 2*1024*1024 {
			return "", errors.New("Office 提取文字过多")
		}
	}
	return strings.TrimSpace(out.String()), nil
}
func parseDocument(content []byte, suffix string) (string, error) {
	if !documentSuffixes[suffix] {
		return "", errors.New("不支持的文件格式")
	}
	if textExtensions[suffix] {
		content = bytes.TrimPrefix(content, []byte{0xef, 0xbb, 0xbf})
		if !utf8.Valid(content) {
			return "", errors.New("文本文件必须使用 UTF-8 编码")
		}
		return string(content), nil
	}
	if suffix == ".png" || suffix == ".jpg" || suffix == ".jpeg" {
		return imageOCR(content, suffix)
	}
	if suffix == ".pdf" {
		reader, err := pdf.NewReader(bytes.NewReader(content), int64(len(content)))
		if err != nil {
			return "", errors.New("PDF 无法读取或已加密")
		}
		if reader.NumPage() > 100 {
			return "", errors.New("最多支持 100 页 PDF")
		}
		parts := make([]string, reader.NumPage())
		empty := []int{}
		for page := 1; page <= reader.NumPage(); page++ {
			text, err := reader.Page(page).GetPlainText(nil)
			if err != nil {
				return "", fmt.Errorf("第 %d 页解析失败", page)
			}
			if strings.TrimSpace(text) == "" {
				empty = append(empty, page)
				continue
			}
			parts[page-1] = fmt.Sprintf("## 第 %d 页", page) + string([]byte{10, 10}) + text
		}
		if len(empty) > 0 {
			recognized, err := ocrPDFPages(content, empty)
			if err != nil {
				return "", err
			}
			for _, page := range empty {
				text := strings.TrimSpace(recognized[page])
				if text == "" {
					return "", fmt.Errorf("第 %d 页未识别到文字，可能为空白页或图片不清晰", page)
				}
				parts[page-1] = fmt.Sprintf("## 第 %d 页", page) + string([]byte{10, 10}) + "[本页文字由 OCR 识别，可能存在错字]" + string([]byte{10}) + text
			}
		}
		return strings.Join(parts, string([]byte{10, 10})), nil
	}
	archive, err := officeArchive(content)
	if err != nil {
		return "", err
	}
	if suffix == ".docx" {
		data, err := archiveEntry(archive, "word/document.xml")
		if err != nil {
			return "", err
		}
		return xmlText(data, "t", "p")
	}
	if suffix == ".pptx" {
		slides := map[int]string{}
		for _, file := range archive.File {
			name := file.Name
			if !strings.HasPrefix(name, "ppt/slides/slide") || !strings.HasSuffix(name, ".xml") {
				continue
			}
			number, err := strconv.Atoi(strings.TrimSuffix(strings.TrimPrefix(name, "ppt/slides/slide"), ".xml"))
			if err != nil {
				continue
			}
			data, err := archiveEntry(archive, name)
			if err != nil {
				return "", err
			}
			text, err := xmlText(data, "t", "p")
			if err != nil {
				return "", err
			}
			slides[number] = text
		}
		if len(slides) > 100 {
			return "", errors.New("PPT 最多读取 100 页")
		}
		numbers := make([]int, 0, len(slides))
		for number := range slides {
			numbers = append(numbers, number)
		}
		sort.Ints(numbers)
		parts := []string{}
		for _, number := range numbers {
			parts = append(parts, fmt.Sprintf("## 第 %d 页", number)+string([]byte{10})+slides[number])
		}
		return strings.Join(parts, string([]byte{10, 10})), nil
	}
	book, err := excelize.OpenReader(bytes.NewReader(content))
	if err != nil {
		return "", errors.New("Excel 文件无法读取")
	}
	defer book.Close()
	sheets := book.GetSheetList()
	if len(sheets) > 20 {
		return "", errors.New("Excel 最多读取 20 个工作表")
	}
	parts := []string{}
	for _, name := range sheets {
		rows, err := book.GetRows(name)
		if err != nil {
			return "", err
		}
		if len(rows) > 5000 {
			return "", errors.New("Excel 每张表最多读取 5000 行")
		}
		lines := []string{}
		for _, row := range rows {
			if len(row) > 30 {
				row = row[:30]
			}
			lines = append(lines, strings.Join(row, string([]byte{9})))
		}
		parts = append(parts, "## 工作表："+name+string([]byte{10})+strings.Join(lines, string([]byte{10})))
	}
	return strings.Join(parts, string([]byte{10, 10})), nil
}

// 只渲染没有文本层的 PDF 页面；PDFium 在隔离的 WebAssembly 实例中运行。
func ocrPDFPages(content []byte, pages []int) (map[int]string, error) {
	pool, err := webassembly.Init(webassembly.Config{MaxTotal: 1})
	if err != nil {
		return nil, errors.New("扫描 PDF 渲染器启动失败")
	}
	defer pool.Close()
	instance, err := pool.GetInstance(60 * time.Second)
	if err != nil {
		return nil, errors.New("扫描 PDF 渲染器超时")
	}
	defer instance.Close()
	document, err := instance.OpenDocument(&requests.OpenDocument{File: &content})
	if err != nil {
		return nil, errors.New("扫描 PDF 无法打开")
	}
	defer instance.FPDF_CloseDocument(&requests.FPDF_CloseDocument{Document: document.Document})
	result := map[int]string{}
	for _, page := range pages {
		rendered, err := instance.RenderPageInDPI(&requests.RenderPageInDPI{
			DPI: 150, Page: requests.Page{ByIndex: &requests.PageByIndex{Document: document.Document, Index: page - 1}},
		})
		if err != nil {
			return nil, fmt.Errorf("第 %d 页无法渲染", page)
		}
		var imageBytes bytes.Buffer
		encodeErr := png.Encode(&imageBytes, rendered.Result.RenderedImage)
		rendered.Cleanup()
		if encodeErr != nil {
			return nil, fmt.Errorf("第 %d 页图片编码失败", page)
		}
		text, err := imageOCR(imageBytes.Bytes(), ".png")
		if err != nil {
			return nil, fmt.Errorf("第 %d 页 OCR 失败：%w", page, err)
		}
		result[page] = text
	}
	return result, nil
}
func imageOCR(content []byte, suffix string) (string, error) {
	decoded, format, err := image.DecodeConfig(bytes.NewReader(content))
	if err != nil {
		return "", errors.New("无效图片")
	}
	expected := "jpeg"
	if suffix == ".png" {
		expected = "png"
	}
	if format != expected {
		return "", errors.New("图片格式与扩展名不匹配")
	}
	if int64(decoded.Width)*int64(decoded.Height) > 40_000_000 {
		return "", errors.New("图片像素过大")
	}
	executable, err := exec.LookPath("tesseract")
	if err != nil {
		executable = filepath.Join(os.Getenv("ProgramFiles"), "Tesseract-OCR", "tesseract.exe")
		if _, statErr := os.Stat(executable); statErr != nil {
			return "", errors.New("本机未安装 Tesseract OCR")
		}
	}
	temp, err := os.CreateTemp("", "agent-ocr-*"+suffix)
	if err != nil {
		return "", err
	}
	path := temp.Name()
	defer os.Remove(path)
	if _, err := temp.Write(content); err != nil {
		temp.Close()
		return "", err
	}
	if err := temp.Close(); err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, executable, path, "stdout", "-l", "chi_sim+eng").Output()
	if err != nil {
		return "", errors.New("图片 OCR 未能识别")
	}
	return strings.TrimSpace(string(output)), nil
}
