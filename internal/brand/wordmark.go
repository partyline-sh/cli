// Package brand renders terminal chrome: the gradient wordmark, width/clip metrics, mode pill,
// and hint bar. Colours come from internal/theme. It lives under internal/ so terminal renderers
// can share it without importing package main.
//
// Truecolor is used when the terminal advertises it (COLORTERM); otherwise the nearest of five
// ANSI-256 stops. Every helper ends with a reset so callers can concatenate freely.
package brand

import (
	"os"
	"strings"

	"partyline.sh/partyline/internal/theme"
)

var AmberRGB = theme.AmberRGB

// Truecolor reports whether the terminal advertises 24-bit colour support.
func Truecolor() bool {
	ct := strings.ToLower(os.Getenv("COLORTERM"))
	return strings.Contains(ct, "truecolor") || strings.Contains(ct, "24bit")
}

// Hex renders an RGB triple as a #rrggbb string, for surfaces that take hex colors
// (the tmux backend's generated conf) rather than SGR sequences.
func Hex(rgb [3]int) string { return theme.HexRGB(rgb) }
