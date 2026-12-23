package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// `show kind: app`: the person's own app, running on this machine, opened in a window. It is not
// a card: it has normal web features and no bridge. What keeps it local is the address check here
// and, in the viewer, a navigation policy and content rule list that refuse every host that is not
// loopback (cmd/ptln-show/main.swift, app mode). Without the viewer it opens in the default
// browser, which confines nothing, and the result says so.

// showAppURL accepts http://127.0.0.1:<port>, http://localhost:<port> and http://[::1]:<port>,
// with any path, and nothing else. It returns the address as it will be opened.
func showAppURL(raw string) (string, error) {
	refuse := func(why string) (string, error) {
		return "", errors.New("show kind app opens only http://127.0.0.1:<port>, http://localhost:<port> or http://[::1]:<port>: " + why)
	}
	if raw == "" || len(raw) > 2048 {
		return refuse("give a url of at most 2048 characters")
	}
	for _, r := range raw {
		if r <= ' ' || r == 0x7f || r == '\\' || r > 0x7e {
			return refuse("the url contains a space, a backslash or a character outside printable ASCII")
		}
	}
	if !strings.HasPrefix(raw, "http://") {
		return refuse("the scheme must be http")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return refuse("the url does not parse")
	}
	if u.Scheme != "http" || u.Opaque != "" {
		return refuse("the scheme must be http")
	}
	// Anything before an @ in the authority is refused, even when empty.
	authority := strings.TrimPrefix(raw, "http://")
	if i := strings.IndexAny(authority, "/?#"); i >= 0 {
		authority = authority[:i]
	}
	if u.User != nil || strings.Contains(authority, "@") {
		return refuse("the url must not carry a user name or password")
	}
	port := u.Port()
	n, err := strconv.Atoi(port)
	if port == "" || err != nil || n < 1 || n > 65535 || strconv.Itoa(n) != port {
		return refuse("the port must be written out")
	}
	switch authority {
	case "127.0.0.1:" + port, "localhost:" + port, "[::1]:" + port:
	default:
		return refuse("the host must be exactly 127.0.0.1, localhost or [::1]")
	}
	if u.Host != authority {
		return refuse("the host must be exactly 127.0.0.1, localhost or [::1]")
	}
	return u.String(), nil
}

// showAppUnconfined is said when the app opens in the default browser: nothing Partyline controls
// stands between it and the network there.
const showAppUnconfined = "Opened in the default browser, which does not confine it: the app can reach any address there, not only this machine."

// showApp is `show kind: app`.
func (d *cardDesk) showApp(ctx context.Context, r showRequest) (string, error) {
	if r.Path != "" || r.Text != "" || r.Table != nil || r.Chart != nil || r.Card != nil || r.WantsApproval {
		return "", errors.New("kind app takes a url, an optional title and an optional screenshot")
	}
	if r.Screenshot != nil {
		if err := r.Screenshot.validate(); err != nil {
			return "", err
		}
	}
	address, err := showAppURL(r.URL)
	if err != nil {
		return "", err
	}
	title := r.Title
	if title == "" {
		title = address
	}
	if !panelText(title, 240) {
		return "", errors.New("preview title must be printable and at most 240 characters")
	}
	if _, err := cardOwner(d.pane); err != nil {
		return "", err
	}
	switch display := cardDisplay(); display {
	case "viewer":
		shot, err := newShotJob(r.Screenshot)
		if err != nil {
			return "", err
		}
		select {
		case d.slots <- struct{}{}:
		default:
			return "", errors.New("this session already has eight pending previews")
		}
		go func() {
			defer func() { <-d.slots }()
			defer shot.finish("The app's window closed before the screenshot was taken.")
			p := panelPresentation{Show: true, panelQuestion: panelQuestion{Kind: "app", Question: title}, App: address, Shot: shot}
			if _, err := cardPresent(d.life, d.pane, p); err != nil && !errors.Is(err, context.Canceled) {
				fmt.Fprintln(os.Stderr, "show:", err)
			}
		}()
		result := cardResult{Status: "queued", Display: display}
		if err := shot.wait(ctx, &result); err != nil {
			return "", err
		}
		return result.text(), nil
	case "browser":
		// No viewer here: the address opens in the default browser, which does not confine it.
		cardBrowser(address)
		result := cardResult{Status: "opened", Display: display, Detail: showAppUnconfined}
		if r.Screenshot != nil {
			result.Detail += " " + shotUnavailable
		}
		return result.text(), nil
	}
	result := cardResult{Status: "not shown", Display: "none", Detail: "No window can be opened here. Tell the person the address: " + address}
	if r.Screenshot != nil {
		result.Detail += " " + shotUnavailable
	}
	return result.text(), nil
}

// appPanel shows the app in the viewer until its window is closed. It is offerPanel's branch for
// kind app.
func appPanel(ctx context.Context, pane string, owner panelOwner, p panelPresentation) (string, bool, error) {
	viewer, err := showViewerPath()
	if err != nil {
		return "", true, err
	}
	life, stop := context.WithCancel(ctx)
	defer stop()
	args := []string{"--app", p.App, p.Question}
	if p.Shot != nil {
		args = append(append(args, "--screenshot", p.Shot.path), p.Shot.args(760)...)
	}
	cmd := exec.CommandContext(life, viewer, args...)
	out, err := cmd.StdoutPipe()
	if err != nil {
		return "", true, err
	}
	done := make(chan error, 1)
	if err := cmd.Start(); err != nil {
		return "", true, fmt.Errorf("viewer failed: %w", err)
	}
	events := make(chan cardEvent, 4)
	go func() {
		cardReadEvents(life, out, events)
		done <- cmd.Wait()
	}()
	go func() {
		for {
			select {
			case e := <-events:
				if e.Event == "screenshot" {
					p.Shot.taken(e)
				}
			case <-life.Done():
				return
			}
		}
	}()
	tick := time.NewTicker(panelPoll)
	defer tick.Stop()
	for {
		select {
		case <-life.Done():
			return "", true, life.Err()
		case <-tick.C:
			if current, e := cardOwner(pane); e != nil || current != owner {
				return cardResult{Status: "cancelled", Display: "viewer"}.text(), true, nil
			}
		case err := <-done:
			if err != nil {
				return "", true, fmt.Errorf("viewer failed: %w", err)
			}
			return cardResult{Status: "closed", Display: "viewer"}.text(), true, nil
		}
	}
}
