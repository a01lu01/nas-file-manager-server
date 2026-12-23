//go:build unix

package main

import (
	"os"
	"syscall"
)

func initProcess() {
	syscall.Umask(0o077)
}

func shutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt, syscall.SIGTERM}
}
