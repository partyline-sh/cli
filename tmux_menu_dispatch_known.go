package main

import (
	"cmp"
	"slices"

	eng "partyline.sh/partyline/internal/engine"
)

// The models the form offers for an engine without asking it. claude and codex list nothing, so
// the Model field would otherwise hold the default alone: these are the ids the engine was
// actually used with on this machine (the usage index, read as it stands: no history is read
// here) and the names the loop settings already offer for it (modelCatalog). No table of model
// names is kept here.

// dispatchUsedMax is how many used models the list offers.
const dispatchUsedMax = 8

func dispatchKnownModels(engine string) dispatchKnown {
	var known dispatchKnown
	_ = withUsageIndex(func(_ *usageIndex, rows []usageRow) ([]usageRow, error) {
		known.used = dispatchUsedModels(engine, rows)
		return nil, nil
	})
	for _, e := range modelCatalog() {
		for _, m := range e.Models {
			if e.Name == engine && eng.ValidateModel(m.Name) == nil {
				known.aliases = append(known.aliases, m.Name)
			}
		}
	}
	return known
}

// dispatchUsedModels is the model ids engine's rows name, the one used most recently first and,
// among those last used on the same day, the one used most; at most dispatchUsedMax.
func dispatchUsedModels(engine string, rows []usageRow) []string {
	type use struct {
		day    string
		tokens int64
	}
	by := map[string]use{}
	for _, r := range rows {
		if r.Engine != engine || eng.ValidateModel(r.Model) != nil {
			continue
		}
		u := by[r.Model]
		if u.tokens += r.fresh(); r.Day > u.day {
			u.day = r.Day
		}
		by[r.Model] = u
	}
	ids := make([]string, 0, len(by))
	for id := range by {
		ids = append(ids, id)
	}
	slices.SortFunc(ids, func(a, b string) int {
		return cmp.Or(cmp.Compare(by[b].day, by[a].day), cmp.Compare(by[b].tokens, by[a].tokens), cmp.Compare(a, b))
	})
	return ids[:min(len(ids), dispatchUsedMax)]
}
