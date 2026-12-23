//go:build !linux

package main

import (
	"context"
	"fmt"
	"runtime"
)

func localLimits() processLimits {
	n := max(1, runtime.NumCPU())
	return processLimits{CPUs: fmt.Sprintf("0-%d", n-1)}
}

func isRootUser() bool { return false }

func containerMount(_ string) bool { return false }

func (c settings) checkContainer(_ context.Context) error {
	if c.Container {
		return fault("container_limits_invalid")
	}
	return nil
}
