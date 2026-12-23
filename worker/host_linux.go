//go:build linux

package main

import (
	"bufio"
	"fmt"
	"os"
	"strings"
)

func hostCPUTimes() (uint64, uint64, bool) {
	f, err := os.Open("/proc/stat")
	if err != nil {
		return 0, 0, false
	}
	defer f.Close()
	var v [8]uint64
	if n, _ := fmt.Fscanf(f, "cpu %d %d %d %d %d %d %d %d", &v[0], &v[1], &v[2], &v[3], &v[4], &v[5], &v[6], &v[7]); n != 8 {
		return 0, 0, false
	}
	var total uint64
	for _, value := range v {
		total += value
	}
	return total, v[3] + v[4], true
}

func hostMemory() (total, available int64) {
	available = -1
	f, err := os.Open("/proc/meminfo")
	if err != nil {
		return 0, -1
	}
	defer f.Close()
	scan := bufio.NewScanner(f)
	for scan.Scan() {
		line := scan.Text()
		if strings.HasPrefix(line, "MemTotal:") {
			fmt.Sscanf(line, "MemTotal: %d", &total)
		}
		if strings.HasPrefix(line, "MemAvailable:") {
			var avail int64
			if n, _ := fmt.Sscanf(line, "MemAvailable: %d", &avail); n == 1 && avail >= 0 {
				available = avail * 1024
			}
		}
	}
	total *= 1024
	return total, available
}
