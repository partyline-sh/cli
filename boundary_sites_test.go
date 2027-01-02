package main

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"
)

// launchUnit is one top-level function (or function variable) of the module: the places in it
// that start a program or put one in a tmux pane, and its calls to boundaryAllowsLaunch.
type launchUnit struct {
	sites  []string
	first  token.Pos // where the first site is
	asks   []launchAsk
	blocks []string // its calls that apply the read block (readBlockCalls)
}

// readBlockCalls are the functions that give an engine the read block, or refuse a launch the
// block cannot be given to (boundary_block.go, codex_readblock.go).
var readBlockCalls = map[string]bool{"withReadBlock": true, "codexReviewBlock": true, "codexBuildBlock": true,
	"restrictedRunBlocked": true, "codexJobRefused": true}

// launchAsk is one call to boundaryAllowsLaunch.
type launchAsk struct {
	pos         token.Pos
	discarded   bool // its result is thrown away
	conditional bool // it is inside the body of an if, a switch case or a nested function
}

// asked: the unit has a call whose result is used. before: such a call stands ahead of every
// launch in the unit.
func (u *launchUnit) asked() bool {
	for _, a := range u.asks {
		if !a.discarded {
			return true
		}
	}
	return false
}

func (u *launchUnit) before() bool {
	for _, a := range u.asks {
		if !a.discarded && (len(u.sites) == 0 || a.pos < u.first) {
			return true
		}
	}
	return false
}

// plainPrograms are programs that are not engines and start none: an exec of one of these, named
// by a string in the source, is not a launch site. A program that runs what it is given (ssh,
// sh, npx, osascript, open) is not here: each place that runs one is listed with its reason.
var plainPrograms = map[string]bool{
	"git": true, "tmux": true, "go": true, "npm": true, "tailscale": true, "lsof": true, "xattr": true, "pkill": true,
	"/usr/bin/xcrun": true, "ps": true, "gh": true, "xdg-open": true, "codesign": true, "launchctl": true, "pgrep": true,
	"brew": true, "ioreg": true, "pbcopy": true,
}

// tmuxStarters are the tmux commands that start a program (a new or respawned pane, a popup, a
// shell command) or type into one that is running.
var tmuxStarters = map[string]bool{"new-window": true, "new-session": true, "split-window": true, "respawn-pane": true,
	"respawn-window": true, "send-keys": true, "run-shell": true, "display-popup": true}

// scanLaunchUnits reads every non-test Go file of the module: package main, where the check
// lives, and the packages under internal/ and cmd/, which cannot call it.
func scanLaunchUnits(t *testing.T) map[string]*launchUnit {
	t.Helper()
	fset := token.NewFileSet()
	files := map[string]*ast.File{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != "." && (strings.HasPrefix(name, ".") || name == "node_modules" || name == "testdata" || name == "web" || name == "mobile") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, 0)
		files[filepath.ToSlash(path)] = f
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	units := map[string]*launchUnit{}
	for path, f := range files {
		// The names this file gives the packages that start processes, whatever it calls them.
		names := map[string]string{}
		for _, imp := range f.Imports {
			pkg, _ := strconv.Unquote(imp.Path.Value)
			if pkg != "os/exec" && pkg != "os" && pkg != "syscall" && pkg != "golang.org/x/sys/unix" {
				continue
			}
			name := pkg[strings.LastIndex(pkg, "/")+1:]
			if imp.Name != nil {
				name = imp.Name.Name
			}
			names[name] = pkg
		}
		scan := func(name string, body ast.Node) {
			u := &launchUnit{}
			site := func(what string, pos token.Pos) {
				if len(u.sites) == 0 || pos < u.first {
					u.first = pos
				}
				u.sites = append(u.sites, what)
			}
			var stack []ast.Node
			ast.Inspect(body, func(n ast.Node) bool {
				if n == nil {
					stack = stack[:len(stack)-1]
					return true
				}
				stack = append(stack, n)
				switch n := n.(type) {
				case *ast.BasicLit:
					if s, err := strconv.Unquote(n.Value); err == nil && tmuxStarters[s] {
						site("tmux "+s, n.Pos())
					}
				case *ast.CompositeLit:
					if sel, ok := n.Type.(*ast.SelectorExpr); ok && sel.Sel.Name == "Cmd" {
						if pkg, _ := sel.X.(*ast.Ident); pkg != nil && names[pkg.Name] == "os/exec" {
							site("exec.Cmd{}", n.Pos())
						}
					}
				case *ast.CallExpr:
					if id, ok := n.Fun.(*ast.Ident); ok && id.Name == "boundaryAllowsLaunch" {
						u.asks = append(u.asks, launchAsk{pos: n.Pos(), discarded: discardedCall(stack), conditional: conditionalCall(stack)})
					}
					if id, ok := n.Fun.(*ast.Ident); ok && readBlockCalls[id.Name] {
						u.blocks = append(u.blocks, id.Name)
					}
					sel, ok := n.Fun.(*ast.SelectorExpr)
					pkg, _ := ast.Node(nil).(*ast.Ident)
					if ok {
						pkg, _ = sel.X.(*ast.Ident)
					}
					if pkg == nil {
						return true
					}
					switch from, fn := names[pkg.Name], sel.Sel.Name; {
					case from == "syscall" && (fn == "Exec" || fn == "ForkExec"), from == "golang.org/x/sys/unix" && fn == "Exec":
						site("syscall."+fn, n.Pos())
					case from == "os" && fn == "StartProcess":
						site("os.StartProcess", n.Pos())
					case from == "os/exec" && (fn == "Command" || fn == "CommandContext"):
						at := 0
						if fn == "CommandContext" {
							at = 1
						}
						program := "a computed program"
						if lit, ok := n.Args[at].(*ast.BasicLit); ok {
							program, _ = strconv.Unquote(lit.Value)
						}
						if !plainPrograms[program] {
							site("exec of "+program, n.Pos())
						}
					}
				}
				return true
			})
			if len(u.sites) > 0 || len(u.asks) > 0 {
				units[path+":"+name] = u
			}
		}
		for _, decl := range f.Decls {
			switch d := decl.(type) {
			case *ast.FuncDecl:
				if d.Body != nil {
					scan(d.Name.Name, d.Body)
				}
			case *ast.GenDecl:
				for _, spec := range d.Specs {
					v, ok := spec.(*ast.ValueSpec)
					if !ok || len(v.Names) == 0 {
						continue
					}
					if fn, ok := ast.Node(nil), false; len(v.Values) == 1 {
						if lit, isFunc := v.Values[0].(*ast.FuncLit); isFunc {
							fn, ok = lit.Body, true // `var run = func(...) {...}`: the function is the unit
						}
						if ok {
							scan(v.Names[0].Name, fn)
							continue
						}
					}
					scan(v.Names[0].Name, v)
				}
			}
		}
	}
	return units
}

// discardedCall: the call at the top of stack is a statement of its own, or assigned to nothing.
func discardedCall(stack []ast.Node) bool {
	if len(stack) < 2 {
		return false
	}
	switch parent := stack[len(stack)-2].(type) {
	case *ast.ExprStmt, *ast.GoStmt, *ast.DeferStmt:
		return true
	case *ast.AssignStmt:
		for _, lhs := range parent.Lhs {
			if id, ok := lhs.(*ast.Ident); !ok || id.Name != "_" {
				return false
			}
		}
		return true
	}
	return false
}

// conditionalCall: the call at the top of stack runs only on some paths: it is in the body or
// the else of an if, in a switch or select case, or in a function nested in the unit. A call in
// an if's own condition or init statement, or in a loop's body, is not conditional.
func conditionalCall(stack []ast.Node) bool {
	call := stack[len(stack)-1]
	inside := func(n ast.Node) bool { return n != nil && n.Pos() <= call.Pos() && call.End() <= n.End() }
	for _, n := range stack[1 : len(stack)-1] { // stack[0] is the unit itself
		switch n := n.(type) {
		case *ast.IfStmt:
			if inside(n.Body) || (n.Else != nil && inside(n.Else)) {
				return true
			}
		case *ast.CaseClause, *ast.CommClause, *ast.FuncLit:
			return true
		}
	}
	return false
}

// notEngineLaunches are the places that start a program or open a pane and do not ask the
// boundary, each with the reason it starts no engine. A place that is in neither this table nor
// a function that calls boundaryAllowsLaunch fails the test below.
var notEngineLaunches = map[string]string{
	"proc_stop.go:procDocker":                            "runs docker ps and docker stop to stop a container a session started (ptln ps stop)",
	"proc_docker_wrap.go:dockerExec":                     "the docker wrapper hands a session's own docker command to the real docker",
	"proc_collect.go:procRun":                            "runs ps, lsof and docker ps to read what sessions started (ptln ps)",
	"engine_exit.go:tmuxPaneDied":                        "puts ptln's own exit prompt in the pane of an engine that exited",
	"engine_exit.go:engineExitedMain":                    "asks the server to run ptln's own --resume-pane, which relaunches through reattach, and reattach asks the boundary",
	"cluster_loops_worker.go:launchClusterLoop":          "starts the local Partyline bootstrap with one task ID; it rechecks the source and the new worktree before starting the loop",
	"account_limits.go:renderClaudeStatus":               "runs the person's own status-line command",
	"ask_terminal.go:offerPanel":                         "opens ptln's own popup for a question a session asked",
	"chat_popup_view.go:chatPopupCmd":                    "opens ptln's own chat popup",
	"chat_tmux.go:wakePane":                              "types a chat notice into a session that is already running",
	"cmd/ptln-tray/main.go:termRun":                      "opens a Terminal window for sign-in",
	"desktop_connect.go:desktopConnect":                  "runs ptln on another machine over ssh; that machine's ptln asks its own boundaries",
	"desktop_transfer.go:sendDesktopUploadContext":       "runs `ptln _upload` on another machine over ssh",
	"gate_autoopen.go:gatePopupOn":                       "opens ptln's own approvals popup",
	"git_remote.go:sshResolvedHost":                      "asks ssh how it resolves a host name (ssh -G)",
	"host_commands.go:hostCommandContext":                "runs open, xdg-open, osascript, launchctl or pkill (a browser, a terminal window, the service manager); never an engine",
	"private_words_suggest.go:pwRunQuiet":                "runs git, hostname, scutil and gh to read names for private-words suggest",
	"launcher_popup_tmux.go:launcherPopupCommand":        "opens ptln's own launcher popup; what it launches goes through tmuxMerge",
	"loop_settings_view.go:openSettingsPopup":            "opens ptln's own settings popup",
	"loop_settings_wait.go:askForSettings":               "opens ptln's own settings popup",
	"loop_tab_cmd.go:loopTabActions":                     "opens ptln's own approvals popup",
	"remote_input_write.go:insertRemoteInputUnchecked":   "types a phone's input into a session that is already running",
	"remote_input_write.go:tmuxWrite":                    "runs the one tmux command its caller names, with a deadline; its callers type a phone's input into a session that is already running",
	"remote_input_write.go:runRemoteInput":               "types a phone's input into a session that is already running",
	"remote_live.go:command":                             "types a phone's keys into a session that is already running",
	"remote_pair.go:remoteMain":                          "opens ptln's own pairing and relay popups",
	"remote_relay_deploy.go:relayDeploy":                 "runs the relay's deploy tool (npx wrangler)",
	"remote_submit.go:finishSubmit":                      "presses enter in a session that is already running",
	"tmux_backend.go:tmuxCmdMain":                        "opens ptln's own relay popup",
	"tmux_entry.go:tmuxBareAttach":                       "attaches, then opens ptln's own launcher",
	"tmux_menu_tui.go:gatePopup":                         "opens ptln's own approvals popup",
	"tmux_menu_tui.go:jobsPopupCommand":                  "opens ptln's own jobs popup",
	"tmux_menu_tui.go:loopsPopupCommand":                 "opens ptln's own loops popup",
	"tmux_menu_tui.go:menuPopupCommand":                  "opens ptln's own menu popup",
	"tmux_menu_tui.go:sessionMenuPopup":                  "opens ptln's own session popup; what it launches goes through tmuxMerge and reattach",
	"tmux_targets.go:WriteInput":                         "types into a session that is already running",
	"tmux_literal.go:tmuxTypeKeys":                       "builds the keys its callers type into a session that is already running (wakePane, dispatchTypeTask)",
	"tmux_menu_dispatch_deliver.go:dispatchTypeTask":     "types a task into the session the menu's box started for it; that start asked in menuDispatchStart and tmuxMerge",
	"ui_popup_context.go:popupUIEnvironment":             "adds an environment variable to a popup command; starts nothing itself",
	"update_popup.go:openUpdateOn":                       "opens ptln's own update popup",
	"chat_clipboard.go:chatClipboardWrite":               "runs the configured clipboard command",
	"chat_dock.go:dockChatPaneLocked":                    "opens ptln's own chat view",
	"chat_popup.go:chatEditorCmd":                        "runs the person's editor",
	"chat_popup.go:chatPinAsTab":                         "opens ptln's own chat view",
	"cmd/ptln-tray/main.go:readState":                    "the tray runs `ptln state`",
	"cmd/ptln-tray/main.go:act":                          "the tray runs ptln itself (_tray-focus, web, web --board); it starts no engine",
	"internal/engine/models.go:ListModelsWithin":         "asks an engine for its list of models; no model is called",
	"internal/phoneterm/registry.go:Create":              "opens a login shell for a phone terminal",
	"cluster_linux_engine.go:clusterCheckLinuxEngine":    "only inspects the pinned image in the local Docker daemon",
	"cluster_linux_engine.go:clusterLinuxBrowserProbe":   "runs the fixed Chromium fixture in the worker-selected image without credentials or repository mounts",
	"cluster_linux_engine.go:clusterLinuxBrowserCommand": "builds the verifier command after jobsVerifyBrowser has checked the boundary",
	"cluster_linux_engine.go:clusterRemoveContainer":     "only queries Docker for a supervisor-owned container and removes it",
	"jobs_browser.go:jobsHostBrowserProbe":               "runs the fixed Chromium fixture with an isolated profile and no repository inputs",
	"jobs_processes.go:jobsProcessOutput":                "runs ps, lsof and an engine's --help, which is local",
	"launcher_popup_keys.go:launcherDiffCommand":         "runs git diff through a pager",
	"llms.go:llmSessions":                                "reads llm's local log of past sessions",
	"loop_arbiter.go:spawnArbitrate":                     "starts ptln itself; arbitrate asks before its engine starts",
	"loop_batch_review.go:spawnBatchReview":              "starts ptln itself; reviewBriefs asks before its engines start",
	"loop_builder_engine.go:builderClaudeCmd":            "builds the command runBuilder starts, and runBuilder asks first",
	"loop_check_sandbox.go:isolatedCheckCommandAt":       "probes the check sandbox with `true`",
	"browser_gate.go:browserProbe":                       "runs a fixed, local Chromium fixture with an isolated profile and no repository inputs",
	"control_accounts.go:credentialCmd":                  "runs provider authentication subcommands in the service home with no project, engine prompt or tools",
	"loop_checks.go:runLoopCheckMode":                    "runs the check commands the repository defines. NOT INSPECTED: a check could itself start an engine; `ptln boundary check` says so",
	"loop_checks_network.go:checkInternalNetwork":        "runs docker",
	"loop_checks_container.go:dockerEnv":                 "runs go env and docker",
	"loop_checks_container.go:checkCPULimit":             "runs docker info for the engine's CPU count",
	"loop_checks_container.go:runContainerCheck":         "runs the repository's checks in docker",
	"loop_decide.go:spawnDecide":                         "starts ptln itself; decideRuling asks before any model is called",
	"loop_start.go:spawnLoopRound":                       "starts ptln itself; a round's reviewers ask in runClaudeReviewer and runCodexReviewer",
	"loop_start.go:spawnScopeReview":                     "starts ptln itself; its reviewers ask in runClaudeReviewer and runCodexReviewer",
	"manpage.go:page":                                    "runs the pager",
	"manpage.go:renderRoff":                              "runs mandoc or nroff",
	"memory_capture.go:memoryCaptureHookMain":            "starts ptln itself; headlessClaude asks before claude starts",
	"notice.go:showNotices":                              "opens a shell that shows the notices",
	"remote_controls.go:openRemoteShell":                 "opens a shell window",
	"remote_relay_auto.go:runRelayDeploy":                "starts ptln itself (relay deploy)",
	"remote_relay_view.go:relaySettings":                 "starts ptln itself (relay deploy)",
	"show_mcp.go:nativePanel":                            "runs ptln's own viewer",
	"tmux_fixture.go:tmuxShellWindow":                    "opens a shell window",
	"tmux_menu_tui.go:menuPick":                          "opens a shell window",
	"tmux_menu_tui.go:tmuxCommandItems":                  "opens a shell window or pane, or one of ptln's own popups",
	"tray_wake.go:wakeTrayNow":                           "starts the tray",
	"update.go:upgradeCommand":                           "runs the installer",
	"update_popup.go:autoUpdate":                         "starts ptln itself (tray refresh)",
	"update_popup.go:installedVersion":                   "starts ptln itself (version)",
	"update_popup.go:updatePopupMain":                    "starts ptln itself (tray refresh)",
	"internal/engine/opencode.go:opencodeMajorOnce":      "asks opencode for its version (`opencode --version`): no session and no model",
	"watcher.go:spawnWatcher":                            "starts ptln's own watcher",
	"board_web.go:webPageStart":                          "starts ptln itself (web), which opens or serves the web page; it starts no engine",
	"card_viewer.go:cardViewer":                          "runs ptln's own card viewer on a sealed card; no network and no engine",
	"contractor_session.go:contractorLaunch":             "builds the tmux command startContractor runs, and startContractor asks first",
	"show_app.go:appPanel":                               "runs ptln's own viewer on a loopback address the person's app serves",
	"usage_screen.go:usagePopupCommand":                  "opens ptln's own usage popup",
	"watcher.go:watcherMain":                             "the watcher replaces itself with a newer ptln",
}

// conditionalAsks are the functions whose call to boundaryAllowsLaunch does not run on every path
// through them, each with why that is right. A conditional call anywhere else fails the test.
var conditionalAsks = map[string]string{
	"cluster_loops_worker.go:bootstrapClusterLoop": "the worker holds its bootstrap and approval locks while checking the new checkout, before recording or launching any review",
	"jobs_engine.go:jobsEngineArgs":                "asked when the job's checkout is given (a run's command). The preflight calls it with no paths to check the engine's CLI, starts nothing, and has no checkout to ask about; startPinned and jobsSuperviseMain ask unconditionally before a run",
	"llms_new.go:llmsNew":                          "a pre-check, so a refusal comes before a worktree is made; it is skipped for a tool or model newSessionSpec is about to refuse anyway. The launch itself asks unconditionally in tmuxMerge",
	"new_menu.go:newSessionFlow":                   "the same pre-check for the menu; the launch asks unconditionally in tmuxMerge",
	"llms_open.go:openInNewTab":                    "a pre-check, so a refusal is said in the menu; the tab it opens runs resumeSession, which asks unconditionally",
	"recover.go:recoverWithResume":                 "the function returns the closure that does the work; in it the ask is on the one path that reaches the engine, directly before it",
}

// engineLaunches are the routes by which partyline starts an engine. Each must ask; the scan
// would also notice one of them losing its launch, which means this list needs another look.
var engineLaunches = []string{
	"tmux_graduate.go:tmuxMergeIdentity",             // new, restore, bare start, the menus, a phone (tmuxMerge and tmuxMergePhone)
	"tmux_session_target.go:reattach",                // keep-going and the menu's relaunch: respawn-pane
	"llms.go:resumeSession",                          // ptln llms resume
	"llms_open.go:openInNewTab",                      // the o key
	"recover.go:recoverWithResume",                   // recover
	"ask_mcp.go:panelEngine",                         // _panel-engine
	"loop_builder_engine.go:runBuilder",              // a loop's builder
	"loop_engine.go:runClaudeReviewer",               // a loop's reviewer, arbiter, decider and batch review
	"loop_engine.go:runCodexReviewer",                // the same, on codex
	"loop_arbiter.go:arbitrate",                      // before the arbiter's copy of the work is made
	"loop_decide.go:decideRuling",                    // before the outside estimate, which is a model call
	"loop_batch_review.go:reviewBriefs",              // before the batch review's copy is made
	"contractor.go:startContractor",                  // a loop's agents, before a window opens
	"contractor.go:contractorMain",                   // and inside that window
	"jobs_engine.go:jobsEngineArgs",                  // a job's command
	"jobs_runner.go:startPinned",                     // a job, before anything is prepared
	"jobs_runner.go:jobsSuperviseMain",               // the job's engine itself
	"cluster_linux_broker.go:clusterRunModelAdapter", // the container entrypoint launching Codex
	"cluster_linux_engine.go:clusterIsolateLinux",    // checks the boundary before setting up the job container
	"headless_claude.go:headlessClaude",              // memory capture, the overview, the claude reviewer
	"workspace.go:refusedWorkspaceSpecs",             // what stays in the saved set
	"llms_new.go:llmsNew",                            // ptln new, before a worktree is made
	"loop_backlog_own.go:backlogOpenTab",             // the backlog's own session, before its tab is opened
	"tmux_menu_dispatch_start.go:menuDispatchStart",  // the menu's task box, before a worktree is made; tmuxMerge asks again
}

// Every place that starts a program or opens a tmux pane either asks the boundary or is listed,
// with its reason, as starting no engine. Adding a launch without the check fails here.
func TestEveryLaunchSiteAsksTheBoundary(t *testing.T) {
	units := scanLaunchUnits(t)
	var names []string
	for name := range units {
		names = append(names, name)
	}
	sort.Strings(names)
	for _, name := range names {
		u, reason := units[name], notEngineLaunches[name]
		switch {
		case u.asked() && reason != "":
			t.Errorf("%s asks the boundary and is also listed as starting no engine (%q): remove it from notEngineLaunches", name, reason)
		case !u.asked() && reason == "":
			t.Errorf("%s starts a program or opens a pane (%s) and does not call boundaryAllowsLaunch. Call it before the launch, or, if no engine can start there, add it to notEngineLaunches with the reason", name, strings.Join(u.sites, ", "))
		}
	}
	for _, name := range names {
		u, conditional := units[name], false
		for _, a := range u.asks {
			if a.discarded {
				t.Errorf("%s calls boundaryAllowsLaunch and throws the answer away", name)
			}
			conditional = conditional || a.conditional
		}
		if u.asked() && !u.before() {
			t.Errorf("%s asks the boundary after it has started something (%s): the call must come first", name, u.sites[0])
		}
		switch reason := conditionalAsks[name]; {
		case conditional && reason == "":
			t.Errorf("%s calls boundaryAllowsLaunch only on some paths (inside an if, a case or a nested function). Make the call unconditional, or add it to conditionalAsks with why that is right", name)
		case !conditional && reason != "":
			t.Errorf("conditionalAsks lists %s, whose call is no longer conditional: remove it", name)
		}
	}
	for name := range conditionalAsks {
		if units[name] == nil {
			t.Errorf("conditionalAsks lists %s, which no longer calls boundaryAllowsLaunch", name)
		}
	}
	for name := range notEngineLaunches {
		if u := units[name]; u == nil || len(u.sites) == 0 {
			t.Errorf("notEngineLaunches lists %s, which no longer starts anything: remove it", name)
		}
	}
	for _, name := range engineLaunches {
		if u := units[name]; u == nil || !u.asked() {
			t.Errorf("%s is a route by which an engine starts, and it does not call boundaryAllowsLaunch", name)
		}
	}
	// The scan must be able to see: the engines' own launches are found where they are known to be.
	for name, site := range map[string]string{
		"headless_claude.go:headlessClaude": "exec of claude", "loop_engine.go:runCodexReviewer": "exec of codex",
		"llms.go:resumeSession": "syscall.Exec", "tmux_session_target.go:reattach": "tmux respawn-pane",
		"tmux_graduate.go:tmuxMergeIdentity": "tmux new-window", "jobs_runner.go:jobsSuperviseMain": "exec.Cmd{}",
	} {
		if u := units[name]; u == nil || !strings.Contains(strings.Join(u.sites, ", "), site) {
			t.Errorf("the scan did not find %q in %s", site, name)
		}
	}
}

// The scan sees each kind of launch, however the file names its imports, and each way a call can
// fail to count: thrown away, after the launch, or only on some paths.
func TestLaunchSiteScanSeesEachKind(t *testing.T) {
	dir := t.TempDir()
	src := `package x

import (
	"os"
	run "os/exec"
	"syscall"
)

func a() { run.Command("opencode", "run") }
func b(p string) { run.CommandContext(ctx, p) }
func c() { syscall.Exec(bin, argv, env) }
func d() { _ = &run.Cmd{Path: p} }
func e() { tmuxCmd("split-window", "-h") }
var f = func() { run.Command("codex") }
func g() { run.Command("git", "status") }
func h() error {
	if err := boundaryAllowsLaunch(&sp); err != nil {
		return err
	}
	run.Command("claude")
	return nil
}
func i() { os.StartProcess(bin, argv, nil) }
func j() { tmuxCmd("send-keys", "-t", pane, "claude", "Enter") }
func k() { tmuxCmd("run-shell", "claude") }
func l() { tmuxCmd("display-popup", "-E", "claude") }
func m() { run.Command("ssh", host, "claude") }
func n() { boundaryAllowsLaunch(&sp); run.Command("claude") }
func o() { _ = boundaryAllowsLaunch(&sp); run.Command("claude") }
func p() error { run.Command("claude"); return boundaryAllowsLaunch(&sp) }
func q() error {
	if ok {
		if err := boundaryAllowsLaunch(&sp); err != nil {
			return err
		}
	}
	run.Command("claude")
	return nil
}
var r = func() error {
	if err := boundaryAllowsLaunch(&sp); err != nil {
		return err
	}
	run.Command("claude")
	return nil
}
func s() func() error {
	return func() error { return boundaryAllowsLaunch(&sp) }
}
`
	if err := os.WriteFile(filepath.Join(dir, "x.go"), []byte(src), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Chdir(dir)
	units := scanLaunchUnits(t)
	for name, want := range map[string]string{"a": "exec of opencode", "b": "exec of a computed program", "c": "syscall.Exec", "d": "exec.Cmd{}",
		"e": "tmux split-window", "f": "exec of codex", "i": "os.StartProcess", "j": "tmux send-keys", "k": "tmux run-shell", "l": "tmux display-popup", "m": "exec of ssh"} {
		if u := units["x.go:"+name]; u == nil || u.asked() || strings.Join(u.sites, ", ") != want {
			t.Errorf("%s: %+v, want an unasked %q", name, u, want)
		}
	}
	if units["x.go:g"] != nil {
		t.Error("git was taken for a launch")
	}
	for _, name := range []string{"h", "r"} {
		if u := units["x.go:"+name]; u == nil || !u.asked() || !u.before() || u.asks[0].conditional || u.asks[0].discarded {
			t.Errorf("%s asks first, on every path, and uses the answer; the scan says %+v", name, u)
		}
	}
	for _, name := range []string{"n", "o"} {
		if u := units["x.go:"+name]; u == nil || u.asked() || !u.asks[0].discarded {
			t.Errorf("%s throws the answer away; the scan says %+v", name, u)
		}
	}
	if u := units["x.go:p"]; u == nil || u.before() {
		t.Errorf("p asks after it has started the engine; the scan says %+v", u)
	}
	for _, name := range []string{"q", "s"} {
		if u := units["x.go:"+name]; u == nil || !u.asks[0].conditional {
			t.Errorf("%s asks only on some paths; the scan says %+v", name, u)
		}
	}
}
