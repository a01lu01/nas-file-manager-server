// A child with the same stdout, exit, and timeout behavior as the command
// probes. The Windows regression suite must not require a physical GPU.
package main

import (
	"fmt"
	"os"
	"os/exec"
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
	case "descendant":
		// This helper still owns stdout when the direct child exits.
		helper := exec.Command(os.Args[0], "linger")
		helper.Stdout = os.Stdout
		if helper.Start() != nil {
			os.Exit(3)
		}
		_ = helper.Process.Release()
		fmt.Println("spawned")
	case "linger":
		time.Sleep(6 * time.Second)
	case "hold":
		if os.WriteFile(os.Args[2], []byte("ready"), 0600) != nil {
			os.Exit(2)
		}
		time.Sleep(6 * time.Second)
	case "cancel":
		time.Sleep(time.Minute)
	}
}
