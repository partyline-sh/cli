package mailbox

import (
	"database/sql"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A delivery carries the origin its message was queued with to the decision, and to nothing
// else: it is not in the sealed message. A store made before deliveries had an origin is opened
// as it is, and its queued deliveries have none.
func TestDeliveryCarriesItsOriginToTheDecision(t *testing.T) {
	dir := t.TempDir()
	must(t, os.Chmod(dir, 0700))
	old, err := sql.Open("sqlite", "file:"+filepath.Join(dir, "outbox.sqlite"))
	must(t, err)
	// The schema as it was: deliveries without the column, with one delivery queued.
	_, err = old.Exec(strings.Replace(outboxSchema, " origin TEXT NOT NULL DEFAULT '',", "", 1) + `;
INSERT INTO phones VALUES('phone','00000000000000000001','00000000000000000000');
INSERT INTO messages VALUES('codex:A','A1',1,x'00');
INSERT INTO deliveries(phone,seq,conversation,id,rev,body) VALUES('phone','00000000000000000001','codex:A','A1',1,'{}');`)
	must(t, err)
	must(t, old.Close())
	must(t, os.Chmod(filepath.Join(dir, "outbox.sqlite"), 0600))

	o := NewOutbox(dir)
	defer o.Close()
	asked := map[string]string{}
	o.Included = func(conversation, origin string) (bool, error) {
		asked[conversation] = origin
		return origin != "/work/inside", nil
	}
	m := revokeMessage("B1")
	m.Origin = "/work/inside"
	n := revokeMessage("C1")
	n.Origin = "/work/outside"
	must(t, o.Queue([]Message{m, n}, []Recipient{{Route: "phone", Mailbox: true, Enabled: true}}, nil))
	r, err := o.Revoke()
	must(t, err)
	if r != (Revoked{Removed: 1}) || asked["codex:A"] != "" || asked["codex:B"] != "/work/inside" || asked["codex:C"] != "/work/outside" {
		t.Fatal(r, asked)
	}
	var body string
	must(t, o.db.QueryRow("SELECT body FROM deliveries WHERE conversation='codex:C'").Scan(&body))
	if strings.Contains(body, "/work") || strings.Contains(strings.ToLower(body), "origin") {
		t.Fatal("the origin is in what will be sealed:", body)
	}
}
