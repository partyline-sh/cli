package main

import (
	"strings"
)

// mcpCoverDetail begins the detail of a session that needs a restart for its MCP servers: it
// was started under another MCP limit than the boundaries would give it now. The limit is
// recorded on its pane at the start (tagMCPLimit); a session started before boundaries covered
// MCP servers has none recorded.
const mcpCoverDetail = "its MCP servers"

// mcpCoverage is why s needs a restart for its MCP servers, "" when it does not.
func (s runningSession) mcpCoverage() string {
	ask := s.spec
	if ask.Dir == "" {
		ask.Dir = s.startDir
	}
	l, err := mcpLimitFor(ask, ask.Argv)
	switch now := l.tag(); {
	case err != nil:
		return mcpCoverDetail + " cannot be worked out: " + err.Error()
	case now == s.mcp:
		return ""
	case l.inside:
		return mcpCoverDetail + " were set before " + l.allowedText() + "; it keeps the ones it started with until restarted"
	case l.member && l.launchDefinitions && len(l.claims) > 0:
		return mcpCoverDetail + " were set before other boundaries changed their claims on launch-supplied servers; restart to apply them"
	case len(l.withheld) > 0:
		return mcpCoverDetail + " were set before " + strings.Join(l.withheld, ", ") + " was claimed by a data boundary; it keeps them until restarted"
	}
	return mcpCoverDetail + " were limited when it started and are not now"
}
