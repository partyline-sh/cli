package main

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"sync"
	"time"
)

// What waits for the person, on the web page, and deciding it there: the same words as the
// approval popup (gateScreenFor) and the same decision functions (gateLiveActions), with the
// popup's protections in a form a browser can carry.
//
//   - Who decides: only a browser signed in with a link minted outside an engine (web_login.go,
//     localpage_live.go). `ptln web --print` run by an agent signs a browser in to view only, and
//     the routes below refuse it here, whatever its page shows.
//   - Each decision takes a fresh four-digit code the server issues for that one decision, loop and
//     choice: valid webCodeLife, used once, typed back by the person. A wrong one counts toward the
//     popup's per-loop lockout (gateRunMiss).
//   - Only this machine's own page: a request carrying a proxy's headers, which is how the relay or
//     a phone would arrive, is refused. The phone has its own paired flow.

// webCodeLife is how long a code the page shows may wait to be typed.
const webCodeLife = 2 * time.Minute

// webDecideNote is what a view-only browser is told, on each button and in each refusal.
const webDecideNote = "Sign in with ctrl-\\ W to decide here"

// webActions are the choices the page can make; reject needs a note and stays in the popup.
var webActions = []string{"approve", "dismiss", "fix", "stop", "reverse"}

// Variables so tests give their own: the decisions, the code, the clock.
var (
	webGateActions = gateLiveActions
	webGateCode    = gateCode
	webNow         = time.Now
)

type webPending struct {
	code, target string
	revision     int
	until        time.Time
}

// webCodes holds the codes issued and not yet used, by sign-in, loop, choice and finding.
var webCodes = struct {
	sync.Mutex
	m map[string]webPending
}{m: map[string]webPending{}}

// webDecideMu makes one web decision at a time: the confirmation method and sign-in a decision's
// provenance records are package state, as the popup's are.
var webDecideMu sync.Mutex

func webCodeKey(session, loop, choice, finding string) string {
	return session + "|" + loop + "|" + choice + "|" + finding
}

// webItem is one waiting item as the page draws it: the popup's screen and where it is in the list.
type webItem struct {
	*gateScreen
	Position string `json:"position"`
}

func loopDecideRoutes(p *localPage) {
	p.read("/api/loops/waiting", func(w http.ResponseWriter, r *http.Request) {
		signed := p.webSession(r)
		items := []webItem{}
		act := webGateActions()
		runs := loopWaitingRuns()
		for i, run := range runs {
			if s := gateInfoFor(run, act.tab(run)).screen; s != nil {
				items = append(items, webItem{s, fmt.Sprintf("%d of %d waiting", i+1, len(runs))})
			}
		}
		out := map[string]any{"decide": signed.decide, "actions": webActions, "items": items}
		if !signed.decide {
			out["note"] = webDecideNote
		}
		controlJSON(w, out)
	})
	p.change("/api/loops/code", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Loop, Choice, Finding string
			Revision              int
		}
		signed, ok := webMayDecide(p, w, r, &req)
		if !ok {
			return
		}
		run, screen, choice, msg := webOffered(req.Loop, req.Choice, req.Finding)
		switch {
		case msg != "":
			http.Error(w, msg, http.StatusConflict)
			return
		case req.Revision != run.Revision:
			http.Error(w, "The brief changed since the page showed it; nothing was decided. Read it again.", http.StatusConflict)
			return
		}
		if d := gateRunLockedFor(run); d > 0 {
			http.Error(w, webLockedText(run, d), http.StatusTooManyRequests)
			return
		}
		code := webGateCode()
		webCodes.Lock()
		webCodes.m[webCodeKey(signed.id, run.ID, req.Choice, screen.Finding)] = webPending{code: code, target: choice.Target, revision: run.Revision, until: webNow().Add(webCodeLife)}
		webCodes.Unlock()
		controlJSON(w, map[string]any{"code": code, "seconds": int(webCodeLife / time.Second), "label": webLabel(req.Choice, run, screen, choice)})
	})
	p.change("/api/loops/decide", func(w http.ResponseWriter, r *http.Request) {
		var req struct{ Loop, Choice, Finding, Code string }
		signed, ok := webMayDecide(p, w, r, &req)
		if !ok {
			return
		}
		key := webCodeKey(signed.id, req.Loop, req.Choice, req.Finding)
		webCodes.Lock()
		pending, found := webCodes.m[key]
		delete(webCodes.m, key) // one use, right or wrong
		webCodes.Unlock()
		if !found {
			http.Error(w, "No code is waiting for this choice; press it again for a new one. Nothing was decided.", http.StatusConflict)
			return
		}
		if webNow().After(pending.until) {
			http.Error(w, "The code expired; press the choice again for a new one. Nothing was decided.", http.StatusConflict)
			return
		}
		run, err := loadLoopRun(req.Loop)
		if err != nil {
			http.Error(w, "No such loop", http.StatusNotFound)
			return
		}
		if d := gateRunLockedFor(run); d > 0 {
			http.Error(w, webLockedText(run, d), http.StatusTooManyRequests)
			return
		}
		if !same(req.Code, pending.code) {
			gateRunMiss(run)
			msg := "The code did not match; nothing was decided."
			if d := gateRunLockedFor(run); d > 0 {
				msg += " " + webLockedText(run, d)
			}
			http.Error(w, msg, http.StatusForbidden)
			return
		}
		// What the person was shown: the decision functions refuse a brief revised since.
		run.Revision = pending.revision
		done, err := webDecide(run, req.Choice, req.Finding, pending.target, signed.id)
		if err != nil {
			http.Error(w, "Failed: "+err.Error(), http.StatusConflict)
			return
		}
		_ = os.Remove(loopFile(run.ID, "gate-misses.json")) // as the popup: a confirmed decision clears earlier typos
		controlJSON(w, map[string]string{"done": done})
	})
}

// webDecide makes the decision through the popup's own functions, recording that it came from the
// web page and which sign-in made it.
func webDecide(run *loopRun, choice, finding, target, session string) (string, error) {
	webDecideMu.Lock()
	defer webDecideMu.Unlock()
	gateConfirmMethod, gateWebSession = "web", session
	defer func() { gateConfirmMethod, gateWebSession = "none", "" }()
	act := webGateActions()
	var err error
	what := ""
	switch choice {
	case "approve":
		err, what = act.approve(run), "approved"
	case "dismiss", "fix":
		err, what = act.decide(run, finding, choice), map[string]string{"dismiss": "dismissed", "fix": "fix"}[choice]
	case "stop":
		err, what = act.stop(run), "stopped"
	case "reverse":
		_, err = act.reverse(run, target)
		what = "reversed " + termSafe(target) + ": it waits for you with the batch's other disputes;"
	default:
		return "", fmt.Errorf("%s is not a choice the page can make", choice)
	}
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%s loop %s", what, termSafe(run.ID)), nil
}

// webMayDecide reads the request and refuses one the page may not decide: from the relay or a
// phone, or from a browser signed in to view only.
func webMayDecide(p *localPage, w http.ResponseWriter, r *http.Request, req any) (webSignedIn, bool) {
	if webRelayed(r) {
		http.Error(w, "Refused: decisions are made on this machine's own page, not through the relay or from a phone; the phone has its own paired flow.", http.StatusForbidden)
		return webSignedIn{}, false
	}
	signed := p.webSession(r)
	if !signed.decide {
		http.Error(w, "Refused: this browser was signed in with a link an agent could make, so it can view but not decide. "+webDecideNote+".", http.StatusForbidden)
		return signed, false
	}
	return signed, controlInput(w, r, req)
}

// webRelayed: the request came through a proxy, or not from this machine's loopback.
func webRelayed(r *http.Request) bool {
	for _, h := range []string{"Forwarded", "X-Forwarded-For", "X-Forwarded-Host", "X-Forwarded-Proto", "X-Real-Ip", "Via", "Cf-Connecting-Ip"} {
		if r.Header.Get(h) != "" {
			return true
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	ip := net.ParseIP(host)
	return err != nil || ip == nil || !ip.IsLoopback()
}

// webOffered finds the choice on loop's screen as it stands now: a choice no longer offered (the
// item was decided elsewhere, or moved on) is refused before any code is issued.
func webOffered(loop, action, finding string) (*loopRun, *gateScreen, gateChoice, string) {
	stale := "That choice is no longer offered; the page shows what waits now. Nothing was decided."
	if !loopIDPattern.MatchString(loop) {
		return nil, nil, gateChoice{}, stale
	}
	run, err := loadLoopRun(loop)
	if err != nil || !loopWaiting(run) {
		return nil, nil, gateChoice{}, stale
	}
	screen := gateInfoFor(run, webGateActions().tab(run)).screen
	if screen == nil || finding != screen.Finding {
		return nil, nil, gateChoice{}, stale
	}
	allowed := false
	for _, a := range webActions {
		allowed = allowed || a == action
	}
	for _, c := range append(append([]gateChoice{}, screen.Choices...), screen.Footer...) {
		if allowed && c.Action == action {
			return run, screen, c, ""
		}
	}
	return nil, nil, gateChoice{}, stale
}

// webLabel is what the code confirms, as the popup words it.
func webLabel(action string, run *loopRun, screen *gateScreen, c gateChoice) string {
	switch action {
	case "dismiss", "fix":
		return fmt.Sprintf("%s %s on loop %s", action, screen.Finding, termSafe(run.ID))
	case "reverse":
		return "reverse the arbiter's dismiss of " + termSafe(c.Target)
	}
	return action + " loop " + termSafe(run.ID)
}

// webLockedText is the popup's lockout message.
func webLockedText(run *loopRun, d time.Duration) string {
	return fmt.Sprintf("Too many wrong codes for this loop; try again in %s. If they were not yours, something else is entering codes; if they were, deleting %s clears the count.", d, loopFile(run.ID, "gate-misses.json"))
}
