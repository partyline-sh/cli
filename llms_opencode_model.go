package main

import "database/sql"

// The model an opencode session is on, read from opencode's own store beside the session list
// (llms_sqlite_sessions.go), through the same read-only query. It is the one reader of the
// model in that store.
//
// opencode 1 wrote each message to `message`, with providerID and modelID in its data. opencode 2
// writes to `session_message` (type 'assistant', data.model.providerID and data.model.id) under
// `session_v2`, and leaves the older tables where they were. Both are asked and the newer answer
// wins. A store that is absent, locked or of a shape not known yields "": not known.

// opencodeSessionModel is the full id ("provider/model") on the newest assistant message of the
// session id, or, with no id, of the sessions opencode recorded in dir: a session partyline
// started fresh reports no id (session_model_store.go), and its folder is what is known of it.
func opencodeSessionModel(home, id, dir string) string {
	model, at := "", int64(-1)
	for _, query := range []string{
		`SELECT json_extract(m.data, '$.model.providerID'), json_extract(m.data, '$.model.id'), m.time_created
		 FROM session_message m JOIN session_v2 s ON s.id = m.session_id
		 WHERE m.type = 'assistant' AND ((?1 <> '' AND s.id = ?1) OR (?1 = '' AND s.directory = ?2))
		 ORDER BY m.time_created DESC, m.seq DESC LIMIT 1`,
		`SELECT json_extract(m.data, '$.providerID'), json_extract(m.data, '$.modelID'), m.time_created
		 FROM message m JOIN session s ON s.id = m.session_id
		 WHERE json_extract(m.data, '$.role') = 'assistant' AND ((?1 <> '' AND s.id = ?1) OR (?1 = '' AND s.directory = ?2))
		 ORDER BY m.time_created DESC, m.id DESC LIMIT 1`,
	} {
		sqliteQuery(opencodeDB(home), query, func(r *sql.Rows) error {
			var provider, name sql.NullString
			var created int64
			if err := r.Scan(&provider, &name, &created); err != nil {
				return err
			}
			if name.String != "" && created > at {
				model, at = name.String, created
				if provider.String != "" {
					model = provider.String + "/" + name.String
				}
			}
			return nil
		}, id, dir)
	}
	return model
}
