package main

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/F31/go-pptx/v2/pptx"
	"github.com/signintech/gopdf"
	"github.com/xuri/excelize/v2"
)

type Section struct {
	Heading    string   `json:"heading"`
	Paragraphs []string `json:"paragraphs"`
}
type SlideSpec struct {
	Title   string   `json:"title"`
	Bullets []string `json:"bullets"`
}
type SheetSpec struct {
	Name string  `json:"name"`
	Rows [][]any `json:"rows"`
}

func validSections(title string, sections []Section) error {
	if strings.TrimSpace(title) == "" || len([]rune(title)) > 150 {
		return errors.New("标题不能为空且不能超过 150 字")
	}
	if len(sections) < 1 || len(sections) > 30 {
		return errors.New("需要 1 至 30 个章节")
	}
	for _, section := range sections {
		if len([]rune(section.Heading)) > 150 || len(section.Paragraphs) > 30 {
			return errors.New("章节标题或段落数量超限")
		}
		for _, text := range section.Paragraphs {
			if len([]rune(text)) > 5000 {
				return errors.New("每段不能超过 5000 字")
			}
		}
	}
	return nil
}
func xmlEscape(value string) string {
	var out bytes.Buffer
	_ = xml.EscapeText(&out, []byte(value))
	return out.String()
}
func addZipText(writer *zip.Writer, name, content string) error {
	entry, err := writer.Create(name)
	if err != nil {
		return err
	}
	_, err = entry.Write([]byte(content))
	return err
}
func (s *Server) saveDocument(chatID, title string, sections []Section) map[string]any {
	if err := validSections(title, sections); err != nil {
		return toolError(err.Error())
	}
	var document strings.Builder
	document.WriteString(`<w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body>`)
	paragraph := func(text string) {
		document.WriteString(`<w:p><w:r><w:t xml:space="preserve">`)
		document.WriteString(xmlEscape(text))
		document.WriteString("</w:t></w:r></w:p>")
	}
	paragraph(strings.TrimSpace(title))
	for _, section := range sections {
		if strings.TrimSpace(section.Heading) != "" {
			paragraph(strings.TrimSpace(section.Heading))
		}
		for _, text := range section.Paragraphs {
			paragraph(text)
		}
	}
	document.WriteString("</w:body></w:document>")
	var archive bytes.Buffer
	writer := zip.NewWriter(&archive)
	parts := map[string]string{
		"[Content_Types].xml": `<?xml version="1.0" encoding="UTF-8"?><Types xmlns="http://schemas.openxmlformats.org/package/2006/content-types"><Default Extension="rels" ContentType="application/vnd.openxmlformats-package.relationships+xml"/><Default Extension="xml" ContentType="application/xml"/><Override PartName="/word/document.xml" ContentType="application/vnd.openxmlformats-officedocument.wordprocessingml.document.main+xml"/></Types>`,
		"_rels/.rels":         `<?xml version="1.0" encoding="UTF-8"?><Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships"><Relationship Id="rId1" Type="http://schemas.openxmlformats.org/officeDocument/2006/relationships/officeDocument" Target="word/document.xml"/></Relationships>`,
		"word/document.xml":   document.String(),
	}
	for _, name := range []string{"[Content_Types].xml", "_rels/.rels", "word/document.xml"} {
		if err := addZipText(writer, name, parts[name]); err != nil {
			return toolError("Word 文件生成失败")
		}
	}
	if err := writer.Close(); err != nil {
		return toolError("Word 文件生成失败")
	}
	id, err := newUUID()
	if err != nil {
		return toolError("文件编号生成失败")
	}
	folder, err := s.artifactFolder(chatID)
	if err != nil {
		return toolError("成果目录创建失败")
	}
	if err := os.WriteFile(filepath.Join(folder, id+".docx"), archive.Bytes(), 0600); err != nil {
		return toolError("Word 文件保存失败")
	}
	return map[string]any{"download_url": "/chat/files/" + chatID + "/" + id, "filename": "document.docx"}
}

var invalidSheetName = regexp.MustCompile(`[\\/*?:\[\]]`)

func (s *Server) saveSpreadsheet(chatID string, sheets []SheetSpec) map[string]any {
	if len(sheets) < 1 || len(sheets) > 10 {
		return toolError("表格需要 1 至 10 个工作表")
	}
	book := excelize.NewFile()
	defer book.Close()
	seen := map[string]bool{}
	for _, spec := range sheets {
		name := strings.TrimSpace(spec.Name)
		if name == "" || len([]rune(name)) > 31 || invalidSheetName.MatchString(name) || seen[strings.ToLower(name)] {
			return toolError("工作表名称无效或重复")
		}
		seen[strings.ToLower(name)] = true
		if len(spec.Rows) > 2000 {
			return toolError("每张表最多 2000 行")
		}
		if _, err := book.NewSheet(name); err != nil {
			return toolError("创建工作表失败")
		}
		for rowIndex, row := range spec.Rows {
			if len(row) > 30 {
				return toolError("每行最多 30 列")
			}
			for colIndex, value := range row {
				if value == nil {
					continue
				}
				cell, err := excelize.CoordinatesToCellName(colIndex+1, rowIndex+1)
				if err != nil {
					return toolError("表格坐标无效")
				}
				if text, ok := value.(string); ok {
					if len([]rune(text)) > 1000 {
						return toolError("每格文字最多 1000 字")
					}
					trimmed := strings.TrimLeft(text, " ")
					if trimmed != "" && strings.ContainsAny(string([]rune(trimmed)[0]), "=+-@") {
						value = "'" + text
					}
				}
				if err := book.SetCellValue(name, cell, value); err != nil {
					return toolError("写入表格失败")
				}
			}
		}
	}
	_ = book.DeleteSheet("Sheet1")
	id, err := newUUID()
	if err != nil {
		return toolError("文件编号生成失败")
	}
	folder, err := s.artifactFolder(chatID)
	if err != nil {
		return toolError("成果目录创建失败")
	}
	if err := book.SaveAs(filepath.Join(folder, id+".xlsx")); err != nil {
		return toolError("Excel 文件保存失败")
	}
	return map[string]any{"download_url": "/chat/files/" + chatID + "/" + id, "filename": "spreadsheet.xlsx"}
}
func (s *Server) savePDF(chatID, title string, sections []Section) map[string]any {
	if err := validSections(title, sections); err != nil {
		return toolError(err.Error())
	}
	font := filepath.Join(os.Getenv("WINDIR"), "Fonts", "simhei.ttf")
	if _, err := os.Stat(font); err != nil {
		return toolError("系统缺少中文 PDF 字体 simhei.ttf")
	}
	var document gopdf.GoPdf
	document.Start(gopdf.Config{PageSize: *gopdf.PageSizeA4})
	document.AddPage()
	if err := document.AddTTFFont("cn", font); err != nil {
		return toolError("中文 PDF 字体无法加载")
	}
	if err := document.SetFont("cn", "", 11); err != nil {
		return toolError("PDF 字体设置失败")
	}
	y := 50.0
	writeLine := func(line string) error {
		if y > 790 {
			document.AddPage()
			y = 50
		}
		document.SetXY(45, y)
		if err := document.Text(line); err != nil {
			return err
		}
		y += 19
		return nil
	}
	for _, section := range append([]Section{{Heading: title}}, sections...) {
		if section.Heading != "" {
			if err := writeLine(section.Heading); err != nil {
				return toolError("PDF 标题写入失败")
			}
			y += 8
		}
		for _, text := range section.Paragraphs {
			for _, line := range strings.Split(text, string([]byte{10})) {
				runes := []rune(line)
				for len(runes) > 0 {
					n := 35
					if len(runes) < n {
						n = len(runes)
					}
					if err := writeLine(string(runes[:n])); err != nil {
						return toolError("PDF 内容写入失败")
					}
					runes = runes[n:]
				}
				if len(line) == 0 {
					y += 19
				}
			}
			y += 9
		}
	}
	id, err := newUUID()
	if err != nil {
		return toolError("文件编号生成失败")
	}
	folder, err := s.artifactFolder(chatID)
	if err != nil {
		return toolError("成果目录创建失败")
	}
	if err := document.WritePdf(filepath.Join(folder, id+".pdf")); err != nil {
		return toolError("PDF 保存失败")
	}
	return map[string]any{"download_url": "/chat/files/" + chatID + "/" + id, "filename": "document.pdf"}
}
func (s *Server) savePresentation(chatID, title string, slides []SlideSpec) map[string]any {
	if strings.TrimSpace(title) == "" || len([]rune(title)) > 120 || len(slides) < 1 || len(slides) > 30 {
		return toolError("PPT 标题或页数无效")
	}
	deck, err := pptx.New()
	if err != nil {
		return toolError("PPT 创建失败")
	}
	defer deck.Close()
	layouts, err := deck.Layouts()
	if err != nil || len(layouts) == 0 {
		return toolError("PPT 页面模板不可用")
	}
	for _, spec := range slides {
		if strings.TrimSpace(spec.Title) == "" || len([]rune(spec.Title)) > 120 || len(spec.Bullets) > 8 {
			return toolError("PPT 页面标题或要点数量无效")
		}
		for _, bullet := range spec.Bullets {
			if strings.TrimSpace(bullet) == "" || len([]rune(bullet)) > 250 {
				return toolError("PPT 要点内容无效")
			}
		}
		slide, err := deck.AddSlide(layouts[0])
		if err != nil {
			return toolError("PPT 添加页面失败")
		}
		_, err = slide.AddTextBox(pptx.TextBoxSpec{X: 700000, Y: 500000, Width: 10000000, Height: 900000, Text: spec.Title})
		if err != nil {
			return toolError("PPT 标题写入失败")
		}
		for index, bullet := range spec.Bullets {
			_, err = slide.AddTextBox(pptx.TextBoxSpec{X: 900000, Y: int64(1700000 + index*650000), Width: 10200000, Height: 600000, Text: "• " + bullet})
			if err != nil {
				return toolError("PPT 要点写入失败")
			}
		}
	}
	id, err := newUUID()
	if err != nil {
		return toolError("文件编号生成失败")
	}
	folder, err := s.artifactFolder(chatID)
	if err != nil {
		return toolError("成果目录创建失败")
	}
	path := filepath.Join(folder, id+".pptx")
	if _, err := deck.Save(context.Background(), path); err != nil {
		return toolError("PPT 保存失败")
	}
	return map[string]any{"download_url": "/chat/files/" + chatID + "/" + id, "slides": len(slides), "title": title, "filename": "presentation.pptx"}
}
