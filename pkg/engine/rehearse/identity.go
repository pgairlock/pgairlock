package rehearse

import (
	"slices"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/engine/plan"
)

// colState is what happened to one before-column (identity = its position in
// the before snapshot, attnum order) by the end of the migration.
type colState int

const (
	colKept      colState = iota // present after under After (same name or renamed by the plan)
	colRecreated                 // dropped by the plan, a column with the same name exists after
	colLost                      // dropped (or gone) and not recreated
)

// colMap maps one before-column to the after side (rehearsal spec, checksum
// column identity).
type colMap struct {
	Before string
	After  string // name after the migration (kept or recreated)
	State  colState
}

func (c colMap) String() string {
	switch c.State {
	case colKept:
		return c.Before + "=" + c.After
	case colRecreated:
		return c.Before + "~" + c.After
	}
	return c.Before + "!"
}

// mapColumns follows each before-column of table through the plan's renames
// and drops, in statement order. A renamed column keeps its identity; a
// dropped column loses it (a column added later under the same name is
// "recreated", never the same identity); a column whose final name is missing
// after the migration is lost.
func mapColumns(p plan.Plan, table string, before, after []string) []colMap {
	cur := make([]string, len(before)) // current name of each identity, "" once dropped
	last := make([]string, len(before))
	copy(cur, before)
	for _, s := range p.Statements {
		switch {
		case s.Kind == parse.KindRename && s.Rename != nil && s.Rename.Object == "column" && s.Rename.Table == table:
			if i := slices.Index(cur, s.Rename.From); i >= 0 {
				cur[i] = s.Rename.To
			}
		case s.Kind == parse.KindAlterTable && s.Table == table:
			for _, c := range s.Alter {
				if c.Op != parse.DropColumn {
					continue
				}
				if i := slices.Index(cur, c.Name); i >= 0 {
					last[i], cur[i] = cur[i], ""
				}
			}
		}
	}
	out := make([]colMap, len(before))
	for i, b := range before {
		switch {
		case cur[i] != "" && slices.Contains(after, cur[i]):
			out[i] = colMap{Before: b, After: cur[i], State: colKept}
		case cur[i] == "" && slices.Contains(after, last[i]) && !slices.Contains(cur, last[i]):
			out[i] = colMap{Before: b, After: last[i], State: colRecreated}
		default:
			out[i] = colMap{Before: b, State: colLost}
		}
	}
	return out
}
