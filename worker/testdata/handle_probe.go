// A child with the same stdout, exit, and timeout behavior as the command
// probes. The Windows regression suite must not require a physical GPU.
package main

import (
	"fmt"
	"os"
	"strings"
	"time"
)

func main() {
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "--query-gpu=") {
		if os.Getenv("NFM_TEST_STALL") == "1" {
			time.Sleep(time.Minute)
		}
		fmt.Println("0, NVIDIA Fixture, 1, 256, 8192, 3, 4")
		return
	}
	switch os.Args[1] {
	case "ok":
		fmt.Println("ready")
	case "fail":
		os.Exit(8)
	case "cancel":
		time.Sleep(time.Minute)
	}
}
