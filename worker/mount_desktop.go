//go:build !linux

package main

import "os"

// macOS 与 Windows 桌面节点的工作区通常位于本机主卷的用户数据目录，
// 与父目录同设备属于正常形态，不再强制要求独立物理盘挂载点；但禁止启用 Linux 容器模式。
func verifyWorkMount(c settings, mount os.FileInfo) error {
	if c.Container || !mount.IsDir() {
		return fault("work_mount_missing")
	}
	return nil
}

func invalidMountRoot(mount string) bool {
	return mount == "/"
}
