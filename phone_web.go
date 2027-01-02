package main

import (
	"bytes"
	"net"
	"net/http"
	"net/netip"
	"slices"
	"strings"
)

// The phone switches for loops, jobs and chat on the local page: a strip at the top of the Loops
// and Jobs pages (localpage/phonestrip.js), the chat switch under the loops one, as the web has no
// chat page. A change runs `ptln remote access on|off` (remoteAccess) and answers with what it said
// or why it refused, so the page and the command cannot differ. As ⇧P on the Loops and Jobs
// screens (screen_phone.go), it is the person's, at this computer: a request that arrived through
// the relay or for the phone is refused (phoneWebRefused).

// phoneWebSwitches is every switch the page can change.
var phoneWebSwitches = []string{"loops", "jobs", "chat"}

func phoneWebRoutes(p *localPage) {
	p.read("/api/phone", func(w http.ResponseWriter, r *http.Request) {
		if phoneWebRefused(w, r) {
			return
		}
		controlJSON(w, phoneWebState(""))
	})
	p.change("/api/phone/switch", func(w http.ResponseWriter, r *http.Request) {
		if phoneWebRefused(w, r) {
			return
		}
		var req struct {
			Switch string
			On     bool
		}
		// Changing what the phone may see is a decision like approving a loop: an agent can mint
		// a view-only sign-in with `ptln web --print`, so only a ctrl-\ W sign-in may switch.
		if _, ok := webMayDecide(p, w, r, &req); !ok {
			return
		}
		if !slices.Contains(phoneWebSwitches, req.Switch) {
			http.Error(w, "unknown switch: loops, jobs or chat", http.StatusBadRequest)
			return
		}
		verb := "off"
		if req.On {
			verb = "on"
		}
		var out bytes.Buffer
		if err := remoteAccess([]string{verb, req.Switch}, &out); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		controlJSON(w, phoneWebState(strings.Join(strings.Fields(out.String()), " ")))
	})
}

// phoneWebState is each switch as it is now, whether a phone is paired, and what a change said.
func phoneWebState(text string) map[string]any {
	state := map[string]any{"text": text}
	for _, id := range phoneWebSwitches {
		state[id] = screenPhoneOn(id)
	}
	phones, err := remotePhones()
	state["paired"] = err == nil && len(phones) > 0
	return state
}

// phoneWebRefused answers a request that did not come from a browser on this computer. The page
// listens on loopback only (localpage.go); one passed on by a proxy, as the relay or anything
// forwarding for the phone would, carries a forwarding header or comes from another address.
func phoneWebRefused(w http.ResponseWriter, r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	ip, perr := netip.ParseAddr(host)
	refused := err != nil || perr != nil || !ip.Unmap().IsLoopback()
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Real-Ip", "Via", "Cf-Connecting-Ip"} {
		refused = refused || len(r.Header.Values(h)) > 0
	}
	if refused {
		http.Error(w, "refused: phone access is changed only at this computer, never through the relay or from the phone; inspect with ptln remote access", http.StatusForbidden)
	}
	return refused
}
