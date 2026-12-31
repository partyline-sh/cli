package main

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/rivo/uniseg"
)

// Accept one visible grapheme, including emoji newly supported by the person's keyboard.
func chatReactionGlyph(s string) bool {
	if len(s) > 256 || !utf8.ValidString(s) || uniseg.GraphemeClusterCount(s) != 1 || uniseg.StringWidth(s) == 0 {
		return false
	}
	for _, r := range s {
		if unicode.IsSpace(r) || unicode.IsControl(r) || unicode.In(r, unicode.Cf) && r != '\u200d' && !(r >= 0xe0020 && r <= 0xe007f) {
			return false
		}
	}
	return true
}

func chatReactLocked(r *chatRoom, args []string) error {
	if len(args) != 2 || !chatReactionGlyph(args[1]) {
		return fmt.Errorf("use /react #<message> <one emoji>")
	}
	seq, err := strconv.Atoi(strings.TrimPrefix(args[0], "#"))
	if err != nil || seq < 1 {
		return fmt.Errorf("invalid message number")
	}
	var target *chatMessage
	msgs := readChat()
	for i := range msgs {
		m := &msgs[i]
		if m.Seq == seq {
			target = m
		}
		if m.From == "you" && m.ReactionTo == seq && m.Emoji == args[1] {
			return nil
		}
	}
	if target == nil {
		return fmt.Errorf("message #%d does not exist", seq)
	}
	to := slices.Clone(target.To)
	if len(to) > 0 && target.From != "you" && !slices.Contains(to, target.From) {
		to = append(to, target.From)
	}
	_, err = postLocked(r, chatMessage{From: "you", Name: "you", To: to, ReactionTo: seq, Emoji: args[1], Text: fmt.Sprintf("Reacted %s to #%d (%s)", args[1], seq, target.Name)})
	return err
}
