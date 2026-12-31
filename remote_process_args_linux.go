//go:build linux

package main

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

func readProcessArguments(pid int) ([]string, error) {
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil {
		return nil, err
	}
	if len(b) == 0 || b[len(b)-1] != 0 {
		return nil, fmt.Errorf("process arguments unavailable")
	}
	return strings.Split(string(b[:len(b)-1]), "\x00"), nil
}
