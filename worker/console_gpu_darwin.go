//go:build darwin

package main

import "context"

// Apple Silicon 采用统一内存架构，首版不拆分独立显存指标，保留 Metal/IOKit 扩展口。
func readAdapters(_ context.Context) []adapterSample {
	return nil
}
