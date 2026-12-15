package main

import (
	"context"
	"errors"
	"os"
	"strconv"
	"sync"
	"time"
)

// Screenshots of a card or an app: the macOS viewer captures its own window
// (WKWebView.takeSnapshot) into Partyline's scratch area and the tool result carries the path.
// Anywhere else the result says they are not available.

type showShot struct {
	Width  int    `json:"width" jsonschema:"Window width in points, 320 to 2400"`
	Height int    `json:"height,omitempty" jsonschema:"Window height in points, 200 to 4000"`
	Scheme string `json:"scheme,omitempty" jsonschema:"light or dark; the system's when omitted"`
}

func (s showShot) validate() error {
	if s.Width < 320 || s.Width > 2400 {
		return errors.New("screenshot width must be between 320 and 2400")
	}
	if s.Height != 0 && (s.Height < 200 || s.Height > 4000) {
		return errors.New("screenshot height must be between 200 and 4000")
	}
	if s.Scheme != "" && s.Scheme != "light" && s.Scheme != "dark" {
		return errors.New("screenshot scheme is light or dark")
	}
	return nil
}

const shotUnavailable = "Screenshots are not available here: they are taken by the macOS viewer."

// How long a call waits for its screenshot. The window opens when the person is at the pane.
var shotWait = 30 * time.Second

// shotJob is one requested screenshot: where it goes, and how it ended.
type shotJob struct {
	spec showShot
	path string
	once sync.Once
	done chan string // "" when the image is at path, else what went wrong
}

func newShotJob(spec *showShot) (*shotJob, error) {
	if spec == nil {
		return nil, nil
	}
	if err := spec.validate(); err != nil {
		return nil, err
	}
	path, err := cardScratchFile("shot-*.png")
	if err != nil {
		return nil, err
	}
	return &shotJob{spec: *spec, path: path, done: make(chan string, 1)}, nil
}

func (j *shotJob) finish(problem string) {
	if j != nil {
		j.once.Do(func() {
			if problem != "" {
				_ = os.Remove(j.path) // the empty file that held the name
			}
			j.done <- problem
		})
	}
}

// taken checks the viewer's report against the job: only the path Partyline chose counts.
func (j *shotJob) taken(e cardEvent) {
	switch {
	case j == nil:
	case e.Error != "":
		j.finish("The viewer could not take the screenshot: " + cardLabel(e.Error))
	case e.Path != j.path:
		j.finish("The viewer reported a screenshot Partyline did not ask for.")
	default:
		if info, err := os.Stat(j.path); err != nil || info.Size() == 0 {
			j.finish("The viewer reported a screenshot but wrote no image.")
			return
		}
		j.finish("")
	}
}

// args are the viewer's size and colour-scheme arguments for this screenshot.
func (j *shotJob) args(height int) []string {
	if j.spec.Height != 0 {
		height = j.spec.Height
	}
	args := []string{"--width", strconv.Itoa(j.spec.Width), "--height", strconv.Itoa(height)}
	if j.spec.Scheme != "" {
		args = append(args, "--scheme", j.spec.Scheme)
	}
	return args
}

// wait adds the screenshot to a result: its path, or why there is none.
func (j *shotJob) wait(ctx context.Context, r *cardResult) error {
	if j == nil {
		return nil
	}
	problem := "The screenshot was not taken yet: the window opens when the person is at this session's pane."
	select {
	case problem = <-j.done:
	case <-time.After(shotWait):
	case <-ctx.Done():
		return ctx.Err()
	}
	if problem == "" {
		r.Screenshot = j.path
		return nil
	}
	if r.Detail != "" {
		r.Detail += " "
	}
	r.Detail += problem
	return nil
}
