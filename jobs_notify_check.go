package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"time"

	"partyline.sh/partyline/internal/jobs"
)

// jobsNotifyCheckPoster is a test seam for ptln jobs notify --test.
var jobsNotifyCheckPoster jobsSlackBotPoster = jobsPostSlackBot

// notifyCheck posts one marked test message as the Slack bot, to the given channel ID or the
// machine default, so a missing token, wrong channel or missing /invite shows up now rather
// than at a job's first run.
func (c *jobsCLI) notifyCheck(args []string) error {
	if len(args) > 1 {
		return errors.New("usage: ptln jobs notify --test [<channel-id>]")
	}
	channel := ""
	if len(args) == 1 {
		channel = args[0]
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	token, dest, ok, err := jobsSlackBot(home, channel)
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("no Slack bot configured: save a bot token (xoxb-) to ~/.partyline/notify/slack-bot-token, mode 600")
	}
	if !jobs.SlackChannelID.MatchString(dest) {
		return errors.New("not a Slack channel ID")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if _, _, err := jobsNotifyCheckPoster(ctx, token, dest, "partyline: TEST message from `ptln jobs notify --test`. The bot can post here.", ""); err != nil {
		if err.Error() == "Slack error: not_in_channel" || err.Error() == "Slack error: channel_not_found" {
			return fmt.Errorf("%s: invite the bot to the channel with /invite @<bot name>", err)
		}
		return err
	}
	fmt.Fprintf(c.out, "Posted a test message to %s.\n", dest)
	return nil
}
