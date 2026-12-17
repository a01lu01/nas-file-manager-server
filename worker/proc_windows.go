//go:build windows

package main

import "os"

func initProcess() {}

func shutdownSignals() []os.Signal {
	return []os.Signal{os.Interrupt}
}
