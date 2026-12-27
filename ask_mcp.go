package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strconv"
	"syscall"
	"unicode"
	"unicode/utf8"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type panelTable struct {
	Columns []string   `json:"columns"`
	Rows    [][]string `json:"rows"`
}
type panelSeries struct {
	Name   string    `json:"name"`
	Values []float64 `json:"values"`
}
type panelChart struct {
	Type   string        `json:"type" jsonschema:"bar or line"`
	Title  string        `json:"title"`
	Labels []string      `json:"labels"`
	Series []panelSeries `json:"series"`
}
type panelQuestion struct {
	Question string       `json:"question" jsonschema:"Question or prompt for the person at this terminal"`
	Kind     string       `json:"kind" jsonschema:"One of choices, yesno, table, chart, card"`
	Card     *cardRequest `json:"card,omitempty" jsonschema:"For kind card: a small sealed web page with actions; the answer is {action, answers}. Run ptln show guide first"`
	Choices  []string     `json:"choices,omitempty" jsonschema:"Two to nine distinct answers for choices"`
	Table    *panelTable  `json:"table,omitempty" jsonschema:"Up to six columns and twenty rows"`
	Chart    *panelChart  `json:"chart,omitempty" jsonschema:"Up to four series and thirty bars or two hundred points per line"`
}

func panelText(s string, limit int) bool {
	if len(s) == 0 || utf8.RuneCountInString(s) > limit {
		return false
	}
	for _, r := range s {
		if !unicode.IsPrint(r) {
			return false
		}
	}
	return true
}
func (q panelQuestion) validate() error {
	if q.Kind == "card" && q.Card != nil && q.Question == "" {
		q.Question = q.Card.Title // a card's title is its question
	}
	if !panelText(q.Question, 240) {
		return errors.New("question must contain 1–240 printable characters")
	}
	if (q.Kind == "table") != (q.Table != nil) || (q.Kind == "chart") != (q.Chart != nil) || (q.Kind == "choices") != (q.Choices != nil) || (q.Kind == "card") != (q.Card != nil) {
		return errors.New("supply only the data for the selected kind")
	}
	switch q.Kind {
	case "yesno":
	case "card":
		// The card itself is checked when it is accepted (card.go).
		if len(q.Card.Actions) == 0 {
			return errors.New("a card that asks needs at least one action; a card without actions is a note for show")
		}
	case "choices":
		if len(q.Choices) < 2 || len(q.Choices) > 9 {
			return errors.New("provide 2–9 choices")
		}
		seen := map[string]bool{}
		for _, s := range q.Choices {
			if !panelText(s, 120) || seen[s] {
				return errors.New("choices must be distinct printable labels of at most 120 characters")
			}
			seen[s] = true
		}
	case "table":
		t := q.Table
		if len(t.Columns) < 1 || len(t.Columns) > 6 || len(t.Rows) > 20 {
			return errors.New("table accepts 1–6 columns and at most 20 rows")
		}
		for _, s := range t.Columns {
			if !panelText(s, 64) {
				return errors.New("invalid column heading")
			}
		}
		for _, row := range t.Rows {
			if len(row) != len(t.Columns) {
				return errors.New("row length must match column count")
			}
			for _, s := range row {
				if s != "" && !panelText(s, 120) {
					return errors.New("invalid table cell")
				}
			}
		}
	case "chart":
		c := q.Chart
		n := len(c.Labels)
		if !panelText(c.Title, 120) || n < 1 || n > 200 || len(c.Series) < 1 || len(c.Series) > 4 {
			return errors.New("chart requires a title, 1–200 labels and 1–4 series")
		}
		if c.Type != "bar" && c.Type != "line" || c.Type == "bar" && n*len(c.Series) > 30 {
			return errors.New("use line or bar (30 bars maximum)")
		}
		for _, s := range c.Labels {
			if !panelText(s, 60) {
				return errors.New("invalid chart label")
			}
		}
		for _, s := range c.Series {
			if !panelText(s.Name, 60) || len(s.Values) != n {
				return errors.New("each named series needs one value per label")
			}
			for _, v := range s.Values {
				if math.IsNaN(v) || math.IsInf(v, 0) {
					return errors.New("chart values must be finite")
				}
			}
		}
	default:
		return errors.New("unknown panel kind")
	}
	return nil
}

type panelAskFunc func(context.Context, panelQuestion) (string, error)

func panelMCP(ask panelAskFunc) *mcp.Server {
	s := mcp.NewServer(&mcp.Implementation{Name: "partyline", Version: version}, nil)
	mcp.AddTool(s, &mcp.Tool{Name: "ask", Description: "Use for a decision that changes the next step. Choices and yesno wait for a terminal or web reply. Prefer Show for charts and tables. Kind card asks with a small sealed web page (run `ptln show guide`)."}, func(ctx context.Context, _ *mcp.CallToolRequest, q panelQuestion) (*mcp.CallToolResult, any, error) {
		if err := q.validate(); err != nil {
			return nil, nil, err
		}
		answer, err := ask(ctx, q)
		if err != nil {
			return nil, nil, err
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: answer}}}, nil, nil
	})
	return s
}

// Wrap only the spawned command. Saved specs and resume arguments retain the
// real engine; tmux supplies a fresh pane ID before this wrapper execs it.
func panelLaunch(argv []string) []string {
	if len(argv) == 0 {
		return argv
	}
	switch filepath.Base(argv[0]) {
	case "codex", "claude":
		return append([]string{selfExe(), "_panel-engine"}, argv...)
	}
	return argv
}
func panelEngineArgs(argv []string, exe, pane, socket string) []string {
	params := []string{"mcp", pane, socket}
	var flags []string
	switch filepath.Base(argv[0]) {
	case "claude":
		config, _ := json.Marshal(map[string]any{"mcpServers": map[string]any{"partyline": map[string]any{"command": exe, "args": params}}})
		// Claude accepts multiple config values after this flag: beside the file a data
		// boundary's limit wrote, when there is one (boundary_mcp_argv.go), never a second flag.
		if merged, ok := mergeOwnMCP(argv, string(config)); ok {
			return merged
		}
		// Put it after existing arguments so it cannot consume a positional prompt.
		i := slices.Index(argv, "--")
		if i < 0 {
			i = len(argv)
		}
		return slices.Insert(slices.Clone(argv), i, "--mcp-config", string(config))
	case "codex":
		args, _ := json.Marshal(params)
		flags = []string{"-c", "mcp_servers.partyline.command=" + strconv.Quote(exe), "-c", "mcp_servers.partyline.args=" + string(args), "-c", "mcp_servers.partyline.tool_timeout_sec=86400"}
	}
	return append(append([]string{argv[0]}, flags...), argv[1:]...)
}
func panelEngine(argv []string) error {
	if len(argv) == 0 {
		return errors.New("missing engine")
	}
	// Asked on the engine's own arguments, before the ask tool's wiring is added to them.
	launch := Spec{Argv: argv}
	if err := boundaryAllowsLaunch(&launch); err != nil {
		return err
	}
	argv = launch.Argv
	bin, err := exec.LookPath(argv[0])
	if err != nil {
		return err
	}
	if pane := os.Getenv("TMUX_PANE"); uiPaneID.MatchString(pane) && insidePtlnTmux() {
		argv = panelEngineArgs(argv, selfExe(), pane, tmuxSocketName())
	}
	return syscall.Exec(bin, argv, os.Environ())
}
func runPanelMCP(args []string) error {
	pane := os.Getenv("TMUX_PANE")
	if len(args) == 2 {
		pane = args[0]
		if err := os.Setenv("PARTYLINE_TMUX_SOCKET", args[1]); err != nil {
			return err
		}
	} else if len(args) != 0 {
		return fmt.Errorf("usage: ptln mcp")
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer cancel()
	var desk *cardDesk
	server := panelMCP(func(call context.Context, q panelQuestion) (string, error) {
		call, stop := context.WithCancel(call)
		defer stop()
		release := context.AfterFunc(ctx, stop)
		defer release()
		if q.Card != nil {
			return desk.askCard(call, q)
		}
		if (q.Kind == "choices" || q.Kind == "yesno") && webSurface(pane, true) {
			return sendWebPreview(call, pane, webPreview{Kind: q.Kind, Title: q.Question, Options: q.options()}, "", false)
		}
		return askTerminal(call, pane, q)
	})
	desk = registerShow(server, ctx, pane)
	return server.Run(ctx, &mcp.StdioTransport{})
}
