//go:build !linux

package main

import "fmt"

// ps text cannot preserve argument boundaries. Detected conversations fail closed.
func readProcessArguments(pid int) ([]string, error) {
	return nil, fmt.Errorf("exact process arguments unavailable on this platform")
}
