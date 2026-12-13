package main

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	termansi "github.com/charmbracelet/x/ansi"
	"partyline.sh/partyline/internal/remote"
	"partyline.sh/partyline/internal/terminalstream"
	"partyline.sh/partyline/internal/theme"
)

type remoteChannel struct {
	peers       map[string]*remote.Peer
	pending     map[string][]byte
	ended       map[string][]byte
	count       int
	last        time.Time
	cursor      int
	inputs      *remoteInputStore
	live        liveStore
	term        *terminalstream.Manager
	termEvents  <-chan terminalstream.Event
	termEnded   map[string]bool // attachments already told their terminal is no longer included
	policy      *string         // the included list as of the last batch
	termACL     terminalPhoneCache
	transcripts transcriptPeers
	chatCursors chatCursors
}

func newRemoteChannel() *remoteChannel {
	return &remoteChannel{peers: map[string]*remote.Peer{}, pending: map[string][]byte{}, ended: map[string][]byte{}, inputs: processRemoteInputs, transcripts: transcriptPeers{}, chatCursors: chatCursors{}}
}
func (c *remoteChannel) drop(route string) {
	if c.term != nil {
		c.term.Drop(route)
	}
	processUploads.cancelAll(route) // an upload does not outlive its session
	processResizes.releaseAll(route)
	c.live.end(route, "disconnect")
	delete(c.peers, route)
	delete(c.pending, route)
	delete(c.ended, route)
	delete(c.transcripts, route)
}
func (c *remoteChannel) receive(route string, b []byte, now time.Time) error {
	phones, err := remotePhones()
	if err != nil {
		return err
	}
	var phone *remotePhone
	for i := range phones {
		if phones[i].ID == route {
			phone = &phones[i]
			break
		}
	}
	if phone == nil {
		c.drop(route)
		return errors.New("unknown phone")
	}
	if p := c.peers[route]; p != nil {
		previousDetection := p.DetectAgents
		err = p.Read(b, now)
		if err == nil && p.DetectAgents && !previousDetection {
			if data, e := remoteSnapshotForPeer("sessions", "focus", true); e == nil {
				p.Queue(remote.Message{Type: "sessions", Data: data})
			}
		}
		if err != nil {
			// Use the existing send cipher so the terminal notice preserves nonce order.
			plain, _ := json.Marshal([]remote.Message{{Type: "bye", Reason: err.Error()}})
			wire, sendErr := p.Send.Encrypt(nil, nil, plain)
			c.drop(route)
			if sendErr == nil {
				c.ended[route] = wire
			}
		}
		return err
	}
	key, err := pairStatic()
	if err != nil {
		return err
	}
	h, err := remote.NewNoise(remote.NoiseConfig{Pattern: "KK", Static: key, PeerStatic: phone.Static})
	if err != nil {
		return err
	}
	if _, _, _, err = h.ReadMessage(nil, b); err != nil {
		return err
	}
	reply, receive, send, err := h.WriteMessage(nil, nil)
	if err != nil {
		return err
	}
	delete(c.ended, route)
	delete(c.chatCursors, route) // a new connection reports its own cursor
	c.pending[route] = reply
	p := remote.NewPeer(send, receive)
	p.TopicAccess = func(topic string) error { return remoteLogRefusal(route, remoteTopicAccess(topic)) }
	p.ResultAccess = func(request, result remote.Message) error {
		switch request.Type {
		case "terminal_close", "session_close", "term_close":
			return nil // the answer says only that it was closed, and its grant may have ended with it
		}
		if request.Type != "" {
			return remoteLogRefusal(route, remoteRequestAccess(request))
		}
		if remoteSessionPane.MatchString(result.Pane) {
			return remoteLogRefusal(route, remotePaneAccess(result.Pane))
		}
		return nil
	}
	p.Command = func(m remote.Message, now time.Time) remote.Message {
		if m.Type == "push_info" || m.Type == "push_set" {
			return remotePushCommand(route, p.Mailbox, m)
		}
		if m.Type == "delivery_set" || m.Type == "delivery_mute" {
			return remoteDeliveryCommand(route, p.Mailbox, m)
		}
		if strings.HasPrefix(m.Type, "term_") {
			return c.terminalCommand(route, m)
		}
		if strings.HasPrefix(m.Type, "live_") {
			return c.live.command(route, m, now)
		}
		if m.Type == "transcript_cursor" || m.Type == "transcript_page" {
			return c.transcripts.command(route, p.DetectAgents, m)
		}
		if m.Type == "chat_cursor" {
			return c.chatCursors.command(route, m)
		}
		return c.inputs.handleAsync(route, m, now)
	}
	c.peers[route] = p
	host, _ := os.Hostname()
	p.Queue(remote.Message{Type: "hello", Data: map[string]any{"version": 1, "hostname": host, "ptlnVersion": version, "relay": remoteRelayMetadata(), "capabilities": []string{"chat_reactions", "chat_delta", "sessions", "sub", "out", "board", "contractors", "chat", "gates", "input", "chat_send", "chat_limit", "transcript", "uploads", "terminal_resize", "shell_open", "session_manager", "terminal_history", "terminal_controls", "loop_controls", "loop_edit", "jobs", "input_feedback", "live_terminal", "term_stream", "detected_agents", "transcript_index", "mailbox"}}})
	p.Queue(remote.Message{Type: "budget", Data: map[string]any{"count": c.count, "intervalMs": remote.Interval(c.count).Milliseconds(), "summaries": c.count < 80000}})
	for _, topic := range []string{"sessions", "gates"} {
		data, e := remoteSnapshotForPeer(topic, "focus", p.DetectAgents)
		if e == nil {
			p.Queue(remote.Message{Type: topic, Data: data})
		}
	}
	return nil
}
func (c *remoteChannel) setBudget(count int) {
	if count < 0 {
		return
	}
	c.count = count
	for _, p := range c.peers {
		p.Queue(remote.Message{Type: "budget", Data: map[string]any{"count": count, "intervalMs": remote.Interval(count).Milliseconds(), "summaries": count < 80000}})
	}
}

// drainInterval paces the remaining pieces of a fragmented batch on a self-hosted relay. The
// half-second window exists for the hosted relay's daily message limit; a self-hosted relay has
// none, so a 150 KB batch should take a fraction of a second, not six.
const drainInterval = 25 * time.Millisecond

// draining reports whether a self-hosted relay still has pieces of a batch to send.
func (c *remoteChannel) draining() bool {
	if !c.live.fast || c.count >= 50000 {
		return false
	}
	for _, p := range c.peers {
		if p.Backlog() > 0 {
			return true
		}
	}
	return false
}

// interval is the shortest wait before the next batch.
func (c *remoteChannel) interval(now time.Time) time.Duration {
	if c.draining() {
		return drainInterval
	}
	return c.live.interval(now, c.count)
}

func (c *remoteChannel) batch(now time.Time) ([]byte, error) {
	processResizes.tick(now)
	if !c.last.IsZero() && now.Sub(c.last) < c.interval(now) {
		return nil, nil
	}
	// Re-read the projection each window: revoke runs in a different process.
	phones, err := remotePhones()
	if err != nil {
		return nil, err
	}
	allowed := map[string]bool{}
	for _, p := range phones {
		allowed[p.ID] = true
	}
	// Turning access off happens in another process and must reach what is already queued here,
	// which no new request from the phone would re-check. The list is read before every
	// transmission; when it differs from the one everything queued was admitted under, each
	// peer's subscriptions, queued output and results are decided again (remote.Peer.Enforce).
	// With an unreadable list nothing is sent.
	settings, err := loadSettings()
	if err != nil {
		return nil, nil
	}
	policy := strings.Join(settings.RemoteIncluded, "\n") + "\x00" + boundaryStamp() // a declaration re-decides too
	if c.policy != nil && *c.policy != policy {
		for route, p := range c.peers {
			p.Enforce()
			delete(c.transcripts, route) // its queued delta was dropped: the next one is complete
			c.live.forget(route)         // so was its queued screen: the next one is sent whole
			for _, topic := range []string{"sessions", "gates"} {
				if data, e := remoteSnapshotForPeer(topic, "focus", p.DetectAgents); e == nil {
					p.Queue(remote.Message{Type: topic, Data: data})
				}
			}
		}
	}
	if c.policy != nil && *c.policy != policy && c.term != nil {
		go c.term.Recheck() // an idle phone terminal is not waiting on any frame; its events are read elsewhere
	}
	c.policy = &policy
	entries := map[[16]byte][]byte{}
	size := 17
	routes := make([]string, 0, len(c.peers))
	for route := range c.peers {
		routes = append(routes, route)
	}
	for route := range c.ended {
		routes = append(routes, route)
	}
	sort.Strings(routes)
	if len(routes) > 0 {
		n := c.cursor % len(routes)
		routes = append(routes[n:], routes[:n]...)
		c.cursor++
	}
	for _, route := range routes {
		p := c.peers[route]
		if !allowed[route] {
			c.drop(route)
			continue
		}
		b := c.ended[route]
		if b == nil {
			b = c.pending[route]
		}
		if b == nil {
			p.QueueControl(c.inputs.drain(route)...)
			if screen := c.live.collect(route, now, c.count); screen != nil {
				p.Queue(*screen)
			}
			if err = p.Collect(now, c.count, func(topic, mode string) (any, error) {
				if p.TranscriptIndex && strings.HasPrefix(topic, "transcript:") {
					return c.transcripts.snapshot(route, topic, p.DetectAgents)
				}
				if p.ChatDelta && topic == "chat" {
					return chatSnapshotFor(c.chatCursors[route], loadChatRoom(), remoteChatTail(chatForOthers(readChat()))), nil
				}
				data, err := remoteSnapshotForPeer(topic, mode, p.DetectAgents)
				return data, remoteLogRefusal(route, err)
			}); err != nil {
				return nil, err
			}
			// Bound each peer before encryption so a postponed peer keeps its nonce.
			// Flush is called only when this complete transport message can fit.
			if err = p.Prepare(); err != nil {
				c.drop(route)
				continue
			}
			if size+20+p.Size() > 65552 {
				continue
			}
			b, err = p.Flush()
			if err != nil {
				c.drop(route)
				continue
			}
		}
		if len(b) == 0 {
			continue
		}
		if size+20+len(b) > 65552 {
			continue
		}
		raw, e := hex.DecodeString(route)
		if e != nil || len(raw) != 16 {
			continue
		}
		var id [16]byte
		copy(id[:], raw)
		entries[id] = b
		size += 20 + len(b)
		delete(c.pending, route)
		delete(c.ended, route)
	}
	if len(entries) == 0 {
		return nil, nil
	}
	c.last = now
	return remote.Batch(entries), nil
}
func remoteSnapshot(topic, mode string) (any, error) {
	if !remoteSessionPane.MatchString(topic) {
		if err := remoteTopicAccess(topic); err != nil {
			return nil, err
		}
	}
	if strings.HasPrefix(topic, "transcript:") {
		return remoteTranscript(topic)
	}
	switch topic {
	case "jobs":
		return remoteJobsSnapshot()
	case "board":
		rows, withheld := []map[string]any{}, remoteWithheld{}
		for _, r := range tabRows(time.Now()) {
			if !withheld.run(r.RunID, r.BatchID) {
				rows = append(rows, remoteBoardRow(r))
			}
		}
		return rows, nil
	case "contractors":
		// Never export contractor Env/Argv: these may contain credentials.
		rows, withheld := []map[string]any{}, remoteWithheld{}
		for _, c := range loadContractors() {
			if remoteContractorAccess(c, "contractors") != nil || withheld.repo(c.Dir) || c.Loop != "" && withheld.run(c.Loop, "") {
				continue
			}
			rows = append(rows, map[string]any{"id": c.ID, "parent": c.Parent, "role": c.Role, "engine": c.Engine, "title": c.Title, "state": c.State, "result": c.Result, "window": c.Window})
		}
		return rows, nil
	case "chat":
		return map[string]any{"room": loadChatRoom(), "messages": remoteChatTail(chatForOthers(readChat()))}, nil
	case "gates":
		rows, withheld := []map[string]any{}, remoteWithheld{}
		for _, r := range loopRuns() {
			if loopWaiting(r) && !withheld.repo(r.Repo) {
				rows = append(rows, map[string]any{"id": r.ID, "kind": r.State, "revision": r.Revision, "title": tabTitle(r)})
			}
		}
		return rows, nil
	case "sessions":
		rows := []map[string]string{}
		inventory := remoteSessionInventory()
		policy, policyErr := loadSettings()
		if policyErr != nil {
			return rows, nil
		}
		included := map[string]bool{}
		for _, id := range policy.RemoteIncluded {
			included[id] = true
		}
		// Only included rows reach the watcher's samples: a session that is not included loses them.
		watched := loadWatcherState().Activity
		for _, row := range inventory {
			id := remoteRowID(row)
			allowed := id != "" && remoteRowEvidence(row) == nil && included[id] && remoteRowBoundary(row) == nil
			if row["session"] == contractorSession() {
				allowed = remoteRowAccess(row) == nil
			}
			if allowed {
				remoteSessionActivity(row, watched)
				if remotePaneID(row["pane"]) == remotePaneIDFromRow(row) {
					if c, err := remoteContractorForPane(row); row["session"] == contractorSession() && err == nil {
						row["title"] = c.ID // a contractor's own record names it
					}
					transcriptCapability(row)
					delete(row, "folder") // for the computer's listing only
					delete(row, "started")
					delete(row, "moved")
					rows = append(rows, row)
				}
			}
		}
		return rows, nil
	}
	identity, err := remoteScreenIdentity(topic)
	if err != nil {
		return nil, err
	}
	out, err := tmuxCmd("capture-pane", "-e", "-p", "-t", topic).Output()
	if err != nil {
		return nil, err
	}
	if err := remoteCaptureUnchanged(topic, identity); err != nil {
		return nil, err
	}
	if mode == "summary" {
		lines := strings.Split(strings.TrimRight(string(out), "\n"), "\n")
		a := screenActivity(screenBottom(termansi.Strip(string(out)), 15))
		return map[string]string{"lastLine": termansi.Strip(lines[len(lines)-1]), "state": a.State, "glyph": remoteStateGlyph(a.State)}, nil
	}
	return string(out), nil
}

func remoteStateGlyph(state string) string {
	switch state {
	case "working":
		return theme.Working.Glyph()
	case "approval":
		return theme.NeedsYou.Glyph()
	default:
		return theme.Idle.Glyph()
	}
}

// remoteBoardRow is a Loops card for the phone. The column goes by its name ("In review"), as the
// board shows it: its number is the board's internal order, which a phone cannot interpret.
func remoteBoardRow(r tabRow) map[string]any {
	if r.RunID == "" && r.PlanStep > 0 && loopIDPattern.MatchString(r.BatchID) {
		r.RunID = fmt.Sprintf("plan-%s-%d", r.BatchID, r.PlanStep)
	}
	return map[string]any{"editable": r.Section == tabNeedsYou || r.Section == tabPlanned, "id": r.RunID, "section": tabSectionNames[r.Section], "repo": r.Repo, "title": r.Title, "state": r.State, "batch": r.Batch, "batchId": r.BatchID, "detail": r.Detail, "watch": r.Watch, "round": r.Round, "openP1": r.OpenP1, "dispute": r.Dispute, "reset": r.Reset, "chips": r.Chips, "pr": r.PR, "prState": r.PRState, "ci": r.CI, "builder": r.Builder}
}

// remoteChatTail is the end of the room a phone gets: at most 100 messages and 40 KB encoded. The
// whole history (800 KB on a busy machine) went out as dozens of 12 KB fragments, half a second
// apart, and every new message queued it again: a phone's chat, input results and pane snapshots
// waited behind it for ever.
func remoteChatTail(msgs []chatMessage) []chatMessage {
	const maxMessages, maxBytes = 100, 40 << 10
	start, size := len(msgs), 0
	for start > 0 && len(msgs)-start < maxMessages {
		b, _ := json.Marshal(msgs[start-1])
		if size+len(b) > maxBytes && start < len(msgs) {
			break
		}
		size += len(b)
		start--
	}
	return msgs[start:]
}
