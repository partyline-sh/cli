package mailbox

import "strconv"

// encoding/json replaces unmatched UTF-16 surrogate escapes with U+FFFD.
// Reject them instead, matching the phone's Unicode validation without silently
// changing a stored message. JSON syntax itself is checked by the decoder.
func validEscapes(b []byte) bool {
	unit := func(at int) (uint64, bool) {
		if at+6 > len(b) || b[at] != '\\' || b[at+1] != 'u' {
			return 0, false
		}
		n, err := strconv.ParseUint(string(b[at+2:at+6]), 16, 16)
		return n, err == nil
	}
	for i := 0; i < len(b); i++ {
		if b[i] != '\\' {
			continue
		}
		n, ok := unit(i)
		if !ok {
			i++
			continue
		}
		if n >= 0xd800 && n <= 0xdbff {
			low, ok := unit(i + 6)
			if !ok || low < 0xdc00 || low > 0xdfff {
				return false
			}
			i += 11
		} else {
			if n >= 0xdc00 && n <= 0xdfff {
				return false
			}
			i += 5
		}
	}
	return true
}
