package main

import (
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// The web page's port: chosen once, kept as web_port in ~/.partyline/settings.json, and asked for
// on every start, so the address stays the same across restarts.
//
// webPortDefault is 57856: in the IANA dynamic range (49152-65535), where no service is registered,
// and its last four digits spell PTLN on a phone keypad.
//
// The page never moves port on its own. A port held by something that is not this Partyline is
// not passed over: a browser sends the page's cookie to every server on 127.0.0.1, and a page that
// silently moved would leave its old address, and the cookies sent there, to whatever holds it.
// Nothing is served, the port is recorded (webPortBlocked) for `ptln web status`, the ctrl-\ menu
// and the tray, and `ptln web --port N` moves the page deliberately, keeping N as web_port.
var webPortDefault = 57856

// webPortWanted is the port to ask for, and whether it was kept in the settings.
func webPortWanted() (int, bool) {
	s, err := loadSettings()
	if err == nil && s.WebPort != nil && webPortValid(*s.WebPort) {
		return *s.WebPort, true
	}
	return webPortDefault, false
}

func webPortValid(p int) bool { return p >= 1024 && p <= 65535 }

// webPortAnswers: something already listens on 127.0.0.1:port. Asked before listening, because on
// macOS a listener on the wildcard address does not stop another on 127.0.0.1 at the same port,
// and the page must never sit beside a port another user's process owns.
var webPortAnswers = func(port int) bool {
	c, err := net.DialTimeout("tcp4", "127.0.0.1:"+strconv.Itoa(port), 300*time.Millisecond)
	if err != nil {
		return false
	}
	_ = c.Close()
	return true
}

// webPortTaken: the port is held by a program that is not this Partyline's page.
type webPortTaken struct{ port int }

func (e *webPortTaken) Error() string {
	return fmt.Sprintf("port %d is taken by another program, so the web page is not served; run `ptln web --port N` to choose another", e.port)
}

func webBlockedPath() string { return filepath.Join(usageDir(), "page-blocked") }

// webPortBlocked is the port the page could not have because another program held it, 0 when none.
func webPortBlocked() int {
	b, err := os.ReadFile(webBlockedPath())
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(strings.TrimSpace(string(b)))
	return n
}

func webSetBlocked(port int) {
	if port == 0 {
		_ = os.Remove(webBlockedPath())
		return
	}
	_ = os.MkdirAll(usageDir(), 0o700)
	_ = os.WriteFile(webBlockedPath(), []byte(strconv.Itoa(port)+"\n"), 0o600)
}

// webListen listens on the wanted port. A port chosen for the first time is kept in the settings.
// It is called with the page lock held (webLock), so no other page of this person is choosing.
func webListen() (ln net.Listener, port int, err error) {
	port, kept := webPortWanted()
	if webPortAnswers(port) {
		webSetBlocked(port)
		return nil, port, &webPortTaken{port}
	}
	if ln, err = net.Listen("tcp4", "127.0.0.1:"+strconv.Itoa(port)); err != nil {
		webSetBlocked(port)
		return nil, port, &webPortTaken{port}
	}
	webSetBlocked(0)
	if !kept {
		_ = webPortKeep(port) // unsaved, it is chosen again next time: no reason to stop here
	}
	return ln, port, nil
}

// webSetPort is `ptln web --port N`: keep N as web_port, refusing a port another program holds.
func webSetPort(port int) error {
	if !webPortValid(port) {
		return fmt.Errorf("--port must be from 1024 to 65535")
	}
	if live, ok := liveLocalPage(); webPortAnswers(port) && !(ok && live == strconv.Itoa(port)) {
		return &webPortTaken{port}
	}
	if err := webPortKeep(port); err != nil {
		return err
	}
	webSetBlocked(0)
	return nil
}

// webPortKeep writes web_port into the settings, leaving everything else in them as it is.
func webPortKeep(port int) error {
	return withSettingsLock(func() error {
		s, err := loadSettings()
		if err != nil {
			return err
		}
		s.WebPort = &port
		return writeSettings(s)
	})
}
