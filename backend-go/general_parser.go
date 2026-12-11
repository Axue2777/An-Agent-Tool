package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"golang.org/x/text/encoding/simplifiedchinese"
)

// 先按内容识别文本，再把无法解释的二进制文件明确标成元数据预览。
func usableText(value string) bool {
	if !utf8.ValidString(value) {
		return false
	}
	bad, count := 0, 0
	for _, ch := range value {
		count++
		if ch == 0 || ch == utf8.RuneError || (ch < 32 && ch != '\n' && ch != '\r' && ch != '\t' && ch != '\f') {
			bad++
		}
	}
	return count == 0 || bad*100 < count
}

func decodeGeneralText(raw []byte) (string, string, bool) {
	if len(raw) == 0 {
		return "", "UTF-8", true
	}
	if bytes.HasPrefix(raw, []byte{0xff, 0xfe}) || bytes.HasPrefix(raw, []byte{0xfe, 0xff}) {
		little := raw[0] == 0xff
		data := raw[2:]
		if len(data)%2 != 0 {
			return "", "", false
		}
		units := make([]uint16, len(data)/2)
		for i := range units {
			if little {
				units[i] = binary.LittleEndian.Uint16(data[i*2:])
			} else {
				units[i] = binary.BigEndian.Uint16(data[i*2:])
			}
		}
		text := string(utf16.Decode(units))
		return text, "UTF-16", usableText(text)
	}
	if bytes.HasPrefix(raw, []byte{0xef, 0xbb, 0xbf}) {
		raw = raw[3:]
	}
	if utf8.Valid(raw) {
		text := string(raw)
		if usableText(text) {
			return text, "UTF-8", true
		}
	}
	// GB18030 兼容常见的中文 Windows 源码和日志。控制字节较多时不猜编码。
	for _, ch := range raw {
		if ch == 0 || (ch < 32 && ch != '\n' && ch != '\r' && ch != '\t' && ch != '\f') {
			return "", "", false
		}
	}
	decoded, err := simplifiedchinese.GB18030.NewDecoder().Bytes(raw)
	if err != nil || !utf8.Valid(decoded) || !usableText(string(decoded)) {
		return "", "", false
	}
	return string(decoded), "GB18030", true
}

func binaryPreview(raw []byte, suffix string) string {
	sum := sha256.Sum256(raw)
	sample := raw
	if len(sample) > 32 {
		sample = sample[:32]
	}
	label := "未知二进制"
	switch {
	case bytes.HasPrefix(raw, []byte("MZ")):
		label = "Windows 可执行格式"
	case bytes.HasPrefix(raw, []byte{0x7f, 'E', 'L', 'F'}):
		label = "ELF 可执行格式"
	case bytes.HasPrefix(raw, []byte("\x00asm")):
		label = "WebAssembly"
	case bytes.HasPrefix(raw, []byte("SQLite format 3\x00")):
		label = "SQLite 数据库"
	case bytes.HasPrefix(raw, []byte("\x89PNG\r\n\x1a\n")):
		label = "PNG 图片"
	case bytes.HasPrefix(raw, []byte{0xff, 0xd8, 0xff}):
		label = "JPEG 图片"
	}
	lines := []string{}
	var current strings.Builder
	flush := func() {
		if current.Len() >= 5 && len(lines) < 24 {
			lines = append(lines, current.String())
		}
		current.Reset()
	}
	limit := len(raw)
	if limit > 64*1024 {
		limit = 64 * 1024
	}
	for _, ch := range raw[:limit] {
		if ch >= 32 && ch <= 126 {
			if current.Len() < 160 {
				current.WriteByte(ch)
			}
		} else {
			flush()
		}
	}
	flush()
	return fmt.Sprintf("[二进制文件预览，未当作文字解读]\n格式线索：%s；扩展名：%s；大小：%d 字节\nSHA-256：%x\n前 32 字节（十六进制）：%s\n可打印片段（最多 24 条）：\n%s\n此预览不能代替专用程序的完整解析。",
		label, suffix, len(raw), sum, hex.EncodeToString(sample), strings.Join(lines, "\n"))
}

func safeArchiveName(name string) bool {
	clean := path.Clean(name)
	return name != "" && !strings.HasPrefix(name, "/") && !strings.Contains(name, "\\") &&
		clean == name && clean != ".." && !strings.HasPrefix(clean, "../") && !strings.Contains(name, ":")
}

// 压缩包只在内存中列目录并读取少量文本条目，不执行文件、不落盘解压。
func parseZipPreview(raw []byte) (string, error) {
	archive, err := zip.NewReader(bytes.NewReader(raw), int64(len(raw)))
	if err != nil {
		return "", fmt.Errorf("ZIP 文件无法打开")
	}
	if len(archive.File) > 2000 {
		return "", fmt.Errorf("压缩包超过 2000 个条目")
	}
	var total uint64
	listing, excerpts := []string{}, []string{}
	textBytes := 0
	for _, file := range archive.File {
		if !safeArchiveName(file.Name) || !file.Mode().IsRegular() {
			continue
		}
		if file.UncompressedSize64 > 100*1024*1024-total {
			return "", fmt.Errorf("压缩包展开后超过 100 MB")
		}
		total += file.UncompressedSize64
		if len(listing) < 200 {
			listing = append(listing, fmt.Sprintf("%s (%d 字节)", file.Name, file.UncompressedSize64))
		}
		if len(excerpts) >= 20 || file.UncompressedSize64 > 100000 || textBytes >= 200000 {
			continue
		}
		reader, openErr := file.Open()
		if openErr != nil {
			continue
		}
		part, readErr := io.ReadAll(io.LimitReader(reader, 100001))
		reader.Close()
		if readErr != nil || len(part) > 100000 {
			continue
		}
		text, encoding, ok := decodeGeneralText(part)
		if !ok || strings.TrimSpace(text) == "" {
			continue
		}
		if runes := []rune(text); len(runes) > 12000 {
			text = string(runes[:12000])
		}
		textBytes += len(text)
		excerpts = append(excerpts, fmt.Sprintf("### %s [%s]\n%s", file.Name, encoding, text))
	}
	return fmt.Sprintf("压缩包目录（展示前 %d 项）：\n%s\n\n文本内容预览（最多 20 项）：\n%s",
		len(listing), strings.Join(listing, "\n"), strings.Join(excerpts, "\n\n")), nil
}

func parseTarPreview(input io.Reader) (string, error) {
	reader := tar.NewReader(io.LimitReader(input, 100*1024*1024+1))
	listing, excerpts := []string{}, []string{}
	var total int64
	for count := 0; count < 2000; count++ {
		header, err := reader.Next()
		if err == io.EOF {
			return fmt.Sprintf("TAR 目录（展示前 %d 项）：\n%s\n\n文本内容预览：\n%s", len(listing), strings.Join(listing, "\n"), strings.Join(excerpts, "\n\n")), nil
		}
		if err != nil {
			return "", fmt.Errorf("TAR 文件无法读取")
		}
		if header.Size < 0 {
			return "", fmt.Errorf("TAR 条目大小无效")
		}
		if header.Size > 100*1024*1024-total {
			return "", fmt.Errorf("压缩包展开后超过 100 MB")
		}
		total += header.Size
		if header.Typeflag != tar.TypeReg || !safeArchiveName(header.Name) {
			continue
		}
		if len(listing) < 200 {
			listing = append(listing, fmt.Sprintf("%s (%d 字节)", header.Name, header.Size))
		}
		if len(excerpts) >= 20 || header.Size > 100000 {
			continue
		}
		part, err := io.ReadAll(io.LimitReader(reader, header.Size))
		if err != nil {
			return "", fmt.Errorf("TAR 条目无法读取")
		}
		text, encoding, ok := decodeGeneralText(part)
		if ok && strings.TrimSpace(text) != "" {
			if runes := []rune(text); len(runes) > 12000 {
				text = string(runes[:12000])
			}
			excerpts = append(excerpts, fmt.Sprintf("### %s [%s]\n%s", header.Name, encoding, text))
		}
	}
	return "", fmt.Errorf("压缩包超过 2000 个条目")
}

func parseSQLitePreview(raw []byte) (string, error) {
	file, err := os.CreateTemp("", "agent-sqlite-*.db")
	if err != nil {
		return "", err
	}
	defer os.Remove(file.Name())
	if _, err = file.Write(raw); err != nil {
		file.Close()
		return "", err
	}
	if err = file.Close(); err != nil {
		return "", err
	}
	db, err := sql.Open("sqlite", file.Name())
	if err != nil {
		return "", fmt.Errorf("SQLite 文件无法打开")
	}
	defer db.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err = db.ExecContext(ctx, "PRAGMA query_only=ON"); err != nil {
		return "", fmt.Errorf("SQLite 文件无法读取")
	}
	rows, err := db.QueryContext(ctx, "SELECT type,name,sql FROM sqlite_master WHERE type IN ('table','view','index') ORDER BY type,name LIMIT 60")
	if err != nil {
		return "", fmt.Errorf("SQLite 结构无法读取")
	}
	defer rows.Close()
	lines := []string{}
	for rows.Next() {
		var kind, name string
		var statement sql.NullString
		if rows.Scan(&kind, &name, &statement) != nil {
			return "", fmt.Errorf("SQLite 结构无法读取")
		}
		lines = append(lines, kind+" "+name+": "+statement.String)
	}
	if rows.Err() != nil {
		return "", fmt.Errorf("SQLite 结构无法读取")
	}
	return "SQLite 数据库结构预览（不读取表中记录）：\n" + strings.Join(lines, "\n"), nil
}

func parseGeneralFile(raw []byte, suffix string) (string, error) {
	if len(raw) == 0 {
		return "", nil
	}
	if bytes.HasPrefix(raw, []byte("SQLite format 3\x00")) {
		return parseSQLitePreview(raw)
	}
	if bytes.HasPrefix(raw, []byte("MZ")) || bytes.HasPrefix(raw, []byte{0x7f, 'E', 'L', 'F'}) ||
		bytes.HasPrefix(raw, []byte("\x00asm")) {
		return binaryPreview(raw, suffix), nil
	}
	if bytes.HasPrefix(raw, []byte("PK\x03\x04")) || suffix == ".zip" || suffix == ".jar" || suffix == ".war" || suffix == ".apk" {
		return parseZipPreview(raw)
	}
	if suffix == ".tar" {
		return parseTarPreview(bytes.NewReader(raw))
	}
	if suffix == ".tgz" || suffix == ".gz" || strings.HasSuffix(suffix, ".tar.gz") {
		unpacked, err := gzip.NewReader(bytes.NewReader(raw))
		if err != nil {
			return "", fmt.Errorf("GZIP 文件无法打开")
		}
		defer unpacked.Close()
		if suffix == ".tgz" || suffix == ".tar.gz" {
			return parseTarPreview(unpacked)
		}
		content, err := io.ReadAll(io.LimitReader(unpacked, 2*1024*1024+1))
		if err != nil || len(content) > 2*1024*1024 {
			return "", fmt.Errorf("GZIP 展开后超过 2 MB")
		}
		return parseGeneralFile(content, "")
	}
	if text, encoding, ok := decodeGeneralText(raw); ok {
		return "[文本编码：" + encoding + "]\n" + text, nil
	}
	return binaryPreview(raw, suffix), nil
}

// 扩展名只用于专用解析；未知格式也能作为文本或二进制预览读取。
func documentSuffix(filename string) string {
	if strings.HasSuffix(strings.ToLower(filename), ".tar.gz") {
		return ".tar.gz"
	}
	return strings.ToLower(filepath.Ext(filename))
}
