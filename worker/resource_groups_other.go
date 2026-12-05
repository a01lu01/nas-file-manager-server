//go:build !linux

package main

import (
	"os"
	"os/exec"
)

func openResourceGroups() (*os.File, *os.File, error) {
	return nil, nil, fault("resource_cgroup_unavailable")
}

func setToolGroup(*exec.Cmd, *os.File) {}
