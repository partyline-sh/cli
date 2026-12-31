package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"unicode"
)

// A boundary's rules from the page: create one (`ptln boundary new` and then `add <dir> --to`,
// each folder shown with what its joining restarts and closes before anything is written), and
// edit one (`ptln boundary edit`, then what restarts to apply the new rules, to be confirmed).

// bwRules is the form as the page sends it.
type bwRules struct {
	defaultPresent bool
	EnginesMode    policyMode        `json:"engines_mode,omitempty"`
	ModelsMode     policyMode        `json:"models_mode,omitempty"`
	MCPMode        policyMode        `json:"mcp_mode,omitempty"`
	B              string            `json:"b"` // edit: the boundary's key
	Name           string            `json:"name"`
	Rename         bool              `json:"rename"` // edit: the name was changed; otherwise it is left as it is
	Engines        []string          `json:"engines"`
	Models         []string          `json:"models"`
	DefaultModel   string            `json:"default_model"`
	MCP            []string          `json:"mcp"`
	Folders        []string          `json:"folders"` // create: folders in the person's home
	Plans          map[string]string `json:"plans"`   // create: each folder's plan id, as shown
}

// flags is the form as the command's flags, checked for what cannot be a list item; the
// command's own functions check the rest and say why.
func (f *bwRules) flags() (map[string]string, error) {
	if len(f.Engines) > 32 || len(f.Models) > 64 || len(f.MCP) > 64 || len(f.Folders) > 8 {
		return nil, fmt.Errorf("too many values: at most 32 engines, 64 models, 64 MCP servers and 8 folders")
	}
	for _, e := range f.Engines {
		if err := bwEngine(e); err != nil {
			return nil, err
		}
	}
	for _, m := range append(slices.Clone(f.Models), f.DefaultModel) {
		if strings.ContainsFunc(m, func(r rune) bool { return r == ',' || unicode.IsControl(r) }) || len(m) > 200 {
			return nil, fmt.Errorf("%q is not a model id or pattern", m)
		}
	}
	for _, m := range f.Models {
		if err := checkModelPattern(m); err != nil {
			return nil, err
		}
	}
	for _, s := range f.MCP {
		if err := checkMCPName(s); err != nil {
			return nil, err
		}
	}
	flags := map[string]string{}
	if f.defaultPresent || f.DefaultModel != "" {
		flags["--default-model"] = f.DefaultModel
	}
	for _, p := range []struct {
		flag string
		mode policyMode
		list []string
	}{{"--engines", f.EnginesMode, f.Engines}, {"--models", f.ModelsMode, f.Models}, {"--mcp", f.MCPMode, slices.DeleteFunc(slices.Clone(f.MCP), func(s string) bool { return s == partylineMCP })}} {
		if p.mode != "" && p.mode != policyAny && p.mode != policyList {
			return nil, fmt.Errorf("unknown policy mode %q", p.mode)
		}
		if p.mode != "" || p.list != nil {
			flags[p.flag] = policyFlag(p.mode, p.list)
			if p.flag == "--mcp" {
				flags[p.flag] = mcpPolicyFlag(p.mode, p.list)
			}
		}
	}
	return flags, nil
}

// bwCreatePlans is the boundary the form would add, and each folder's plan for joining it, worked
// out on one reading of the sessions.
func bwCreatePlans(w http.ResponseWriter, r *http.Request, f *bwRules) (acts *boundaryActs, flags map[string]string, g boundaryGroup, folders []string, plans []boundPlan, ok bool) {
	if !bwRead(w, r, f) {
		return
	}
	flags, err := f.flags()
	for _, raw := range f.Folders {
		if err != nil {
			break
		}
		var dir string
		if dir, err = webFolder(raw); err == nil && !slices.Contains(folders, dir) {
			folders = append(folders, dir)
		}
	}
	if err != nil {
		bwRefuse(w, http.StatusBadRequest, err.Error())
		return
	}
	acts = boundaryWebActs()
	if strings.TrimSpace(f.Name) == "" && len(folders) > 0 {
		f.Name = boundaryFolderName(acts.groups(), folders[0])
	}
	if acts.problem != nil {
		if err = acts.problem(); err != nil {
			bwRefuse(w, http.StatusConflict, err.Error())
			return
		}
	}
	if g, err = boundaryNewGroup(acts.groups(), f.Name, flags); err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	// The form's own folders, as `add` would take them one after another: one inside an earlier
	// one is already in the boundary by then.
	for i, dir := range folders {
		var earlier []boundaryFolder
		for _, d := range folders[:i] {
			earlier = append(earlier, boundaryFolder{Path: d})
		}
		if err = joinedFolderError([]boundaryGroup{{Folders: earlier}}, dir); err != nil {
			bwRefuse(w, http.StatusConflict, "boundary not added: "+err.Error())
			return
		}
	}
	rows := acts.fresh()
	for _, dir := range folders {
		plans = append(plans, acts.planFolder(dir, g, rows))
	}
	return acts, flags, g, folders, plans, true
}

func bwViews(g boundaryGroup, plans []boundPlan) []boundaryPlanView {
	out := []boundaryPlanView{}
	for _, p := range plans {
		out = append(out, p.view(g, nil))
	}
	return out
}

// bwSameCommand is the form as `ptln boundary` commands, for the page to show.
func bwSameCommand(g boundaryGroup, folders []string) string {
	cmd := "ptln boundary new " + quoteArg(g.Name) + " --engines " + quoteArg(policyFlag(g.EnginesMode, g.Engines)) +
		" --models " + quoteArg(policyFlag(g.ModelsMode, g.Models)) + " --mcp " + quoteArg(mcpPolicyFlag(g.MCPMode, g.MCP))
	if g.DefaultModel != "" {
		cmd += " --default-model " + quoteArg(g.DefaultModel)
	}
	for _, dir := range folders {
		shown := quoteArg(dir)
		if t := tildeHome(dir); strings.HasPrefix(t, "~/") {
			shown = "~/" + quoteArg(t[2:]) // ~ stays outside the quotes, where the shell expands it
		}
		cmd += " && ptln boundary add " + shown + " --to " + quoteArg(g.Name)
	}
	return cmd
}

func boundaryWebCreatePlan(w http.ResponseWriter, r *http.Request) {
	var f bwRules
	if _, _, g, folders, plans, ok := bwCreatePlans(w, r, &f); ok {
		bwJSON(w, http.StatusOK, map[string]any{"plans": bwViews(g, plans), "same": bwSameCommand(g, folders), "off_short": boundaryOffShort})
	}
}

// boundaryWebCreate adds the boundary once every folder's plan is the one shown, then adds the
// folders one by one, each after a fresh check (folderNow). A folder whose plan changed once the
// boundary exists is not added: its new plan comes back as pending, to be confirmed on the
// boundary's page.
func boundaryWebCreate(w http.ResponseWriter, r *http.Request) {
	var f bwRules
	acts, flags, g, folders, plans, ok := bwCreatePlans(w, r, &f)
	if !ok {
		return
	}
	for i, p := range plans {
		v := p.view(g, nil)
		switch {
		case v.Refused != "":
			bwJSON(w, http.StatusConflict, map[string]any{"error": "not possible: " + tildeHome(folders[i]) + ": " + v.Refused, "plans": bwViews(g, plans)})
			return
		case f.Plans[folders[i]] != v.ID:
			bwJSON(w, http.StatusConflict, map[string]any{"changed": true, "error": planChangedNote, "plans": bwViews(g, plans)})
			return
		}
	}
	printed, err := acts.create(f.Name, flags)
	if err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	notes := []string{"Boundary " + g.Name + " added."}
	if warning := boundaryUpgradeWarning(printed); warning != "" {
		notes = append(notes, warning)
	}
	key := g.key()
	for i, dir := range folders {
		groups := acts.groups()
		gi, err := findGroup(groups, g.Name)
		if err != nil {
			notes = append(notes, err.Error())
			break
		}
		res, now := acts.folderNow(dir, groups[gi], plans[i])
		if i == 0 && (res.Changed || len(res.Failed) > 0) {
			// Its first folder did not join: the boundary goes again, so none is left with no folder.
			if _, err := acts.rmGroup(groups[gi]); err != nil {
				notes = append(notes, "and it could not be removed again: "+err.Error())
			}
			bwJSON(w, http.StatusConflict, map[string]any{"changed": res.Changed, "error": "Nothing was created: " + res.Note + " " + strings.Join(notes[1:], " "),
				"plans": bwViews(g, []boundPlan{now})})
			return
		}
		if res.Changed {
			bwJSON(w, http.StatusOK, map[string]any{"created": true, "b": groups[gi].key(), "note": strings.Join(notes, " "),
				"pending": map[string]any{"folder": dir, "plan": now.view(groups[gi], nil), "error": res.Note}})
			return
		}
		notes = append(notes, res.Note)
	}
	if gi, err := findGroup(acts.groups(), g.Name); err == nil {
		key = acts.groups()[gi].key()
	}
	bwJSON(w, http.StatusOK, map[string]any{"created": true, "b": key, "note": strings.Join(notes, " ")})
}

// boundaryWebEdit saves the rules through `ptln boundary edit`'s own function. When the rules
// changed and sessions in it restart or close to apply them, that plan comes back, as the menu's
// form shows it after Save.
func boundaryWebEdit(w http.ResponseWriter, r *http.Request) {
	var f bwRules
	if !bwRead(w, r, &f) {
		return
	}
	flags, err := f.flags()
	if err == nil && len(f.Folders) > 0 {
		err = fmt.Errorf("folders are added and taken out on their own, not with the rules")
	}
	if err != nil {
		bwRefuse(w, http.StatusBadRequest, err.Error())
		return
	}
	acts := boundaryWebActs()
	g, err := bwGroup(acts, f.B)
	if err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	name := g.Name
	if f.Rename { // only a name the person changed (or cleared, which the page asks first) is sent
		name = strings.TrimSpace(f.Name)
		flags["--name"] = name
	}
	printed, err := acts.edit(g, flags)
	if err != nil {
		bwRefuse(w, http.StatusConflict, err.Error())
		return
	}
	groups := acts.groups()
	gi := slices.IndexFunc(groups, func(h boundaryGroup) bool {
		return name != "" && strings.EqualFold(h.Name, name) || len(g.Folders) > 0 && len(h.Folders) > 0 && h.Folders[0].Path == g.Folders[0].Path
	})
	out := map[string]any{"note": "Boundary " + g.title() + " saved.", "uncovered": orEmpty(uncoveredList(printed))}
	if gi >= 0 {
		ng := groups[gi]
		out["note"] = "Boundary " + ng.title() + " saved."
		out["b"] = ng.key()
		if ng.rulesHash() != g.rulesHash() {
			p := boundaryRestartPlan(ng, acts.fresh())
			if slices.ContainsFunc(p.steps, func(s boundStep) bool { return s.kind == stepRestart || s.kind == stepClose }) {
				out["restart"] = p.view(ng, nil)
			}
		}
	}
	if warning := boundaryUpgradeWarning(printed); warning != "" {
		out["note"] = out["note"].(string) + " " + warning
	}
	bwJSON(w, http.StatusOK, out)
}

// Preserve omitted fields on edit, including the ability to explicitly clear a default.
func (f *bwRules) UnmarshalJSON(data []byte) error {
	type plain bwRules
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(data, &fields); err != nil {
		return err
	}
	var value plain
	if err := strictJSON(data, &value); err != nil {
		return err
	}
	*f = bwRules(value)
	_, f.defaultPresent = fields["default_model"]
	return nil
}

// Keep the format transition warning in save results without echoing command output.
func boundaryUpgradeWarning(printed string) string {
	for _, line := range strings.Split(printed, "\n") {
		if strings.HasPrefix(line, "The boundaries file now holds ") {
			return line
		}
	}
	return ""
}
