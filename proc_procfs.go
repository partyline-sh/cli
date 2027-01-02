package main

import (
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The scan's reads on Linux, from /proc: no process is started. Plain file reads, so this compiles
// everywhere and only runs on Linux (procMachine).

// procRoot is /proc; a variable so tests read a fixture tree.
var procRoot = "/proc"

const procClockTicks = 100 // USER_HZ on every Linux this runs on

func procLinux() procCollector {
	uid := os.Getuid()
	return procCollector{
		table: func() (map[int]procInfo, error) { return linuxProcTable(uid) },
		listen: func() map[int][]int {
			return linuxListen()
		},
		cwd: func(pids []int) map[int]string {
			dirs := map[int]string{}
			for _, pid := range pids {
				if d, err := os.Readlink(filepath.Join(procRoot, strconv.Itoa(pid), "cwd")); err == nil {
					dirs[pid] = d
				}
			}
			return dirs
		},
		docker: procDockerPS,
	}
}

func linuxBootTime() (time.Time, bool) {
	b, err := os.ReadFile(filepath.Join(procRoot, "stat"))
	if err != nil {
		return time.Time{}, false
	}
	for _, line := range strings.Split(string(b), "\n") {
		if rest, ok := strings.CutPrefix(line, "btime "); ok {
			n, err := strconv.ParseInt(strings.TrimSpace(rest), 10, 64)
			return time.Unix(n, 0), err == nil
		}
	}
	return time.Time{}, false
}

// linuxStat reads one process's stat line: parent, group, state, start (in ticks since boot), rss pages.
func linuxStat(pid int) (ppid, pgid int, state byte, startTicks, rssPages int64, ok bool) {
	b, err := os.ReadFile(filepath.Join(procRoot, strconv.Itoa(pid), "stat"))
	if err != nil {
		return
	}
	s := string(b)
	i := strings.LastIndex(s, ")") // the command can hold spaces and parentheses
	if i < 0 {
		return
	}
	f := strings.Fields(s[i+1:])
	if len(f) < 22 {
		return
	}
	ppid, _ = strconv.Atoi(f[1])
	pgid, _ = strconv.Atoi(f[2])
	startTicks, _ = strconv.ParseInt(f[19], 10, 64)
	rssPages, _ = strconv.ParseInt(f[21], 10, 64)
	return ppid, pgid, f[0][0], startTicks, rssPages, true
}

func linuxStart(boot time.Time, ticks int64) string {
	return procStamp(boot.Add(time.Duration(ticks/procClockTicks) * time.Second))
}

func linuxOwner(pid int) (int, bool) {
	fi, err := os.Stat(filepath.Join(procRoot, strconv.Itoa(pid)))
	if err != nil {
		return 0, false
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, false
	}
	return int(st.Uid), true
}

func linuxProcTable(uid int) (map[int]procInfo, error) {
	boot, ok := linuxBootTime()
	if !ok {
		return nil, os.ErrNotExist
	}
	names, err := os.ReadDir(procRoot)
	if err != nil {
		return nil, err
	}
	page := int64(os.Getpagesize())
	table := map[int]procInfo{}
	for _, d := range names {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		if owner, ok := linuxOwner(pid); !ok || owner != uid {
			continue
		}
		ppid, pgid, state, ticks, rss, ok := linuxStat(pid)
		if !ok || state == 'Z' {
			continue
		}
		cmd, _ := os.ReadFile(filepath.Join(procRoot, d.Name(), "cmdline"))
		command := strings.TrimSpace(strings.ReplaceAll(string(cmd), "\x00", " "))
		if command == "" {
			continue // a kernel thread
		}
		table[pid] = procInfo{UID: uid, PID: pid, PPID: ppid, PGID: pgid, MemKB: rss * page / 1024, Start: linuxStart(boot, ticks), Command: command}
	}
	return table, nil
}

// linuxListen maps listening sockets (state 0A in /proc/net/tcp and tcp6) to the processes of
// this user holding them.
func linuxListen() map[int][]int {
	inodes := map[string]int{}
	for _, f := range []string{"net/tcp", "net/tcp6"} {
		b, _ := os.ReadFile(filepath.Join(procRoot, f))
		for _, line := range strings.Split(string(b), "\n")[1:] {
			c := strings.Fields(line)
			if len(c) < 10 || c[3] != "0A" {
				continue
			}
			i := strings.LastIndex(c[1], ":")
			port, err := strconv.ParseInt(c[1][i+1:], 16, 32)
			if err == nil && port > 0 {
				inodes[c[9]] = int(port)
			}
		}
	}
	ports := map[int][]int{}
	if len(inodes) == 0 {
		return ports
	}
	uid := os.Getuid()
	names, _ := os.ReadDir(procRoot)
	for _, d := range names {
		pid, err := strconv.Atoi(d.Name())
		if err != nil {
			continue
		}
		if owner, ok := linuxOwner(pid); !ok || owner != uid {
			continue
		}
		fds, _ := os.ReadDir(filepath.Join(procRoot, d.Name(), "fd"))
		for _, fd := range fds {
			link, err := os.Readlink(filepath.Join(procRoot, d.Name(), "fd", fd.Name()))
			if inode, ok := strings.CutPrefix(link, "socket:["); err == nil && ok {
				if port, ok := inodes[strings.TrimSuffix(inode, "]")]; ok {
					ports[pid] = addPort(ports[pid], port)
				}
			}
		}
	}
	return ports
}
