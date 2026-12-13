package main

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
)

// What one opencode message row says, as the entry a phone shows: a person's text, or an
// assistant's text and the tools it called. Reasoning parts, system and synthetic rows, idle
// markers and compactions are not conversation and are never read. Tool output stays in the
// store: only a tool's name, arguments and state leave the query.

type ocPart struct {
	kind, text, name, status, input string
	skip                            bool // text opencode added itself, not the conversation
}

func ocPartQuery(g ocGen, session, ids string) string {
	if g.n == 1 {
		return fmt.Sprintf(`SELECT p.message_id, COALESCE(%s, ''), COALESCE(%s, ''), COALESCE(%s, ''), COALESCE(%s, ''), COALESCE(%s, ''),
			COALESCE(%s, 0) <> 0 OR COALESCE(%s, 0) <> 0
			FROM part p WHERE p.message_id IN (%s) ORDER BY p.message_id, p.time_created, p.id`,
			ocJSON("p.data", "$.type"), ocJSON("p.data", "$.text"), ocJSON("p.data", "$.tool"), ocJSON("p.data", "$.state.status"),
			ocJSON("p.data", "$.state.input"), ocJSON("p.data", "$.synthetic"), ocJSON("p.data", "$.ignored"), ids)
	}
	return fmt.Sprintf(`SELECT p.message_id, p.type, COALESCE(%s, ''), COALESCE(%s, ''), COALESCE(%s, ''), COALESCE(%s, ''), 0
		FROM session_part p WHERE p.session_id = %s AND p.message_id IN (%s) AND p.type IN ('text', 'tool')
		ORDER BY p.message_id, p.ordinal`,
		ocJSON("p.data", "$.text"), ocJSON("p.data", "$.name"), ocJSON("p.data", "$.state.status"), ocJSON("p.data", "$.state.input"),
		sqlText(session), ids)
}

// ocMessageQuery returns each message's id, role, own text and inline content list.
func ocMessageQuery(g ocGen, session, ids string) string {
	if g.n == 1 {
		return fmt.Sprintf(`SELECT m.id, COALESCE(%s, ''), '', '' FROM message m WHERE m.session_id = %s AND m.id IN (%s)`,
			ocJSON("m.data", "$.role"), sqlText(session), ids)
	}
	return fmt.Sprintf(`SELECT m.id, m.type, COALESCE(CASE WHEN m.type = 'user' THEN %s END, ''),
		COALESCE(CASE WHEN m.type = 'assistant' THEN %s END, '')
		FROM session_message m WHERE m.session_id = %s AND m.id IN (%s) AND m.type IN ('user', 'assistant')`,
		ocJSON("m.data", "$.text"), ocJSON("m.data", "$.content"), sqlText(session), ids)
}

// opencodeEntries reads the entries of the given rows, keyed by row id. A row with nothing to
// show is absent. It reads a hundred rows a query, so a page costs its own rows only.
func opencodeEntries(path, session string, gens []ocGen, rows []ocRow) (map[string]transcriptEntry, error) {
	out := map[string]transcriptEntry{}
	for _, g := range gens {
		var ids []string
		for _, r := range rows {
			if r.gen == g.n {
				ids = append(ids, sqlText(r.id))
			}
		}
		for len(ids) > 0 {
			n := min(len(ids), 100)
			if err := g.entries(path, session, strings.Join(ids[:n], ", "), out); err != nil {
				return nil, err
			}
			ids = ids[n:]
		}
	}
	return out, nil
}

func (g ocGen) entries(path, session, ids string, out map[string]transcriptEntry) error {
	type message struct{ role, text, content string }
	messages := map[string]message{}
	err := sqliteQueryErr(path, ocMessageQuery(g, session, ids), func(r *sql.Rows) error {
		var id string
		var m message
		if err := r.Scan(&id, &m.role, &m.text, &m.content); err != nil {
			return err
		}
		messages[id] = m
		return nil
	})
	if err != nil {
		return err
	}
	parts := map[string][]ocPart{}
	err = sqliteQueryErr(path, ocPartQuery(g, session, ids), func(r *sql.Rows) error {
		var id string
		var p ocPart
		if err := r.Scan(&id, &p.kind, &p.text, &p.name, &p.status, &p.input, &p.skip); err != nil {
			return err
		}
		parts[id] = append(parts[id], p)
		return nil
	})
	if err != nil {
		return err
	}
	for id, m := range messages {
		if m.role != "user" && m.role != "assistant" {
			continue
		}
		list := parts[id]
		if g.n == 2 && m.role == "user" {
			list = []ocPart{{kind: "text", text: m.text}}
		} else if g.n == 2 && len(list) == 0 {
			list = ocInlineParts(m.content)
		}
		if e, ok := opencodeEntry(m.role, list); ok {
			out[id] = e
		}
	}
	return nil
}

// ocInlineParts reads the content list an assistant row carries when it has no part rows.
func ocInlineParts(content string) []ocPart {
	var items []json.RawMessage
	if json.Unmarshal([]byte(content), &items) != nil {
		return nil
	}
	var parts []ocPart
	for _, raw := range items {
		var item struct {
			Type, Text, Name string
			State            struct {
				Status string
				Input  json.RawMessage
			}
		}
		if json.Unmarshal(raw, &item) == nil {
			parts = append(parts, ocPart{kind: item.Type, text: item.Text, name: item.Name, status: item.State.Status, input: string(item.State.Input)})
		}
	}
	return parts
}

func opencodeEntry(role string, parts []ocPart) (transcriptEntry, bool) {
	e := transcriptEntry{Role: role, Tools: []transcriptTool{}}
	var texts []string
	toolsCut := false
	for _, p := range parts {
		switch {
		case p.kind == "text" && p.text != "" && !p.skip:
			texts = append(texts, p.text)
		case p.kind == "tool" && len(e.Tools) < 32:
			status := "running"
			if p.status == "completed" {
				status = "ok"
			} else if p.status == "error" {
				status = "error"
			}
			e.Tools = append(e.Tools, transcriptTool{Name: transcriptCut(p.name, 128), Target: opencodeToolTarget(p.name, p.input), Status: status, safe: searchToolTarget(p.name, json.RawMessage(p.input))})
		case p.kind == "tool":
			toolsCut = true
		}
	}
	e.Text = strings.Join(texts, "\n")
	if e.Text == "" && len(e.Tools) == 0 {
		return e, false
	}
	if toolsCut {
		e.Text += "\n[tools cut]"
	}
	// The same bounds parseTranscriptWith gives a turn read from a file.
	e.Text = transcriptCut(e.Text, transcriptTextLimit)
	for {
		b, _ := json.Marshal(e)
		if len(b) <= 24*1024 {
			break
		}
		if len(e.Tools) == 0 {
			e.Text = transcriptCut(e.Text, 4096)
			break
		}
		e.Tools = e.Tools[:len(e.Tools)-1]
		e.Text = transcriptCut(e.Text, 4096) + "\n[tools cut]"
	}
	return e, true
}

// opencodeToolTarget is the one argument worth showing for a tool. opencode's tools name their
// subject differently from Claude's and Codex's, and put a file's new contents before its path.
func opencodeToolTarget(name, input string) string {
	var args map[string]json.RawMessage
	if json.Unmarshal([]byte(input), &args) == nil {
		for _, key := range []string{"command", "path", "filePath", "file_path", "pattern", "url", "description"} {
			var value string
			if json.Unmarshal(args[key], &value) == nil && value != "" {
				return transcriptCut(value, 512)
			}
		}
	}
	return transcriptTarget(name, json.RawMessage(input))
}
