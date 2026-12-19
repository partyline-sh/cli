package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const showTextLimit = 128 << 10

type showRequest struct {
	PreviewID     string           `json:"preview_id,omitempty" jsonschema:"Reuse this ID to revise a web preview in the same session"`
	Variants      []previewVariant `json:"variants,omitempty" jsonschema:"For comparison, two to four labelled alternatives with plain text bodies and optional interactive blocks"`
	Kind          string           `json:"kind" jsonschema:"file, image, html, text, diff, table, chart, comparison, card, or app"`
	Path          string           `json:"path,omitempty" jsonschema:"Local file path for file, image, html, text or diff"`
	Text          string           `json:"text,omitempty" jsonschema:"Inline UTF-8 text or unified diff instead of a path"`
	Title         string           `json:"title,omitempty" jsonschema:"Short title for this preview"`
	Table         *panelTable      `json:"table,omitempty"`
	Chart         *panelChart      `json:"chart,omitempty"`
	URL           string           `json:"url,omitempty" jsonschema:"For kind app: your app running on this machine, http://127.0.0.1:PORT, http://localhost:PORT or http://[::1]:PORT"`
	Card          *cardRequest     `json:"card,omitempty" jsonschema:"For kind card: a small sealed web page. Run ptln show guide first"`
	Screenshot    *showShot        `json:"screenshot,omitempty" jsonschema:"For a card or an app: capture the window and return the image path. macOS only"`
	WantsApproval bool             `json:"wants_approval,omitempty" jsonschema:"Wait for a decision and optional comment. Defaults to false."`
}

type panelPresentation struct {
	panelQuestion
	Show   bool
	Review bool
	Body   string
	File   string
	Card   *cardSession `json:"-"` // an open card (card_show.go); never sent to the popup
	// A card shown in the terminal because no window can be opened: its action labels, which the
	// popup lists, and the actions they stand for, which stay on this side.
	Options []string     `json:",omitempty"`
	Actions []cardAction `json:"-"`
	App     string       `json:"-"` // kind app: the checked loopback address (show_app.go)
	Shot    *shotJob     `json:"-"` // kind app: a screenshot to take once it has loaded
}

// left is the answer when the asking session goes away before the person answers.
func (p panelPresentation) left() string {
	switch {
	case p.Card != nil || len(p.Actions) > 0 || p.App != "":
		return cardResult{Status: "cancelled"}.text()
	case p.Show:
		return decisionText("cancelled", "")
	}
	return panelDismissed
}

type showAnswer struct {
	Decision string `json:"decision"`
	Comment  string `json:"comment"`
}

func decisionText(decision, comment string) string {
	b, _ := json.Marshal(showAnswer{decision, comment})
	return string(b)
}

func showFileKind(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".htm", ".html":
		return "html"
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".bmp", ".tif", ".tiff", ".heic", ".avif", ".svg":
		return "image"
	case ".patch", ".diff":
		return "diff"
	}
	return "text"
}
func (r showRequest) prepare() (panelPresentation, error) {
	p := panelPresentation{Show: true, Review: r.WantsApproval, panelQuestion: panelQuestion{Kind: r.Kind, Question: r.Title, Table: r.Table, Chart: r.Chart}}
	if p.Question == "" {
		p.Question = "Preview"
		if r.Path != "" {
			p.Question = filepath.Base(r.Path)
		}
	}
	if !panelText(p.Question, 240) {
		return p, errors.New("preview title must be printable and at most 240 characters")
	}
	if r.Card != nil {
		return p, errors.New("a card is shown with kind card")
	}
	if r.URL != "" {
		return p, errors.New("a url is shown with kind app")
	}
	if r.Screenshot != nil {
		return p, errors.New("screenshots are taken of a card or an app")
	}
	if r.Kind == "table" || r.Kind == "chart" {
		if r.Path != "" || r.Text != "" {
			return p, errors.New("tables and charts take structured data")
		}
		return p, p.panelQuestion.validate()
	}
	if r.Table != nil || r.Chart != nil {
		return p, errors.New("unexpected table or chart")
	}
	switch r.Kind {
	case "file", "image", "html", "text", "diff":
	default:
		return p, errors.New("unknown preview kind")
	}
	if r.Path == "" {
		if (r.Kind != "text" && r.Kind != "diff") || r.Text == "" {
			return p, errors.New("provide a local path, or inline text for text and diff previews")
		}
		p.Body = r.Text
	} else {
		if r.Text != "" {
			return p, errors.New("provide either path or text")
		}
		path, err := filepath.Abs(r.Path)
		if err != nil {
			return p, err
		}
		info, err := os.Stat(path)
		if err != nil {
			return p, err
		}
		if !info.Mode().IsRegular() {
			return p, errors.New("preview requires a regular file")
		}
		kind := showFileKind(path)
		if r.Kind == "file" {
			p.Kind = kind
		}
		if p.Kind == "image" || p.Kind == "html" {
			if p.Kind != kind {
				return p, errors.New("extension does not match preview kind")
			}
			if _, err := showViewerPath(); err != nil {
				return p, err
			}
			p.File = path
			return p, nil
		}
		f, err := os.Open(path)
		if err != nil {
			return p, err
		}
		defer f.Close()
		data, err := io.ReadAll(io.LimitReader(f, showTextLimit+1))
		if err != nil {
			return p, err
		}
		p.Body = string(data)
	}
	if len(p.Body) > showTextLimit || !utf8.ValidString(p.Body) || strings.ContainsRune(p.Body, 0) {
		return p, errors.New("text previews accept up to 128 KiB of UTF-8 text")
	}
	// Treat file contents as text, including escape codes and cursor-control characters.
	p.Body = strings.Map(func(r rune) rune {
		if r != '\n' && r != '\t' && !unicode.IsPrint(r) {
			return -1
		}
		return r
	}, strings.ReplaceAll(p.Body, "\r\n", "\n"))
	p.Body = strings.ReplaceAll(p.Body, "\t", "    ")
	return p, nil
}
func showViewerPath() (string, error) {
	if testing.Testing() { // a test never opens the viewer's window on the machine it runs on
		return "", errors.New("the Partyline viewer is not opened from a test")
	}
	if runtime.GOOS != "darwin" {
		return "", errors.New("image and HTML previews require the macOS Partyline viewer on this host")
	}
	path := filepath.Join(filepath.Dir(selfExe()), "ptln-show")
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() || info.Mode()&0111 == 0 {
		return "", errors.New("ptln-show is missing beside Partyline; install the macOS release to use graphical previews")
	}
	return path, nil
}
func nativePanel(ctx context.Context, pane string, owner panelOwner, p panelPresentation) (string, bool, error) {
	path, err := showViewerPath()
	if err != nil {
		return "", true, err
	}
	args := []string{p.File, p.Question}
	if p.Review {
		args = append(args, "--review")
	}
	life, stop := context.WithCancel(ctx)
	defer stop()
	cmd := exec.CommandContext(life, path, args...)
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() { b, e := cmd.Output(); done <- result{b, e} }()
	tick := time.NewTicker(panelPoll)
	defer tick.Stop()
	for {
		select {
		case <-life.Done():
			return "", true, life.Err()
		case <-tick.C:
			if current, e := panelPane(pane); e != nil || current != owner {
				return decisionText("cancelled", ""), true, nil
			}
		case r := <-done:
			if r.err != nil {
				return "", true, fmt.Errorf("viewer failed: %w", r.err)
			}
			var answer showAnswer
			if err := json.Unmarshal(r.data, &answer); err != nil {
				return "", true, err
			}
			switch answer.Decision {
			case "approved", "request_changes", "cancelled", "closed":
			default:
				return "", true, errors.New("invalid viewer reply")
			}
			return decisionText(answer.Decision, answer.Comment), true, nil
		}
	}
}

func registerShow(server *mcp.Server, life context.Context, pane string) *cardDesk {
	slots := make(chan struct{}, 8)
	desk := newCardDesk(life, pane, slots)
	mcp.AddTool(server, &mcp.Tool{Name: "show", Description: "Use for trends, design alternatives and visual comparisons when easier than prose. Use chart for data or comparison for labelled options. For UI mockups give each variant a label, body and blocks. Buttons simulate local results. Present a local artifact in this Partyline session, a card (kind card: a small sealed web page; run `ptln show guide`), or your app running on this machine (kind app, loopback url). Returns queued immediately by default. Set wants_approval to wait for a decision and comment."}, func(ctx context.Context, _ *mcp.CallToolRequest, r showRequest) (*mcp.CallToolResult, any, error) {
		if r.Kind == "comparison" {
			select {
			case slots <- struct{}{}:
				defer func() { <-slots }()
			default:
				return nil, nil, errors.New("this session already has eight pending previews")
			}
			if len(r.Variants) < 2 || len(r.Variants) > 4 || !panelText(r.Title, 240) {
				return nil, nil, errors.New("provide a title and two to four alternatives")
			}
			v := webPreview{Kind: r.Kind, Title: r.Title, Variants: r.Variants}
			seen := map[string]bool{}
			for _, opt := range r.Variants {
				if !opt.valid() || seen[opt.Label] {
					return nil, nil, errors.New("use distinct labels and a description or up to 16 supported mockup blocks")
				}
				seen[opt.Label] = true
				if r.WantsApproval {
					v.Options = append(v.Options, opt.Label)
				}
			}
			if !webSurface(pane, false) {
				return nil, nil, errors.New("web previews unavailable here, compare inline instead")
			}
			answer, err := sendWebPreview(ctx, pane, v, r.PreviewID, true)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: answer}}}, nil, nil
		}
		if r.Kind == "card" || r.Kind == "app" {
			show := desk.showCard
			if r.Kind == "app" {
				show = desk.showApp
			}
			answer, err := show(ctx, r)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: answer}}}, nil, nil
		}
		p, err := r.prepare()
		if err != nil {
			return nil, nil, err
		}
		if _, err := panelPane(pane); err != nil {
			return nil, nil, err
		}
		select {
		case slots <- struct{}{}:
		default:
			return nil, nil, errors.New("this session already has eight pending previews")
		}
		if r.Path == "" && (p.Kind == "chart" || p.Kind == "table" || p.Kind == "text" || p.Kind == "diff") && webSurface(pane, p.Review) {
			defer func() { <-slots }()
			v := webPreview{Kind: p.Kind, Title: p.Question, Body: p.Body, Table: p.Table, Chart: p.Chart}
			if p.Review {
				v.Options = []string{"Approve", "Request changes"}
			}
			answer, err := sendWebPreview(ctx, pane, v, r.PreviewID, p.Review)
			if err != nil {
				return nil, nil, err
			}
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: answer}}}, nil, nil
		}
		run := func(c context.Context) (string, error) { defer func() { <-slots }(); return presentPanel(c, pane, p) }
		answer := "queued"
		if p.Review {
			call, cancel := context.WithCancel(ctx)
			defer cancel()
			stop := context.AfterFunc(life, cancel)
			defer stop()
			answer, err = run(call)
		} else {
			go func() {
				if _, e := run(life); e != nil && life.Err() == nil {
					fmt.Fprintln(os.Stderr, "show:", e)
				}
			}()
		}
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: answer}}}, nil, nil
	})
	return desk
}
