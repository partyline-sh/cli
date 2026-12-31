---
title: Environment variables
description: Every variable the code reads, and where.
generated: true
covers: [env:ALACRITTY_SOCKET, env:ALACRITTY_WINDOW_ID, env:CI, env:CLOUDFLARE_ACCOUNT_ID, env:CLOUDFLARE_API_TOKEN, env:CODEX_HOME, env:CODEX_THREAD_ID, env:COLORTERM, env:DISPLAY, env:DOCKER_API_VERSION, env:DOCKER_CONTEXT, env:DOCKER_HOST, env:DO_NOT_TRACK, env:EDITOR, env:GEMINI_CLI_TRUST_WORKSPACE, env:GNOME_TERMINAL_SCREEN, env:KITTY_WINDOW_ID, env:KONSOLE_VERSION, env:LANG, env:LC_ALL, env:LC_CTYPE, env:NO_COLOR, env:NO_UPDATE_NOTIFIER, env:OPENAI_API_KEY, env:PAGER, env:PARTYLINE, env:PARTYLINE_API, env:PARTYLINE_ENGINE, env:PARTYLINE_KEEP_WORKTREES, env:PARTYLINE_LOOPS_ACTION, env:PARTYLINE_MEMORY_CAPTURE, env:PARTYLINE_MEMORY_REFRESH, env:PARTYLINE_NO_UPDATE_CHECK, env:PARTYLINE_SCREEN_SWITCH, env:PARTYLINE_SERVICE_ROOT, env:PARTYLINE_SESSION_KEY, env:PARTYLINE_STILL, env:PARTYLINE_TELEMETRY, env:PARTYLINE_TEST_CHROME, env:PARTYLINE_TMUX_SOCKET, env:PARTYLINE_UI_PANE, env:PARTYLINE_WORKTREE_COW, env:PATH, env:PTLN_BIN, env:PTLN_JOBS_HOME, env:PTLN_JOBS_STORE, env:SHELL, env:SSH_CONNECTION, env:SSH_TTY, env:TERM, env:TERM_PROGRAM, env:TMUX, env:TMUX_PANE, env:TZ, env:USER, env:VISUAL, env:WAYLAND_DISPLAY, env:WEZTERM_PANE, env:XDG_CACHE_HOME, env:XDG_CONFIG_HOME]
---

<!-- GENERATED — DO NOT EDIT.
<!--
<!-- Source: internal/surface (vocabularies), internal/clispec (commands),
<!--         internal/surfacescan (routes, schema, environment).
<!-- Regenerate: make surface-gen     Verify: make surface-check
<!--
<!-- Hand edits are reverted by the next regeneration and fail CI in the meantime.
<!-- To change what this says, change the declaration it is generated from.
-->

60 variables, derived from their call sites. This is the self-host configuration surface: there is no single declaration of it in the code, which is why the deploy `env.example` originally had to be reconstructed by hand.

Presence here does not mean a variable is REQUIRED — many are optional and their feature degrades cleanly when unset. See the self-host guide for which is which.

| Variable | Read by |
|---|---|
| `ALACRITTY_SOCKET` | `llms_open.go` |
| `ALACRITTY_WINDOW_ID` | `llms_open.go` |
| `CI` | `private_words_suggest.go`, `telemetry.go`, `update.go` |
| `CLOUDFLARE_ACCOUNT_ID` | `remote_relay_deploy.go` |
| `CLOUDFLARE_API_TOKEN` | `remote_relay_deploy.go` |
| `CODEX_HOME` | `cluster_linux_broker.go` |
| `CODEX_THREAD_ID` | `boundary_off.go`, `chat_codex_claim.go`, `chat_hook.go` |
| `COLORTERM` | `internal/brand/wordmark.go` |
| `DISPLAY` | `card_show.go` |
| `DOCKER_API_VERSION` | `loop_checks_container.go` |
| `DOCKER_CONTEXT` | `loop_checks_container.go` |
| `DOCKER_HOST` | `loop_checks_container.go` |
| `DO_NOT_TRACK` | `telemetry.go` |
| `EDITOR` | `chat_popup.go` |
| `GEMINI_CLI_TRUST_WORKSPACE` | `memory_engines.go` |
| `GNOME_TERMINAL_SCREEN` | `llms_open.go` |
| `KITTY_WINDOW_ID` | `llms_open.go` |
| `KONSOLE_VERSION` | `llms_open.go` |
| `LANG` | `ui_motion.go` |
| `LC_ALL` | `ui_motion.go` |
| `LC_CTYPE` | `ui_motion.go` |
| `NO_COLOR` | `color.go`, `ui_motion.go` |
| `NO_UPDATE_NOTIFIER` | `update.go` |
| `OPENAI_API_KEY` | `cluster_linux_broker.go` |
| `PAGER` | `launcher_popup_actions.go`, `manpage.go` |
| `PARTYLINE` | `proc_docker_wrap.go` |
| `PARTYLINE_API` | `internal/api/client.go`, `tray_service.go` |
| `PARTYLINE_ENGINE` | `llms_mux.go` |
| `PARTYLINE_KEEP_WORKTREES` | `wt_finished.go` |
| `PARTYLINE_LOOPS_ACTION` | `loop_tab_cmd.go` |
| `PARTYLINE_MEMORY_CAPTURE` | `memory_capture.go` |
| `PARTYLINE_MEMORY_REFRESH` | `memory_hook.go` |
| `PARTYLINE_NO_UPDATE_CHECK` | `update.go` |
| `PARTYLINE_SCREEN_SWITCH` | `screen_switch.go` |
| `PARTYLINE_SERVICE_ROOT` | `cluster_local.go`, `cluster_loops.go`, `cluster_web.go`, `jobs_runner.go` |
| `PARTYLINE_SESSION_KEY` | `chat_hook.go`, `proc_docker_wrap.go`, `session_model_hook.go` |
| `PARTYLINE_STILL` | `ui_motion.go` |
| `PARTYLINE_TELEMETRY` | `telemetry.go` |
| `PARTYLINE_TEST_CHROME` | `browser_gate.go`, `jobs_browser.go` |
| `PARTYLINE_TMUX_SOCKET` | `tmux_backend.go` |
| `PARTYLINE_UI_PANE` | `ui_popup_context.go` |
| `PARTYLINE_WORKTREE_COW` | `internal/gitwt/clone.go` |
| `PATH` | `cluster_linux_engine.go`, `proc_docker_wrap.go`, `tmux_graduate.go`, `tray_service.go` |
| `PTLN_BIN` | `cmd/ptln-tray/main.go` |
| `PTLN_JOBS_HOME` | `jobs_runner.go` |
| `PTLN_JOBS_STORE` | `jobs_runner.go` |
| `SHELL` | `internal/terminalstream/stream.go`, `loop_checks.go`, `workspace.go` |
| `SSH_CONNECTION` | `card_show.go` |
| `SSH_TTY` | `card_show.go` |
| `TERM` | `ui_motion.go` |
| `TERM_PROGRAM` | `llms_open.go` |
| `TMUX` | `llms_mux.go`, `llms_open.go`, `main.go`, `theme_detect.go`, `tmux_backend.go`, `…` |
| `TMUX_PANE` | `ask_mcp.go`, `boundary_off.go`, `chat_tmux.go`, `llms.go`, `proc_docker_wrap.go`, `…` |
| `TZ` | `jobs_tab_form.go` |
| `USER` | `mcp_scan_codex.go`, `memory_cmd.go`, `private_words_suggest.go` |
| `VISUAL` | `chat_popup.go` |
| `WAYLAND_DISPLAY` | `card_show.go` |
| `WEZTERM_PANE` | `llms_open.go` |
| `XDG_CACHE_HOME` | `remote_upload_store.go` |
| `XDG_CONFIG_HOME` | `boundary_opencode_scan.go`, `internal/gitwt/clone_detect.go`, `remote_relay_deploy.go` |
