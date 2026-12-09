package main

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	uitheme "partyline.sh/partyline/internal/theme"
)

// The Usage screen while it reads the history: a spinner beside "indexing" and a wave that runs
// along the track of every bar, each row a step behind the one above. A frame is a message the
// screen asks for every usageScreenFrameEvery while it is indexing; the first frame after the
// reading is done asks for no other, so nothing ticks once the figures are in. Nothing waits on a
// frame: the reading is its own command, and keys are taken between frames as always. With the
// motion preference still, nothing moves and the word is said alone.

type usageScreenFrame struct{}

// usageScreenFrameEvery is ten frames a second.
const usageScreenFrameEvery = 100 * time.Millisecond

// usageScreenFrames asks for the next frame; a variable so a test can hand frames over itself.
var usageScreenFrames = func() tea.Cmd {
	return tea.Tick(usageScreenFrameEvery, func(time.Time) tea.Msg { return usageScreenFrame{} })
}

// animate starts the frames when the screen is indexing and none are running.
func (m usageScreenModel) animate() (usageScreenModel, tea.Cmd) {
	if !m.indexing || m.animating || m.still {
		return m, nil
	}
	m.animating = true
	return m, usageScreenFrames()
}

// frame is one frame: the next, or the end of them once the reading is done.
func (m usageScreenModel) frame() (usageScreenModel, tea.Cmd) {
	if !m.indexing || m.still {
		m.animating = false
		return m, nil
	}
	m.frames++
	return m, usageScreenFrames()
}

// moving says a frame is drawn now: frames are running and the reading is not done. The frame
// after the reading only stops them; nothing waits on it to stop the drawing.
func (m usageScreenModel) moving() bool { return m.animating && m.indexing }

// stateLabel is what the totals' corner says: "reading", "indexing" with the spinner, or nothing.
func (m usageScreenModel) stateLabel() string {
	state := ""
	switch {
	case !m.loaded && m.failed == "":
		state = "reading"
	case m.indexing:
		state = "indexing"
	}
	if state == "" || !m.moving() {
		return state
	}
	return tabSpinner[m.frames%len(tabSpinner)] + " " + state
}

// scan is the cell of the track the wave is on in row r of a bar n cells wide, -1 when the screen
// is not animating.
func (m usageScreenModel) scan(r, n int) int {
	if !m.moving() {
		return -1
	}
	span := n + len(usageWave)
	return ((2*m.frames-r)%span + span) % span
}

// usageWave is the wave's crest and the two cells behind it: taller and nearer the accent first.
var usageWave = []struct {
	glyph string
	tone  float64
}{{"▃", 0.9}, {"▂", 0.6}, {"▂", 0.35}}

// usageTrack is the track from cell from to cell n, with the wave on it at scan.
func usageTrack(st gateStyle, from, n, scan int) string {
	var b strings.Builder
	plain := 0
	flush := func() {
		b.WriteString(st.fg(st.th.Rule).Render(strings.Repeat(usageTrackGlyph, plain)))
		plain = 0
	}
	for i := from; i < n; i++ {
		if d := scan - i; scan >= 0 && d >= 0 && d < len(usageWave) {
			flush()
			b.WriteString(st.fg(uitheme.Mix(st.th.Rule, st.th.Focus, usageWave[d].tone)).Render(usageWave[d].glyph))
			continue
		}
		plain++
	}
	flush()
	return b.String()
}
