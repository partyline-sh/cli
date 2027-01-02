package main

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"testing"
	"time"
)

// What a scan reads from the machine. On macOS: one ps for the process table, one lsof for the
// listening TCP sockets and one batched lsof for working folders. On Linux the same from /proc
// (proc_linux.go). Only this user's processes are kept: another user's are never listed or
// selectable.

// procInfo is one row of the process table.
type procInfo struct {
	UID, PID, PPID, PGID int
	MemKB                int64
	Start                string // UTC, to the second
	Command              string
}

// procCollector is where a scan reads from; tests give it fixtures.
type procCollector struct {
	table  func() (map[int]procInfo, error)
	listen func() map[int][]int            // pid → listening TCP ports
	cwd    func(pids []int) map[int]string // pid → working folder, in one call
	docker func() []byte                   // docker ps output; nil without docker (proc_docker.go)
}

// procRun runs a program for the collector, in UTC, in the C locale and bounded; a variable so tests answer with
// fixtures and count the calls.
var procRun = func(name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Env = append(os.Environ(), "TZ=UTC", "LC_ALL=C") // lstart's order follows the locale: one fixed form
	return cmd.Output()
}

func procMachine() procCollector {
	if testing.Testing() { // tests give fixtures; the machine's processes are never read from one
		none := func() (map[int]procInfo, error) { return nil, errors.New("the process table is not read from tests") }
		return procCollector{table: none, listen: func() map[int][]int { return nil }, cwd: func([]int) map[int]string { return nil }, docker: func() []byte { return nil }}
	}
	if runtime.GOOS == "linux" {
		return procLinux()
	}
	return procDarwin()
}

func procDarwin() procCollector {
	uid := os.Getuid()
	return procCollector{
		table: func() (map[int]procInfo, error) {
			out, err := procRun("ps", "-axo", "uid,pid,ppid,pgid,rss,lstart,command")
			if err != nil && len(out) == 0 {
				return nil, err
			}
			return parsePSTable(out, uid), nil
		},
		listen: func() map[int][]int {
			out, _ := procRun("lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-Fpn") // exits 1 when nothing listens
			return parseLsofListen(out)
		},
		cwd: func(pids []int) map[int]string {
			if len(pids) == 0 {
				return map[int]string{}
			}
			list := make([]string, len(pids))
			for i, p := range pids {
				list[i] = strconv.Itoa(p)
			}
			out, _ := procRun("lsof", "-a", "-d", "cwd", "-Fn", "-p", strings.Join(list, ","))
			return parseLsofCwd(out)
		},
		docker: procDockerPS,
	}
}

const psStartLayout = "Mon Jan 2 15:04:05 2006"

// procStamp is a start time as identities hold it.
func procStamp(t time.Time) string { return t.UTC().Format(time.RFC3339) }

// parsePSTable reads `ps -axo uid,pid,ppid,pgid,rss,lstart,command` run in UTC, keeping uid's rows.
func parsePSTable(out []byte, uid int) map[int]procInfo {
	table := map[int]procInfo{}
	sc := bufio.NewScanner(bytes.NewReader(out))
	sc.Buffer(make([]byte, 0, 64<<10), 1<<20)
	for sc.Scan() {
		f := strings.Fields(sc.Text())
		if len(f) < 11 {
			continue
		}
		var n [5]int
		ok := true
		for i := range n {
			v, err := strconv.Atoi(f[i])
			ok = ok && err == nil
			n[i] = v
		}
		if !ok || n[0] != uid { // the header, or another user's process
			continue
		}
		start, err := time.Parse(psStartLayout, strings.Join(f[5:10], " "))
		if err != nil {
			continue
		}
		table[n[1]] = procInfo{UID: n[0], PID: n[1], PPID: n[2], PGID: n[3], MemKB: int64(n[4]), Start: procStamp(start), Command: strings.Join(f[10:], " ")}
	}
	return table
}

// parseLsofFields walks lsof -F output: each process starts with a p line; fn gets the pid and
// every n line under it.
func parseLsofFields(out []byte, fn func(pid int, name string)) {
	pid := 0
	for _, line := range strings.Split(string(out), "\n") {
		if line == "" {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
		case 'n':
			if pid > 0 {
				fn(pid, line[1:])
			}
		}
	}
}

// parseLsofListen reads `lsof -nP -iTCP -sTCP:LISTEN -Fpn`: names like *:3000, 127.0.0.1:8080, [::1]:5432.
func parseLsofListen(out []byte) map[int][]int {
	ports := map[int][]int{}
	parseLsofFields(out, func(pid int, name string) {
		i := strings.LastIndex(name, ":")
		if i < 0 {
			return
		}
		port, err := strconv.Atoi(name[i+1:])
		if err != nil || port <= 0 {
			return
		}
		ports[pid] = addPort(ports[pid], port)
	})
	return ports
}

func addPort(list []int, port int) []int {
	for _, p := range list {
		if p == port {
			return list
		}
	}
	list = append(list, port)
	for i := len(list) - 1; i > 0 && list[i] < list[i-1]; i-- {
		list[i], list[i-1] = list[i-1], list[i]
	}
	return list
}

// parseLsofCwd reads `lsof -a -d cwd -Fn -p <pids>`.
func parseLsofCwd(out []byte) map[int]string {
	dirs := map[int]string{}
	parseLsofFields(out, func(pid int, name string) {
		if strings.HasPrefix(name, "/") {
			dirs[pid] = name
		}
	})
	return dirs
}
