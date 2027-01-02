package main

import (
	_ "embed"
	"errors"
	"io"
	"os"
)

// `ptln show guide` prints the authoring guide for cards: when to use a card, an image or the
// running app, the markers, and three short examples. The MCP tool descriptions stay short and
// point here. The docs page web/src/app/(marketing)/docs/cards/page.mdx carries the same text;
// a test holds the two together.

//go:embed show_guide.md
var showGuide string

func showMain(args []string) {
	if err := showRun(os.Stdout, args); err != nil {
		fatal(err)
	}
}

func showRun(out io.Writer, args []string) error {
	if len(args) != 1 || args[0] != "guide" {
		return errors.New("usage: ptln show guide")
	}
	_, err := io.WriteString(out, showGuide)
	return err
}
