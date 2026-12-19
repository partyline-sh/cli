package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"sync"
)

// cardViewer opens the card in ptln-show. The page is written to a private file the viewer loads;
// events come back as JSON lines on its standard output, and it is told what to do on its input.
func cardViewer(ctx context.Context, s *cardSession) (*cardWindow, error) {
	viewer, err := showViewerPath()
	if err != nil {
		return nil, err
	}
	file, err := cardScratchFile("view-*.html")
	if err != nil {
		return nil, err
	}
	// Every version is written to the same file: the viewer was given read access to that path.
	write := func() (*cardDoc, error) {
		doc, kept, rev := s.current()
		return doc, os.WriteFile(file, []byte(cardHostDocument(doc, kept, rev, "viewer")), 0o600)
	}
	doc, err := write()
	if err != nil {
		_ = os.Remove(file)
		return nil, err
	}
	// The window is as wide as the card and the host page's margins, unless a screenshot of the
	// first version says how large it is to be.
	args := []string{"--card", file, doc.Title}
	s.mu.Lock()
	if s.shot != nil {
		args = append(args, s.shot.args(600)...)
	} else {
		args = append(args, "--width", strconv.Itoa(doc.Width+34))
	}
	s.mu.Unlock()
	cmd := exec.CommandContext(ctx, viewer, args...)
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		_ = os.Remove(file)
		return nil, fmt.Errorf("viewer failed: %w", err)
	}
	w := &cardWindow{display: "viewer", events: make(chan cardEvent, 8), gone: make(chan struct{})}
	go func() {
		defer close(w.gone)
		cardReadEvents(ctx, out, w.events)
		_ = cmd.Wait()
	}()
	tell := func(op map[string]string) error {
		line, _ := json.Marshal(op)
		_, err := in.Write(append(line, '\n'))
		return err
	}
	w.snapshot = func() { _ = tell(map[string]string{"op": "snapshot"}) }
	w.shoot = func(job *shotJob) {
		if tell(map[string]string{"op": "screenshot", "path": job.path, "scheme": job.spec.Scheme}) != nil {
			job.finish("The viewer could not be asked for the screenshot.")
		}
	}
	w.load = func() error {
		doc, err := write()
		if err != nil {
			return err
		}
		return tell(map[string]string{"op": "load", "title": doc.Title})
	}
	var once sync.Once
	w.close = func() {
		once.Do(func() {
			if cmd.Process != nil {
				_ = cmd.Process.Kill()
			}
			_ = os.Remove(file)
		})
	}
	return w, nil
}

func cardReadEvents(ctx context.Context, r io.Reader, events chan<- cardEvent) {
	lines := bufio.NewScanner(r)
	lines.Buffer(make([]byte, 64<<10), cardEventLimit)
	for lines.Scan() {
		if e, ok := cardEventFrom(lines.Bytes()); ok {
			select {
			case events <- e:
			case <-ctx.Done():
				return
			}
		}
	}
}
