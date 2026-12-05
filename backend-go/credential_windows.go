//go:build windows

package main

import (
	"errors"
	"syscall"
	"unicode/utf16"
	"unsafe"
)

const credentialService = "AgentWorkspace-api-v2"

var (
	advapi32   = syscall.NewLazyDLL("advapi32.dll")
	credRead   = advapi32.NewProc("CredReadW")
	credWrite  = advapi32.NewProc("CredWriteW")
	credDelete = advapi32.NewProc("CredDeleteW")
	credFree   = advapi32.NewProc("CredFree")
)

type winCredential struct {
	Flags          uint32
	Type           uint32
	TargetName     *uint16
	Comment        *uint16
	LastWritten    syscall.Filetime
	BlobSize       uint32
	Blob           *byte
	Persist        uint32
	AttributeCount uint32
	Attributes     uintptr
	TargetAlias    *uint16
	UserName       *uint16
}
type windowsVault struct{}
type storedCredential struct{ user, value string }

func utf16Blob(value string) []byte {
	words := utf16.Encode([]rune(value))
	data := make([]byte, len(words)*2)
	for i, word := range words {
		data[i*2], data[i*2+1] = byte(word), byte(word>>8)
	}
	return data
}
func decodeBlob(data []byte) string {
	if len(data)%2 != 0 {
		return string(data)
	}
	words := make([]uint16, len(data)/2)
	for i := range words {
		words[i] = uint16(data[i*2]) | uint16(data[i*2+1])<<8
	}
	if len(words) > 0 && words[0] == 0xfeff {
		words = words[1:]
	}
	return string(utf16.Decode(words))
}
func readTarget(target string) (*storedCredential, error) {
	name, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return nil, err
	}
	var ptr uintptr
	ok, _, callErr := credRead.Call(uintptr(unsafe.Pointer(name)), 1, 0, uintptr(unsafe.Pointer(&ptr)))
	if ok == 0 {
		if errors.Is(callErr, syscall.Errno(1168)) {
			return nil, nil
		}
		return nil, callErr
	}
	defer credFree.Call(ptr)
	cred := *(**winCredential)(unsafe.Pointer(&ptr))
	var data []byte
	if cred.BlobSize > 0 {
		data = unsafe.Slice(cred.Blob, int(cred.BlobSize))
	}
	return &storedCredential{user: readUTF16(cred.UserName), value: decodeBlob(data)}, nil
}
func writeTarget(target, user, value string) error {
	targetName, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	userName, err := syscall.UTF16PtrFromString(user)
	if err != nil {
		return err
	}
	comment, _ := syscall.UTF16PtrFromString("Stored using AgentWorkspace Go")
	blob := utf16Blob(value)
	cred := winCredential{Type: 1, TargetName: targetName, UserName: userName, Comment: comment, Persist: 3, BlobSize: uint32(len(blob))}
	if len(blob) > 0 {
		cred.Blob = &blob[0]
	}
	ok, _, callErr := credWrite.Call(uintptr(unsafe.Pointer(&cred)), 0)
	if ok == 0 {
		return callErr
	}
	return nil
}
func deleteTarget(target string) error {
	name, err := syscall.UTF16PtrFromString(target)
	if err != nil {
		return err
	}
	ok, _, callErr := credDelete.Call(uintptr(unsafe.Pointer(name)), 1, 0)
	if ok == 0 && !errors.Is(callErr, syscall.Errno(1168)) {
		return callErr
	}
	return nil
}
func (windowsVault) Read(user string) (string, error) {
	entry, err := readTarget(credentialService)
	if err != nil {
		return "", err
	}
	if entry != nil && entry.user == user {
		return entry.value, nil
	}
	entry, err = readTarget(user + "@" + credentialService)
	if err != nil || entry == nil {
		return "", err
	}
	if entry.user != user {
		return "", nil
	}
	return entry.value, nil
}
func (windowsVault) Write(user, value string) error {
	entry, err := readTarget(credentialService)
	if err != nil {
		return err
	}
	if entry != nil && entry.user != user {
		if err := writeTarget(entry.user+"@"+credentialService, entry.user, entry.value); err != nil {
			return err
		}
	}
	return writeTarget(credentialService, user, value)
}
func (windowsVault) Delete(user string) error {
	entry, err := readTarget(credentialService)
	if err != nil {
		return err
	}
	if entry != nil && entry.user == user {
		if err := deleteTarget(credentialService); err != nil {
			return err
		}
	}
	entry, err = readTarget(user + "@" + credentialService)
	if err != nil {
		return err
	}
	if entry != nil && entry.user == user {
		return deleteTarget(user + "@" + credentialService)
	}
	return nil
}
func defaultVault() credentialVault { return windowsVault{} }

func readUTF16(ptr *uint16) string {
	if ptr == nil {
		return ""
	}
	words := make([]uint16, 0, 64)
	for i := uintptr(0); i < 32768; i++ {
		word := *(*uint16)(unsafe.Add(unsafe.Pointer(ptr), i*2))
		if word == 0 {
			break
		}
		words = append(words, word)
	}
	return string(utf16.Decode(words))
}
