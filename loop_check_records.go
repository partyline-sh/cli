package main

type loopCheck struct {
	Cmd      string   `json:"cmd"`
	Exit     int      `json:"exit"` // -1: did not finish (timeout or could not start)
	Seconds  int      `json:"seconds"`
	Tail     string   `json:"tail,omitempty"`     // last lines of output, for the session
	Infra    bool     `json:"infra,omitempty"`    // sandbox could not run the check meaningfully
	Failures []string `json:"failures,omitempty"` // recognized failing test names from full output
}

type loopCheckRound struct {
	Checks     []loopCheck `json:"checks"`
	Tree       string      `json:"tree"`  // working tree the checks ran against
	Stale      bool        `json:"stale"` // the tree changed while they ran
	WallMS     int64       `json:"wall_ms"`
	ReusedFrom string      `json:"reused_from,omitempty"`
	Note       string      `json:"note,omitempty"`
}
