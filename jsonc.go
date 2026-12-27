package main

// jsoncToJSON is data, read as JSON with comments (// and /* */) and trailing commas, as plain
// JSON: comments become spaces (line breaks kept, so a parse error still names the right line),
// then a comma followed only by space before } or ] is dropped. Text inside strings is left
// alone. opencode reads its configuration files this way, .json and .jsonc alike.
func jsoncToJSON(data []byte) []byte {
	return dropTrailingCommas(blankComments(data))
}

// scanJSONStrings calls plain for each byte outside a string, with its index; bytes inside a
// string (quotes included) are passed to str.
func scanJSONStrings(data []byte, plain func(i int) int, str func(c byte)) {
	inString, escaped := false, false
	for i := 0; i < len(data); i++ {
		c := data[i]
		switch {
		case inString:
			str(c)
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
		case c == '"':
			inString = true
			str(c)
		default:
			i = plain(i)
		}
	}
}

func blankComments(data []byte) []byte {
	out := make([]byte, 0, len(data))
	blank := func(c byte) {
		if c == '\n' {
			out = append(out, '\n')
		} else {
			out = append(out, ' ')
		}
	}
	scanJSONStrings(data, func(i int) int {
		switch {
		case data[i] == '/' && i+1 < len(data) && data[i+1] == '/':
			for ; i < len(data) && data[i] != '\n'; i++ {
				blank(data[i])
			}
			if i < len(data) {
				blank(data[i])
			}
		case data[i] == '/' && i+1 < len(data) && data[i+1] == '*':
			blank(data[i])
			blank(data[i+1])
			for i += 2; i < len(data) && !(data[i] == '*' && i+1 < len(data) && data[i+1] == '/'); i++ {
				blank(data[i])
			}
			if i < len(data) {
				blank(data[i])
				i++
				blank(data[i])
			}
		default:
			out = append(out, data[i])
		}
		return i
	}, func(c byte) { out = append(out, c) })
	return out
}

func dropTrailingCommas(data []byte) []byte {
	out := make([]byte, 0, len(data))
	scanJSONStrings(data, func(i int) int {
		if data[i] == ',' {
			j := i + 1
			for j < len(data) && (data[j] == ' ' || data[j] == '\t' || data[j] == '\n' || data[j] == '\r') {
				j++
			}
			if j < len(data) && (data[j] == '}' || data[j] == ']') {
				out = append(out, ' ')
				return i
			}
		}
		out = append(out, data[i])
		return i
	}, func(c byte) { out = append(out, c) })
	return out
}
