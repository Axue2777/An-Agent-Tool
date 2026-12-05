//go:build !windows

package main

import "errors"

// 非 Windows 开发环境可用环境变量运行聊天；密钥保存需要 Windows 凭据管理器。
type unsupportedVault struct{}

func (unsupportedVault) Read(string) (string, error) { return "", nil }
func (unsupportedVault) Write(string, string) error {
	return errors.New("当前系统不支持 Windows 凭据保存")
}
func (unsupportedVault) Delete(string) error {
	return errors.New("当前系统不支持 Windows 凭据保存")
}
func defaultVault() credentialVault { return unsupportedVault{} }
