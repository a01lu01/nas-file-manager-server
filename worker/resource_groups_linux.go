package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func openResourceGroups() (*os.File, *os.File, error) {
	data, err := os.ReadFile("/proc/self/cgroup")
	if err != nil {
		return nil, nil, fault("resource_cgroup_unavailable")
	}
	scope, valid := strings.CutPrefix(strings.TrimSpace(string(data)), "0::")
	if !valid || !filepath.IsAbs(scope) || filepath.Base(scope) != "control" {
		return nil, nil, fault("resource_cgroup_unavailable")
	}
	parent := filepath.Join("/sys/fs/cgroup", filepath.Dir(scope))
	data, err = os.ReadFile(filepath.Join(parent, "cpu.max"))
	fields := strings.Fields(string(data))
	if err != nil || len(fields) != 2 {
		return nil, nil, fault("resource_cgroup_unavailable")
	}
	budget, budgetErr := strconv.ParseInt(fields[0], 10, 64)
	period, periodErr := strconv.ParseInt(fields[1], 10, 64)
	if budgetErr != nil || periodErr != nil || period <= 0 || budget <= 0 || budget > 20*period {
		return nil, nil, fault("resource_cgroup_unavailable")
	}
	if err := os.WriteFile(filepath.Join(parent, "cgroup.subtree_control"), []byte("+cpu"), 0o600); err != nil {
		return nil, nil, fault("resource_cgroup_unavailable")
	}
	cpu, err := openStageGroup(parent, "nfm-cpu", "1800000 100000")
	if err != nil {
		return nil, nil, err
	}
	gpu, err := openStageGroup(parent, "nfm-gpu", "200000 100000")
	if err != nil {
		cpu.Close()
		return nil, nil, err
	}
	return cpu, gpu, nil
}

func openStageGroup(parent, name, quota string) (*os.File, error) {
	path := filepath.Join(parent, name)
	if err := os.Mkdir(path, 0o700); err != nil && !os.IsExist(err) {
		return nil, fault("resource_cgroup_unavailable")
	}
	if err := os.WriteFile(filepath.Join(path, "cpu.max"), []byte(quota), 0o600); err != nil {
		return nil, fault("resource_cgroup_unavailable")
	}
	dir, err := os.Open(path)
	if err != nil {
		return nil, fault("resource_cgroup_unavailable")
	}
	return dir, nil
}

func setToolGroup(cmd *exec.Cmd, group *os.File) {
	if group != nil {
		cmd.SysProcAttr.UseCgroupFD = true
		cmd.SysProcAttr.CgroupFD = int(group.Fd())
	}
}
