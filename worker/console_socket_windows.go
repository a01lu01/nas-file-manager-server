//go:build windows

package main

import "net"

// Windows 不使用 Unix 域套接字控制台；桌面版通过 127.0.0.1 回环 + Bearer Token 通信。
func consoleSocket(_ string) (net.Listener, error) {
	return nil, fault("console_unavailable")
}
