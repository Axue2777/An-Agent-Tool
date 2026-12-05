//go:build windows

package main

import (
	"testing"
	"unsafe"
)

func TestWindowsCredentialLayoutAndEncoding(t *testing.T) {
	// WinCred 的 CREDENTIALW 在 64 位 Windows 中应为 80 字节。
	if unsafe.Sizeof(winCredential{}) != 80 || unsafe.Offsetof(winCredential{}.Blob) != 40 ||
		unsafe.Offsetof(winCredential{}.UserName) != 72 {
		t.Fatal("Windows credential layout changed")
	}
	for _, value := range []string{"test-key", "助手密钥", "🦊"} {
		if got := decodeBlob(utf16Blob(value)); got != value {
			t.Fatalf("credential encoding changed: %q != %q", got, value)
		}
	}
}
