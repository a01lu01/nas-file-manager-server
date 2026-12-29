//go:build !windows

package main

import "context"

func monitorAdapters(ctx context.Context) []adapterSample { return readAdapters(ctx) }
func shutdownMonitor()                                    {}

func displayEncoders() []string { return nil }
