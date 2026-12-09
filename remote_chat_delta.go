package main

import (
	"encoding/json"

	"partyline.sh/partyline/internal/remote"
)

// chatCursors holds, per phone, the newest chat message it said it has. It moves only when the
// phone reports again, so a delta lost in transit is sent again in the next one.
type chatCursors map[string]int

func (c chatCursors) command(route string, m remote.Message) remote.Message {
	if err := remoteRequestAccess(m); err != nil {
		return remoteAccessResult(route, m, err)
	}
	result := remote.Message{Type: "input_result", ID: m.ID, Status: "refused"}
	var data struct {
		Seq int `json:"seq"`
	}
	raw, _ := json.Marshal(m.Data)
	if m.ID == "" || len(m.ID) > 128 || json.Unmarshal(raw, &data) != nil || data.Seq < 0 {
		result.Reason = "invalid cursor"
		return result
	}
	c[route] = data.Seq
	result.Status = "ok"
	return result
}

// chatSnapshotFor sends only the messages after the phone's cursor when the recent tail still
// reaches back to it. Otherwise (no cursor, too far behind, or the chat started over) it sends
// the whole tail, as older phones always get.
func chatSnapshotFor(after int, room chatRoom, tail []chatMessage) map[string]any {
	if after > 0 && len(tail) > 0 {
		first, last := tail[0].Seq, tail[len(tail)-1].Seq
		if first > 0 && first <= after+1 && after <= last {
			newer := []chatMessage{}
			for _, m := range tail {
				if m.Seq > after {
					newer = append(newer, m)
				}
			}
			return map[string]any{"room": room, "messages": newer, "mode": "delta", "after": after}
		}
	}
	return map[string]any{"room": room, "messages": tail, "mode": "full"}
}
