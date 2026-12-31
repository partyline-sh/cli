package main

import (
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	ansix "github.com/charmbracelet/x/ansi"
	uitheme "partyline.sh/partyline/internal/theme"
)

var jobsCaptureDir = flag.String("jobs-capture", "", "write Jobs views as ANSI for visual review")

// Use the production Views, including their colors, without launching an engine
// or starting a job. Captures are review artifacts, not an alternative renderer.
func TestJobsDesignCapture(t *testing.T) {
	if *jobsCaptureDir != "" {
		jobsTestOK(t, os.MkdirAll(*jobsCaptureDir, 0700))
	}
	one := jobsDetailFixture(t)
	one.screen = 0
	one.rows = one.rows[:1]
	one.rows[0].Last = &one.runs[0]
	one.rows[0].History = one.runs
	one.rows[0].Def.Job.Name = "news"
	one.rows[0].Repo = "/workspace/compound"
	one.rows[0].Def.Job.Description = ""
	one.rows[0].Briefing = one.detail.items
	for name, m := range map[string]jobsTabModel{"overview": jobsOverviewFixture(), "one-job": one, "live": jobsLiveFixture(), "schedule": jobsScheduleFixture(), "detail": jobsDetailFixture(t)} {
		for _, size := range [][2]int{{150, 45}, {120, 38}, {80, 24}, {36, 20}} {
			for _, light := range []bool{false, true} {
				m = m.sized(size[0], size[1])
				palette := "dark"
				if light {
					m.theme = uitheme.Light()
					palette = "light"
				} else {
					m.theme = uitheme.Default()
				}
				view := m.View().Content
				if len(strings.Split(view, "\n")) > m.winH {
					t.Fatalf("%s %v: height overflow", name, size)
				}
				for _, line := range strings.Split(view, "\n") {
					if ansix.StringWidth(line) > m.w {
						t.Fatalf("%s %v: width overflow", name, size)
					}
				}
				plain := ansix.Strip(view)
				if strings.ContainsAny(plain, "\x1b\a") || strings.Contains(plain, "[38;") {
					t.Fatalf("%s %v: malformed terminal styling", name, size)
				}
				if *jobsCaptureDir == "" {
					continue
				}
				base := filepath.Join(*jobsCaptureDir, fmt.Sprintf("%s-%dx%d-%s", name, m.w, m.winH, palette))
				jobsTestOK(t, os.WriteFile(base+".ans", []byte(view), 0600))
				jobsTestOK(t, os.WriteFile(base+".txt", []byte(ansix.Strip(view)), 0600))
			}
		}
	}
}
