package mailbox

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
)

func TestExactFieldNames(t *testing.T) {
	base := `[{"v":1,"conversation":"chat","id":"x","rev":0,"at":"x","kind":"chat","text":"x"`
	for _, extra := range []string{`,"Text":"replacement"`, `,"Engine":"codex"`, `,"extra":true`,
		`,"part":{"index":1,"total":2,"sha256":"` + strings.Repeat("0", 64) + `","Index":2}`,
		`,"part":{"index":1,"total":2,"sha256":"` + strings.Repeat("0", 64) + `","Total":3}`,
		`,"part":{"index":1,"total":2,"sha256":"` + strings.Repeat("0", 64) + `","SHA256":"replacement"}`} {
		if _, err := decode([]byte(base + extra + `}]`)); err == nil {
			t.Fatal("accepted case alias or unknown field")
		}
	}
}

func TestGapRequiredFields(t *testing.T) {
	gap := Message{V: 1, Conversation: "chat", ID: "gap-1", At: "time", Kind: "gap", Text: ""}
	b, err := encode([]Message{gap})
	if err != nil {
		t.Fatal(err)
	}
	var rows []map[string]json.RawMessage
	if err := json.Unmarshal(b, &rows); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"v", "conversation", "id", "rev", "at", "kind", "text"} {
		saved := rows[0][key]
		delete(rows[0], key)
		incomplete, _ := json.Marshal(rows)
		if _, err := decode(incomplete); err == nil {
			t.Fatalf("accepted gap missing %s", key)
		}
		rows[0][key] = saved
	}
}

func TestBOMStringsAndParts(t *testing.T) {
	c, m, p := config(t, vectors(t)[0])
	message := Message{V: 1, Conversation: "\ufeffchat", ID: "\ufeffid", At: "\ufefftime", Kind: "chat", Engine: "\ufeffengine", Title: "\ufefftitle", Text: "\ufefftext"}
	wire, err := Seal(c, m, p.Public, []Message{message})
	if err != nil {
		t.Fatal(err)
	}
	got, err := Open(c, p, m.Public, wire)
	if err != nil || !reflect.DeepEqual(got, []Message{message}) {
		t.Fatal("BOM roundtrip failed", err)
	}
	var parts []Message
	for _, v := range vectors(t) {
		if strings.HasPrefix(v.Name, "bom-part-") {
			parts = append(parts, v.Messages[0])
		}
	}
	joined, err := Join(parts)
	if err != nil || joined.Text != "first \ufefflast" {
		t.Fatal("BOM part join failed", err)
	}
}
