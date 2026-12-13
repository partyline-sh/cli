package main

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	xansi "github.com/charmbracelet/x/ansi"
)

func TestPanelEngineRegistration(t *testing.T) {
	exe := "/tmp/path with spaces/ptln"
	for _, engine := range []string{"codex", "claude"} {
		original := []string{"/usr/bin/" + engine, "resume", "existing"}
		got := panelEngineArgs(original, exe, "%12", "private")
		if !slices.Contains(got, "resume") || !slices.Contains(got, "existing") {
			t.Fatalf("lost resume: %v", got)
		}
		if engine == "claude" {
			var cfg struct {
				Servers map[string]struct {
					Command string
					Args    []string
				} `json:"mcpServers"`
			}
			if err := json.Unmarshal([]byte(got[slices.Index(got, "--mcp-config")+1]), &cfg); err != nil {
				t.Fatal(err)
			}
			srv := cfg.Servers["partyline"]
			if srv.Command != exe || !reflect.DeepEqual(srv.Args, []string{"mcp", "%12", "private"}) {
				t.Fatalf("registration %+v", srv)
			}
		} else if !slices.Contains(got, `mcp_servers.partyline.args=["mcp","%12","private"]`) {
			t.Fatal(got)
		}
	}
	if got := panelLaunch([]string{"sh", "-l"}); !reflect.DeepEqual(got, []string{"sh", "-l"}) {
		t.Fatal(got)
	}
}
func TestPanelInputs(t *testing.T) {
	for _, q := range []panelQuestion{
		{Kind: "yesno", Question: "Go?"}, {Kind: "choices", Question: "Which?", Choices: []string{"a", "b"}},
		{Kind: "table", Question: "Summary", Table: &panelTable{[]string{"Name"}, [][]string{{"Fleet"}}}},
	} {
		if err := q.validate(); err != nil {
			t.Fatal(err)
		}
	}
	for _, q := range []panelQuestion{
		{Kind: "yesno", Question: "Invalid\x1b]"},
		{Kind: "choices", Question: "?", Choices: []string{"one"}}, {Kind: "choices", Question: "?", Choices: []string{"x", "x"}},
		{Kind: "table", Question: "?", Table: &panelTable{[]string{"A"}, [][]string{{"a", "b"}}}},
		{Kind: "chart", Question: "?", Chart: &panelChart{"line", "Title", []string{"A"}, []panelSeries{{"series", []float64{math.NaN()}}}}},
		{Kind: "yesno", Question: "?", Table: &panelTable{}},
	} {
		if q.validate() == nil {
			t.Fatalf("accepted %+v", q)
		}
	}
}
func TestPanelChartFits(t *testing.T) {
	for _, kind := range []string{"bar", "line"} {
		for _, w := range []int{12, 26, 82} {
			c := panelChart{kind, "Stock", []string{"Jan", "Feb", "Mar"}, []panelSeries{{"Sales", []float64{-12, 6, 42}}, {"Costs", []float64{0, 0, 0}}}}
			if err := (panelQuestion{Question: "Trend?", Kind: "chart", Chart: &c}).validate(); err != nil {
				t.Fatal(err)
			}
			lines := chartLines(c, w)
			all := strings.Join(lines, "\n")
			for _, line := range lines {
				if xansi.StringWidth(line) > w {
					t.Fatalf("overflow %q at %d", line, w)
				}
			}
			for _, label := range []string{"Stock", "Sales", "Costs", "Jan", "Mar", "-12", "42"} {
				if !strings.Contains(all, label) {
					t.Fatalf("missing %s in %s", label, all)
				}
			}
			if kind == "bar" && !strings.Contains(all, "█") {
				t.Fatal("missing bars")
			}
			if kind == "line" && !strings.ContainsFunc(all, func(r rune) bool { return r > 0x2800 && r <= 0x28ff }) {
				t.Fatal("missing points")
			}
		}
	}
}
func TestPanelKeyboardAndMouse(t *testing.T) {
	q := panelQuestion{Question: "Which?", Kind: "yesno"}
	m := newAskModel(q)
	for _, tc := range []struct {
		keys []tea.Msg
		want int
	}{
		{[]tea.Msg{tea.KeyPressMsg{Code: tea.KeyDown}, tea.KeyPressMsg{Code: tea.KeyEnter}}, 1},
		{[]tea.Msg{tea.MouseClickMsg{X: 3, Y: 3, Button: tea.MouseLeft}}, 0},
		{[]tea.Msg{tea.KeyPressMsg{Code: tea.KeyEscape}}, -1},
	} {
		state := m
		var cmd tea.Cmd
		for _, k := range tc.keys {
			next, c := state.Update(k)
			state = next.(askModel)
			cmd = c
		}
		if cmd == nil || state.answer != tc.want {
			t.Fatalf("answer %d", state.answer)
		}
	}
}
func TestAskPanelAttachedTmux(t *testing.T) {
	if testing.Short() {
		t.Skip("requires an attached tmux client")
	}
	for _, bin := range []string{"tmux", "python3"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skip(bin + " unavailable")
		}
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	if out, err := exec.CommandContext(ctx, "python3", "testdata/ask_panel_tmux.py", exe).CombinedOutput(); err != nil {
		t.Fatalf("attached test: %s: %v", out, err)
	}
}
