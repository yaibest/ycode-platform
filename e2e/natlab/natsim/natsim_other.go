//go:build !linux

// natsim runs on Linux only (a TUN device in a router namespace of the NAT lab, e2e/natlab/run.sh).
package main

import (
	"fmt"
	"os"
)

func main() {
	fmt.Fprintln(os.Stderr, "natsim: Linux only (e2e/natlab/run.sh builds it for the lab's virtual machine)")
	os.Exit(2)
}
