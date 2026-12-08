package main

import (
	"encoding/json"
	"testing"
)

func TestNewWorkspaceFileDefaultsToCreateOnly(t *testing.T) {
	args := map[string]json.RawMessage{
		"operation": json.RawMessage(`"write"`),
		"path":      json.RawMessage(`"src/new.txt"`),
		"purpose":   json.RawMessage(`"保存新文件"`),
		"content":   json.RawMessage(`"内容"`),
	}
	if _, err := checkedWorkspaceArgs(args); err != nil {
		t.Fatal(err)
	}
	if string(args["expected_sha256"]) != "null" {
		t.Fatal("缺少哈希时应只允许新建，不能覆盖已有文件")
	}
}
