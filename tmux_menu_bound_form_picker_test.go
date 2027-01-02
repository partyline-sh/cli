package main

import (
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	eng "partyline.sh/partyline/internal/engine"

	tea "charm.land/bubbletea/v2"
)

func boundFormRowAt(t *testing.T, m menuModel, kind, value string) int {
	t.Helper()
	for i, r := range m.bui.form.rows() {
		if r.kind == kind && r.value == value {
			return i
		}
	}
	t.Fatalf("missing %s row %q", kind, value)
	return 0
}
func openFormPicker(t *testing.T, m menuModel, kind string) menuModel {
	t.Helper()
	m.bui.form.sel = boundFormRowAt(t, m, kind, "")
	m = boundPress(m, "enter")
	if m.bui.form.picker != kind {
		t.Fatalf("did not open %s picker", kind)
	}
	return m
}
func pickerChoose(t *testing.T, m menuModel, kind, value, key string) menuModel {
	t.Helper()
	m.bui.form.pickSel = boundFormRowAt(t, m, kind, value)
	if key != "" {
		m = boundPress(m, key)
	}
	return m
}
func pickerFixture(t *testing.T) menuModel {
	t.Helper()
	groups := fixGroups()
	groups[0].Models = []string{"acme/*-large"}
	m, _ := boundMenu(t, 120, 38, "%1", groups)
	return boundPress(m, "up", "e")
}

func TestBoundaryFormEnginePicker(t *testing.T) {
	m := openFormPicker(t, pickerFixture(t), "engines")
	checkGolden(t, "menu-boundary-picker-engines", m)
	m = pickerChoose(t, m, "any", "", "space")
	if m.bui.form.enginesMode != policyAny {
		t.Fatal("Any engine not selected")
	}
	checkGolden(t, "menu-boundary-picker-engines-any", m)
	m = boundPress(m, "esc")
	m = openFormPicker(t, m, "engines")
	m = pickerChoose(t, m, "any", "", "space")
	m = pickerChoose(t, m, "engine", "codex", "space")
	if !slices.Contains(m.bui.form.engines, "codex") || m.bui.form.enginesMode != policyList {
		t.Fatal("engine toggle failed")
	}
	// Every picker key is local: A/D/e/n/m/x/f/R/y cannot invoke list actions here.
	for _, key := range []string{"A", "D", "e", "n", "m", "x", "f", "R", "y"} {
		got := boundPress(m, key)
		if got.bui.screen != bsForm || got.bui.form.picker != "engines" || !reflect.DeepEqual(got.bui.form.engines, m.bui.form.engines) {
			t.Fatalf("%s escaped picker", key)
		}
	}
	m = pickerChoose(t, m, "any", "", "")
	nm, _ := m.Update(tea.KeyPressMsg{Code: tea.KeySpace, Text: " ", IsRepeat: true})
	if nm.(menuModel).bui.form.enginesMode != policyList {
		t.Fatal("repeat toggled Any")
	}
	nm, _ = m.Update(tea.PasteMsg{Content: " yA"})
	if nm.(menuModel).bui.form.enginesMode != policyList {
		t.Fatal("paste toggled Any")
	}
	// tab, shift-tab, arrows and Enter return stay within the picker.
	for _, step := range []struct{ key, kind, value string }{
		{"tab", "engine", "claude"}, {"shift+tab", "any", ""},
		{"down", "engine", "claude"}, {"up", "any", ""},
	} {
		m = boundPress(m, step.key)
		assertPickerFocus(t, m, step.kind, step.value)
	}
	m = boundPress(m, "enter")
	if m.bui.form.picker != "" || m.bui.screen != bsForm {
		t.Fatal("Enter did not return to form")
	}
}

func TestBoundaryFormModelPicker(t *testing.T) {
	m := pickerFixture(t)
	m.bui.form.modelsMode = policyAny
	m = openFormPicker(t, m, "models")
	checkGolden(t, "menu-boundary-picker-models-any", m)
	m = pickerChoose(t, m, "any", "", "space")
	checkGolden(t, "menu-boundary-picker-models-restricted", m)
	if m.bui.form.modelsMode != policyList {
		t.Fatal("Any model did not turn off")
	}
	if got := menuSnapshot(m); !strings.Contains(got, "covered by preserved pattern") {
		t.Fatal("missing pattern coverage", got)
	}
	m = pickerChoose(t, m, "preserved", "acme/*-large", "space")
	if len(m.bui.form.models) != 0 || m.bui.form.def != "" {
		t.Fatal("preserved pattern not removed")
	}
	m = pickerChoose(t, m, "model", "acme/secure-small", "space")
	m = pickerChoose(t, m, "modelid", "", "")
	m = typeText(m, "provider/custom")
	m = boundPress(m, "backspace")
	m = typeText(m, "m")
	checkGolden(t, "menu-boundary-picker-models-id", m)
	m = boundPress(m, "enter")
	if !reflect.DeepEqual(m.bui.form.models, []string{"acme/secure-small", "provider/custom"}) {
		t.Fatal(m.bui.form.models)
	}
	for _, id := range []string{"provider/*", "bad id", ""} {
		m = pickerChoose(t, m, "modelid", "", "")
		m.bui.form.typed = id
		m = boundPress(m, "enter")
		if len(m.bui.form.models) != 2 || m.bui.note == "" {
			t.Fatalf("accepted invalid id %q", id)
		}
	}
	m = boundPress(m, "esc")
	if m.bui.form.picker != "" || m.bui.form.typed != "" {
		t.Fatal("Esc did not return")
	}
}

// Real replies arrive after the picker is drawn. Inserting catalog rows must not move
// the text cursor or lose the id being typed; shared ids remain visible under both engines.
func TestBoundaryFormModelPickerReplyKeepsFocus(t *testing.T) {
	m := pickerFixture(t)
	m.bui.form.engines = []string{"claude", "codex"}
	m.bui.form.offers = map[string][]string{}
	m = openFormPicker(t, m, "models")
	m = pickerChoose(t, m, "modelid", "", "")
	m = typeText(m, "provider/custom")
	checkGolden(t, "menu-boundary-picker-models-loading", m)
	for _, engine := range []string{"claude", "codex"} {
		nm, _ := m.Update(boundModels{engine: engine, models: []string{"provider/listed"}})
		m = nm.(menuModel)
		if row := m.bui.form.pickerRows()[m.bui.form.pickSel]; row.kind != "modelid" || m.bui.form.typed != "provider/custom" {
			t.Fatalf("reply moved focus: %+v", row)
		}
	}
	if n := strings.Count(menuSnapshot(m), "provider/listed"); n != 2 {
		t.Fatalf("shared id displayed %d times", n)
	}
	m = boundPress(m, "enter")
	m = boundPress(m, "esc")
	m = openFormPicker(t, m, "models")
	if !slices.Contains(m.bui.form.models, "provider/custom") {
		t.Fatal("typed id lost after reply")
	}
}

func TestBoundaryFormRefusesEmptyRestricted(t *testing.T) {
	for _, edit := range []bool{false, true} {
		t.Run(map[bool]string{false: "create", true: "edit"}[edit], func(t *testing.T) {
			m, f := boundMenu(t, 120, 38, "%1", fixGroups())
			if edit {
				m = boundPress(m, "up", "e")
			} else {
				m = boundPress(m, "A")
			}
			m.bui.form.enginesMode, m.bui.form.modelsMode = policyList, policyList
			m.bui.form.engines, m.bui.form.models = nil, nil
			save := func() { m.bui.form.sel = boundFormRowAt(t, m, "save", ""); m = boundPress(m, "enter") }
			save()
			if len(f.calls) != 0 || m.bui.note == "" {
				t.Fatal("both-empty save wrote", f.calls)
			}
			m = openFormPicker(t, m, "engines")
			m = pickerChoose(t, m, "any", "", "space")
			m = boundPress(m, "esc")
			save()
			if len(f.calls) != 0 || m.bui.note == "" {
				t.Fatal("Any engines allowed empty models", f.calls)
			}
			m = openFormPicker(t, m, "models")
			m = pickerChoose(t, m, "any", "", "space")
			m = boundPress(m, "esc")
			m = openFormPicker(t, m, "engines")
			m = pickerChoose(t, m, "any", "", "space")
			m = boundPress(m, "esc")
			save()
			if len(f.calls) != 0 || m.bui.note == "" {
				t.Fatal("Any models allowed empty engines", f.calls)
			}
			m = openFormPicker(t, m, "engines")
			m = pickerChoose(t, m, "any", "", "space")
			m = boundPress(m, "esc")
			save()
			if len(f.calls) != 1 || !strings.Contains(f.calls[0], "engines=any models=any") {
				t.Fatal("both Any did not save", f.calls)
			}
		})
	}
}

func TestBoundaryFormClearsExcludedDefault(t *testing.T) {
	for _, keep := range []bool{false, true} {
		t.Run(map[bool]string{false: "excluded", true: "covered"}[keep], func(t *testing.T) {
			m := pickerFixture(t)
			m.bui.form.models = append(m.bui.form.models, "acme/secure-large")
			if keep {
				m.bui.form.models = append(m.bui.form.models, "*/secure-large")
			}
			m = openFormPicker(t, m, "models")
			m = pickerChoose(t, m, "model", "acme/secure-large", "space")
			if m.bui.form.def == "" {
				t.Fatal("default still covered by original pattern")
			}
			m = pickerChoose(t, m, "preserved", "acme/*-large", "space")
			if keep {
				if m.bui.form.def == "" {
					t.Fatal("default covered by another rule was cleared")
				}
			} else {
				if m.bui.form.def != "" || !strings.Contains(m.bui.note, "Cleared default model") {
					t.Fatal("excluded default not cleared", m.bui.note)
				}
				checkGolden(t, "menu-boundary-picker-models-cleared-default", m)
			}
		})
	}
}

func TestBoundaryFormPickerSaveMatchesWeb(t *testing.T) {
	for _, picker := range []string{"engines", "models"} {
		t.Run(picker, func(t *testing.T) {
			x := newBWFix(t)
			engine := "claude"
			acts := boundaryActions()
			acts.fresh = func() []tmuxMenuItem { return nil }
			acts.models = func(string) []string { return []string{"acme/one"} }
			acts.mcpOffers = nil
			boundaryWebActs = func() *boundaryActs { return acts }
			m, _ := boundMenu(t, 120, 38, "%2", nil)
			m = m.withBoundaries(acts)
			m.items = nil
			m = boundPress(m, "A")
			m.bui.form.name = "menu"
			m = openFormPicker(t, m, picker)
			if picker == "engines" {
				m = pickerChoose(t, m, "engine", engine, "space")
			} else {
				m = pickerChoose(t, m, "model", "acme/one", "space")
			}
			m = boundPress(m, "esc")
			m.bui.form.sel = boundFormRowAt(t, m, "save", "")
			m = boundPress(m, "enter")
			groups := loadBoundaries().groups
			if len(groups) != 1 {
				t.Fatalf("menu save failed: %+v %s", groups, m.bui.note)
			}
			enginesMode, modelsMode := policyAny, policyAny
			engines, models := []string{}, []string{}
			if picker == "engines" {
				enginesMode, engines = policyList, []string{engine}
			} else {
				modelsMode, models = policyList, []string{"acme/one"}
			}
			rules := map[string]any{"name": "web", "engines_mode": enginesMode, "engines": engines, "models_mode": modelsMode, "models": models, "mcp_mode": policyList, "mcp": []string{}}
			if code, v := x.post("/api/boundaries/create", rules); code != 200 {
				t.Fatalf("web: %d %v", code, v)
			}
			if _, err := runBoundary("", "new", "cli", "--engines", policyFlag(enginesMode, engines), "--models", policyFlag(modelsMode, models)); err != "" {
				t.Fatal(err)
			}
			groups = loadBoundaries().groups
			if len(groups) != 3 || groups[0].rulesHash() != groups[1].rulesHash() || groups[0].rulesHash() != groups[2].rulesHash() {
				t.Fatalf("stored rules differ: %+v", groups)
			}
			// Edit through this picker as well; literal 'any' remains a listed model id.
			m = runBoundCmdForm(t, m, &groups[0])
			m = openFormPicker(t, m, picker)
			if picker == "engines" {
				m = pickerChoose(t, m, "any", "", "space")
			} else {
				m = pickerChoose(t, m, "modelid", "", "")
				m = typeText(m, "any")
				m = boundPress(m, "enter")
			}
			m = boundPress(m, "esc")
			m.bui.form.sel = boundFormRowAt(t, m, "save", "")
			m = boundPress(m, "enter")
			if picker == "engines" {
				enginesMode, engines = policyAny, []string{}
			} else {
				models = []string{"acme/one", "any"}
			}
			rules["b"], rules["engines_mode"], rules["engines"], rules["models_mode"], rules["models"] = groups[1].key(), enginesMode, engines, modelsMode, models
			if code, v := x.post("/api/boundaries/edit", rules); code != 200 {
				t.Fatalf("web edit: %d %v", code, v)
			}
			if _, err := runBoundary("", "edit", "--boundary", "cli", "--engines", policyFlag(enginesMode, engines), "--models", policyFlag(modelsMode, models)); err != "" {
				t.Fatal(err)
			}
			groups = loadBoundaries().groups
			if groups[0].rulesHash() != groups[1].rulesHash() || groups[0].rulesHash() != groups[2].rulesHash() {
				t.Fatal("edited rules differ", groups)
			}
		})
	}
}
func runBoundCmdForm(t *testing.T, m menuModel, g *boundaryGroup) menuModel {
	t.Helper()
	m, cmd := m.openForm(g, bsList)
	return runBoundCmd(m, cmd)
}

func TestBoundaryMenuFolderOnlyCreate(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	dir := realDir(t, t.TempDir(), "ledger")
	acts := boundaryActions()
	acts.fresh = func() []tmuxMenuItem { return nil }
	acts.models = func(string) []string { return nil }
	acts.mcpOffers = nil
	m, _ := boundMenu(t, 120, 38, "%2", nil)
	m = m.withBoundaries(acts)
	m.items = nil
	m = m.openHome()
	m = boundPress(m, "A")
	if m.bui.screen != bsForm || m.bui.form.rows()[0].kind != "addfolder" {
		t.Fatal("A did not open new form on Folder")
	}
	// The existing completion command, then Enter to choose the folder.
	m = typeText(m, dir[:len(dir)-1])
	m = boundPress(m, "tab", "enter")
	if m.bui.form.add != dir || m.bui.form.name != "ledger" {
		t.Fatal("folder/name", m.bui.form)
	}
	preview := m
	preview.bui.form.add = "/work/ledger" // stable path in the golden; the real flow saves dir below
	checkGolden(t, "menu-boundary-form-defaults", preview)
	m = boundPress(m, "enter", "down", "down", "down", "down", "enter")
	if m.bui.screen != bsConfirm {
		t.Fatalf("missing folder confirmation: %v %s", m.bui.screen, m.bui.note)
	}
	if len(loadBoundaries().groups[0].Folders) != 0 {
		t.Fatal("folder added before confirmation")
	}
	was := menuNow
	t.Cleanup(func() { menuNow = was })
	early := m.keys.at.Add(31 * time.Millisecond)
	menuNow = func() time.Time { return early }
	nm, cmd := m.Update(tea.KeyPressMsg{Code: 'y', Text: "y"})
	m = nm.(menuModel)
	if cmd != nil || m.bui.busy || m.bui.screen != bsConfirm || len(loadBoundaries().groups[0].Folders) != 0 {
		t.Fatal("y 31ms after Save authorized the folder change")
	}
	menuNow = was
	nm, _ = m.Update(tea.KeyPressMsg{Code: 'y', Text: "y", IsRepeat: true})
	if len(loadBoundaries().groups[0].Folders) != 0 {
		t.Fatal("repeat confirmed folder")
	}
	m = nm.(menuModel)
	nm, _ = m.Update(tea.PasteMsg{Content: "y"})
	m = nm.(menuModel)
	if len(loadBoundaries().groups[0].Folders) != 0 {
		t.Fatal("paste confirmed folder")
	}
	m = boundPress(m, "y")
	groups := loadBoundaries().groups
	if m.bui.screen != bsList || len(groups) != 1 || len(groups[0].Folders) != 1 || groups[0].Folders[0].Path != dir || groups[0].EnginesMode != policyAny || groups[0].ModelsMode != policyAny || groups[0].MCPMode == policyAny || len(groups[0].MCP) != 0 || groups[0].DefaultModel != "" {
		t.Fatalf("folder-only create: %+v screen %v note %s", groups, m.bui.screen, m.bui.note)
	}
	if _, err := os.Stat(boundariesPath()); err != nil {
		t.Fatal(err)
	}
}

func TestBoundaryFormAnyDoesNotRestartForInactiveLists(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	groups := fixGroups()
	groups[0].EnginesMode, groups[0].ModelsMode = policyAny, policyAny
	groups[0].Engines, groups[0].Models, groups[0].DefaultModel = nil, nil, ""
	if err := saveBoundaryGroups(groups); err != nil {
		t.Fatal(err)
	}
	groups = loadBoundaries().groups
	m, f := boundMenu(t, 120, 38, "%1", groups)
	m = boundPress(m, "up", "e")
	m = openFormPicker(t, m, "models")
	m = pickerChoose(t, m, "modelid", "", "")
	m = typeText(m, "provider/custom")
	m = boundPress(m, "enter")
	m = pickerChoose(t, m, "any", "", "space")
	m = boundPress(m, "esc")
	if note := m.saveNote(m.bui.form); note != "" {
		t.Fatal("inactive selections changed the restart preview", note)
	}
	m.bui.form.sel = boundFormRowAt(t, m, "save", "")
	m = boundPress(m, "enter")
	if len(f.calls) != 1 || m.bui.screen == bsRestart {
		t.Fatal("inactive selections requested a restart", f.calls, m.bui.screen)
	}
}

func TestBoundaryPickerAnyKeepsVisibleModels(t *testing.T) {
	for _, kind := range []string{"engines", "models", "modelid"} {
		t.Run(kind, func(t *testing.T) {
			m, saved := boundMenu(t, 120, 38, "%1", fixGroups())
			m = boundPress(m, "up", "e")
			want := "models=acme/secure-*,acme/standard"
			picker := kind
			if kind == "modelid" {
				picker = "models"
			}
			m = openFormPicker(t, m, picker)
			m = pickerChoose(t, m, "any", "", "space")
			if kind == "engines" {
				want = "engines=codex"
				m = pickerChoose(t, m, "engine", "codex", "space")
				if !reflect.DeepEqual(m.bui.form.engines, []string{"codex"}) {
					t.Fatal(m.bui.form.engines)
				}
			} else {
				id := "acme/standard"
				if kind == "modelid" {
					m = pickerChoose(t, m, "modelid", "", "")
					m = typeText(m, id)
					m = boundPress(m, "enter")
				} else {
					m = pickerChoose(t, m, "model", id, "space")
				}
				if !reflect.DeepEqual(m.bui.form.models, []string{"acme/secure-*", id}) {
					t.Fatal(m.bui.form.models)
				}
			}
			m = boundPress(m, "esc")
			m.bui.form.sel = boundFormRowAt(t, m, "save", "")
			m = boundPress(m, "enter")
			if len(saved.calls) != 1 || !strings.Contains(saved.calls[0], want+" ") {
				t.Fatal(saved.calls)
			}
		})
	}
}

func TestBoundaryPickerCoveredModelDoesNotAddRule(t *testing.T) {
	m, f := boundMenu(t, 120, 38, "%1", fixGroups())
	m = boundPress(m, "up", "e")
	m = openFormPicker(t, m, "models")
	before := slices.Clone(m.bui.form.models)
	m = pickerChoose(t, m, "model", "acme/secure-large", "space")
	if !reflect.DeepEqual(before, m.bui.form.models) || !strings.Contains(m.bui.note, "acme/secure-*") {
		t.Fatal(m.bui.form.models, m.bui.note)
	}
	checkGolden(t, "menu-boundary-picker-models-covered", m)
	m = pickerChoose(t, m, "preserved", "acme/secure-*", "space")
	m = pickerChoose(t, m, "model", "acme/secure-small", "space")
	m = boundPress(m, "esc")
	m.bui.form.sel = boundFormRowAt(t, m, "save", "")
	m = boundPress(m, "enter")
	if len(f.calls) != 1 || !strings.Contains(f.calls[0], "models=acme/secure-small") || strings.Contains(f.calls[0], "secure-large") {
		t.Fatal(f.calls)
	}
}

func TestBoundaryPickerCatalogPromotesFocusedID(t *testing.T) {
	m := pickerFixture(t)
	m.bui.form.models = []string{"provider/saved"}
	m.bui.form.offers = map[string][]string{}
	m = openFormPicker(t, m, "models")
	m = pickerChoose(t, m, "preserved", "provider/saved", "")
	nm, _ := m.Update(boundModels{engine: "claude", models: []string{"provider/first", "provider/saved"}})
	m = nm.(menuModel)
	row := m.bui.form.pickerRows()[m.bui.form.pickSel]
	if row.kind != "model" || row.value != "provider/saved" {
		t.Fatal(row)
	}
	m = boundPress(m, "space")
	if len(m.bui.form.models) != 0 {
		t.Fatal(m.bui.form.models)
	}
}

func TestBoundaryPickerModelIDLength(t *testing.T) {
	for _, source := range []string{"text", "catalog"} {
		for _, n := range []int{199, 200, 201} {
			t.Run(fmt.Sprintf("%s/%d", source, n), func(t *testing.T) {
				t.Setenv("HOME", t.TempDir())
				id := strings.Repeat("a", n)
				acts := boundaryActions()
				acts.models = func(string) []string { return []string{id} }
				acts.mcpOffers = nil
				m, _ := boundMenu(t, 120, 38, "%2", nil)
				m = m.withBoundaries(acts)
				m = boundPress(m, "A")
				m.bui.form.name = "length"
				m = openFormPicker(t, m, "models")
				if source == "text" {
					m = pickerChoose(t, m, "modelid", "", "")
					m = typeText(m, id)
					if n > eng.ModelIDMax {
						if len(m.bui.form.typed) != eng.ModelIDMax {
							t.Fatal("typing cap differs from accepted maximum", len(m.bui.form.typed))
						}
						// Bypass the typing cap to exercise Enter's validation too.
						m.bui.form.typed = id
					}
					m = boundPress(m, "enter")
					if n > eng.ModelIDMax {
						if len(m.bui.form.models) != 0 || m.bui.note == "" {
							t.Fatal("accepted overlong id")
						}
						if _, err := os.Stat(boundariesPath()); !os.IsNotExist(err) {
							t.Fatal("invalid entry wrote boundaries", err)
						}
						return
					}
				} else {
					m = pickerChoose(t, m, "model", id, "space")
				}
				m = boundPress(m, "esc")
				m.bui.form.sel = boundFormRowAt(t, m, "save", "")
				m = boundPress(m, "enter")
				groups := loadBoundaries().groups
				if n > eng.ModelIDMax {
					if len(groups) != 0 || m.bui.screen != bsForm || m.bui.note == "" {
						t.Fatal("overlong catalog id saved", groups, m.bui.note)
					}
				} else if len(groups) != 1 || !reflect.DeepEqual(groups[0].Models, []string{id}) {
					t.Fatal(groups, m.bui.note)
				}
			})
		}
	}
}

func TestBoundaryFormInitialCatalogRequestsArePending(t *testing.T) {
	m := pickerFixture(t)
	m, _ = m.openForm(nil, bsList)
	for _, e := range m.bui.form.allowedEngines() {
		if _, ok := m.bui.form.offers[e]; !ok {
			t.Fatal("missing pending request", e)
		}
	}
	if cmd := m.askPickerModels(); cmd != nil {
		t.Fatal("catalogs requested twice")
	}
}

func assertPickerFocus(t *testing.T, m menuModel, kind, value string) {
	t.Helper()
	row := m.bui.form.pickerRows()[m.bui.form.pickSel]
	if row.kind != kind || row.value != value {
		t.Fatalf("focus = %+v, want %s %q", row, kind, value)
	}
}

func TestBoundaryFormUnavailableEngine(t *testing.T) {
	if boundaryEngineReason("gemini") == "" {
		t.Fatal("fixture needs an unavailable engine")
	}
	for _, mode := range []policyMode{policyAny, policyList} {
		m, _ := boundMenu(t, 120, 38, "%2", fixGroups())
		m = openFormPicker(t, boundPress(m, "A"), "engines")
		m.bui.form.enginesMode = mode
		before := slices.Clone(m.bui.form.engines)
		m = pickerChoose(t, m, "engine", "gemini", "space")
		if m.bui.form.enginesMode != mode || !reflect.DeepEqual(m.bui.form.engines, before) || !strings.Contains(m.bui.note, boundaryEngineReason("gemini")) {
			t.Fatal("unavailable engine added", m.bui.form, m.bui.note)
		}
	}
	m := pickerFixture(t)
	m.bui.form.engines = []string{"claude", "gemini"}
	m = openFormPicker(t, m, "engines")
	m = pickerChoose(t, m, "engine", "gemini", "space")
	if !reflect.DeepEqual(m.bui.form.engines, []string{"claude"}) || m.bui.form.enginesMode == policyAny {
		t.Fatal("legacy unavailable selection not removed", m.bui.form.engines)
	}
	m = boundPress(m, "space")
	if slices.Contains(m.bui.form.engines, "gemini") {
		t.Fatal("removed unavailable engine could be added again")
	}
}

func TestBoundaryFormDormantPatternRemoval(t *testing.T) {
	m := pickerFixture(t)
	m.bui.form.modelsMode = policyAny
	m.bui.form.models = append(m.bui.form.models, "other/*")
	def := m.bui.form.def
	m = openFormPicker(t, m, "models")
	m = pickerChoose(t, m, "preserved", "acme/*-large", "space")
	if m.bui.form.modelsMode != policyAny || !reflect.DeepEqual(m.bui.form.models, []string{"other/*"}) || m.bui.form.def != def {
		t.Fatal("removing dormant pattern changed active policy/default or other rules", m.bui.form)
	}
	checkGolden(t, "menu-boundary-picker-models-dormant-removed", m)
}

func TestBoundaryFormModelPickerNavigation(t *testing.T) {
	m := openFormPicker(t, pickerFixture(t), "models")
	// Visit every selectable row with keys, including models under both headings and add-id.
	want := []boundFormRow{
		{kind: "any"},
		{kind: "model", value: "acme/secure-large", from: "opencode"},
		{kind: "model", value: "acme/secure-small", from: "opencode"},
		{kind: "model", value: "acme/standard", from: "opencode"},
		{kind: "preserved", value: "acme/*-large"},
		{kind: "modelid"},
		{kind: "done"},
	}
	for i := 1; i < len(want); i++ {
		m = boundPress(m, "down")
		assertPickerFocus(t, m, want[i].kind, want[i].value)
	}
	m = boundPress(m, "tab")
	assertPickerFocus(t, m, "any", "")
	for i := len(want) - 1; i >= 0; i-- {
		m = boundPress(m, "shift+tab")
		assertPickerFocus(t, m, want[i].kind, want[i].value)
	}
	m = boundPress(m, "up")
	assertPickerFocus(t, m, "done", "")
	m = boundPress(m, "up")
	assertPickerFocus(t, m, "modelid", "")
	m = typeText(m, "navigation/model")
	m = boundPress(m, "enter")
	if !slices.Contains(m.bui.form.models, "navigation/model") {
		t.Fatal("add-id reached by navigation did not work")
	}
}

func TestBoundaryFormLiteralPolicyModelSummary(t *testing.T) {
	for _, id := range []string{"any", "none"} {
		m := pickerFixture(t)
		m.bui.form.modelsMode = policyList
		m.bui.form.models = []string{id}
		if got := menuSnapshot(m); !strings.Contains(got, "Models: \""+id+"\" ▸") {
			t.Fatal("literal model id rendered as policy label", got)
		}
		checkGolden(t, "menu-boundary-form-literal-"+id, m)
	}
}

func TestBoundaryFormDefaultsIgnoreDormantModels(t *testing.T) {
	m := pickerFixture(t)
	m.bui.form.models = []string{"saved/model", "provider/*"}
	if got := m.bui.form.defaults(); !reflect.DeepEqual(got, []string{"", "saved/model"}) {
		t.Fatal(got)
	}
	m.bui.form.modelsMode = policyAny
	if got := m.bui.form.defaults(); !reflect.DeepEqual(got, []string{""}) {
		t.Fatal("dormant model offered as default", got)
	}
}

func TestBoundaryPickerRemovingLiteralStillCovered(t *testing.T) {
	m := pickerFixture(t)
	m.bui.form.models = append(m.bui.form.models, "acme/secure-large")
	m = openFormPicker(t, m, "models")
	m = pickerChoose(t, m, "model", "acme/secure-large", "space")
	if slices.Contains(m.bui.form.models, "acme/secure-large") || !strings.Contains(m.bui.note, "Covered by acme/*-large; remove that rule to exclude acme/secure-large") {
		t.Fatal(m.bui.form.models, m.bui.note)
	}
	if m.bui.form.def != "acme/secure-large" {
		t.Fatal("covered default cleared")
	}
	checkGolden(t, "menu-boundary-picker-models-removed-covered", m)
}

func TestBoundaryPickerAnySelectsDormantLiteral(t *testing.T) {
	m := pickerFixture(t)
	m.bui.form.modelsMode = policyAny
	m.bui.form.models = append(m.bui.form.models, "acme/standard")
	m = openFormPicker(t, m, "models")
	m = pickerChoose(t, m, "model", "acme/standard", "space")
	if m.bui.form.modelsMode != policyList || !reflect.DeepEqual(m.bui.form.models, []string{"acme/*-large", "acme/standard"}) {
		t.Fatal("selecting a dormant literal removed visible rules", m.bui.form)
	}
	checkGolden(t, "menu-boundary-picker-models-reactivated", m)
}

func TestBoundaryFormFolderNameFollowsSelection(t *testing.T) {
	root := t.TempDir()
	ledger, payroll := realDir(t, root, "ledger"), realDir(t, root, "payroll")
	for _, editName := range []string{"automatic", "explicit", "cleared", "edit"} {
		t.Run(editName, func(t *testing.T) {
			m, saved := boundMenu(t, 120, 38, "%1", fixGroups())
			if editName == "edit" {
				m = boundPress(m, "up", "e")
			} else {
				m = boundPress(m, "A")
			}
			choose := func(dir string) {
				m.bui.form.sel = boundFormRowAt(t, m, "addfolder", "")
				m = typeText(m, dir)
				m = boundPress(m, "enter")
			}
			choose(ledger)
			want := "payroll"
			switch editName {
			case "explicit", "cleared":
				m.bui.form.sel = boundFormRowAt(t, m, "name", "")
				for range len(m.bui.form.name) {
					m = boundPress(m, "backspace")
				}
				want = ""
				if editName == "explicit" {
					want = "custom"
					m = typeText(m, want)
				}
			case "edit":
				want = "FINANCE"
			}
			choose(payroll)
			if m.bui.form.name != want || m.bui.form.add != payroll {
				t.Fatal(m.bui.form.name, m.bui.form.add)
			}
			if editName == "cleared" {
				return // Folder selection must leave the explicitly cleared field alone.
			}
			m.bui.form.sel = boundFormRowAt(t, m, "save", "")
			m = boundPress(m, "enter")
			if len(saved.calls) != 1 || !strings.Contains(saved.calls[0], " "+want+" ") {
				t.Fatal("saved wrong name", saved.calls)
			}
		})
	}
}
