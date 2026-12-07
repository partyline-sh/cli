package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// parseBoundaries reads a boundaries file whole or not at all: an unknown field, a bad value or a
// cut-off file refuses every boundary in it, and the error names the line.
func parseBoundaries(data []byte) ([]boundary, error) {
	if key, at := duplicateKey(data); key != "" {
		return nil, fmt.Errorf("line %d: %q is given twice", lineAt(data, at), key)
	}
	var top struct {
		Boundaries *[]json.RawMessage `json:"boundaries"`
	}
	if err := strictJSON(data, &top); err != nil {
		return nil, lineError(data, 0, data, err)
	}
	if top.Boundaries == nil || !bytes.HasPrefix(bytes.TrimSpace(data), []byte("{")) {
		return nil, fmt.Errorf(`line 1: the file is not an object with a "boundaries" list (to declare none, remove each with ` + "`ptln boundary rm`)")
	}
	list, at, seen := make([]boundary, 0, len(*top.Boundaries)), 0, map[string]bool{}
	for _, raw := range *top.Boundaries {
		at += bytes.Index(data[at:], raw) // each element is a verbatim piece of data, in order
		var b boundary
		if err := strictJSON(raw, &b); err != nil {
			return nil, lineError(data, at, raw, err)
		}
		value, err := b.validate()
		if err == nil && seen[b.Path] {
			value, err = b.Path, fmt.Errorf("path %q is declared twice", b.Path)
		}
		if err != nil {
			off := max(bytes.Index(raw, []byte(strconv.Quote(value))), 0)
			return nil, fmt.Errorf("line %d: %v", lineAt(data, at+off), err)
		}
		seen[b.Path] = true
		list = append(list, b)
		at += len(raw)
	}
	return list, nil
}

// duplicateKey is the first object key in data that appears twice in one object, and where.
// encoding/json keeps the last of two, so a second, empty "boundaries" would otherwise win.
func duplicateKey(data []byte) (key string, at int) {
	dec := json.NewDecoder(bytes.NewReader(data))
	type level struct {
		object bool
		keys   map[string]bool
		isKey  bool
	}
	var stack []*level
	for {
		start := int(dec.InputOffset())
		tok, err := dec.Token()
		if err != nil {
			return "", 0 // not this function's error to report
		}
		top := (*level)(nil)
		if len(stack) > 0 {
			top = stack[len(stack)-1]
		}
		if d, ok := tok.(json.Delim); ok {
			switch d {
			case '{', '[':
				if top != nil && top.object {
					top.isKey = true // this value is done when its closer pops
				}
				stack = append(stack, &level{object: d == '{', keys: map[string]bool{}, isKey: true})
			default:
				stack = stack[:len(stack)-1]
			}
			continue
		}
		if top == nil || !top.object {
			continue
		}
		if name, ok := tok.(string); ok && top.isKey {
			if top.keys[name] {
				return name, start + bytes.Index(data[start:], []byte(strconv.Quote(name)))
			}
			top.keys[name], top.isKey = true, false
			continue
		}
		top.isKey = true // a scalar value: the next token of this object is a key
	}
}

func strictJSON(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return &json.SyntaxError{Offset: dec.InputOffset() + 1}
	}
	return nil
}

// lineError names the line of a JSON error in piece, which starts at offset base of data.
func lineError(data []byte, base int, piece []byte, err error) error {
	off, what := len(bytes.TrimRight(piece, " \t\r\n")), err.Error()
	var syntax *json.SyntaxError
	var typ *json.UnmarshalTypeError
	switch {
	case errors.As(err, &syntax):
		off, what = int(syntax.Offset)-1, "not valid JSON here ("+strings.TrimPrefix(what, "json: ")+")"
		if what == "not valid JSON here ()" {
			what = "something follows the end of the file's one JSON object"
		}
	case errors.As(err, &typ):
		off, what = int(typ.Offset)-1, fmt.Sprintf("%s must be a JSON %s, and it is a %s", typ.Field, typ.Type, typ.Value)
	case strings.HasPrefix(what, "json: unknown field "):
		name := strings.TrimPrefix(what, "json: unknown field ")
		off, what = max(bytes.Index(piece, []byte(name)), 0), "unknown field "+name
	default: // the file ends before its JSON does
		what = "the file is cut off (" + what + ")"
	}
	return fmt.Errorf("line %d: %s", lineAt(data, base+off), what)
}

func lineAt(data []byte, offset int) int {
	return 1 + bytes.Count(data[:min(max(offset, 0), len(data))], []byte("\n"))
}
