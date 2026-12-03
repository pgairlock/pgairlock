package drizzle

import "github.com/pgairlock/pgairlock/pkg/engine/source"

// HistoryTable implements source.HistorySource: drizzle.__drizzle_migrations.
// The drizzle config and the migrate() call can name another table in code
// pgairlock does not read; the reader finds such a table on the clone by its
// columns and it is refused (History.Others).
func (Adapter) HistoryTable(opts source.Options) (source.HistoryTable, error) {
	if err := resolveVersions(opts, &source.Source{Config: map[string]string{}}); err != nil {
		return source.HistoryTable{}, err
	}
	return source.HistoryTable{Tool: "drizzle", Schema: "drizzle", Table: "__drizzle_migrations"}, nil
}

// selectHistory is drizzle-orm's migrator (drizzle-orm/src/pg-core/dialect.ts
// L88-L109, the same from 0.45.0 to 0.45.4): an entry is pending when its
// "when" is greater than the largest created_at, or when the table has no row.
// Neither names nor hashes are compared. An entry no row records with a "when"
// that is not greater is skipped by Drizzle without a word (M-AC7); it is
// refused here, because the proof cannot carry that warning yet (#304).
func selectHistory(j journal, h *source.History) ([]string, error) {
	if err := source.CheckHistory(h); err != nil {
		return nil, err
	}
	rows := map[int64]int{}
	var last int64
	for i, at := range h.Drizzle {
		if at == nil { // sorts first in the migrator's query, so every migration would run again
			return nil, source.Errorf("", 0, "%s has a row with a null created_at: Drizzle would run every migration again", h.Table)
		}
		if i == 0 || *at > last {
			last = *at
		}
		rows[*at]++
	}
	var out []string
	for _, e := range j.Entries {
		switch {
		case len(h.Drizzle) == 0 || e.When > last:
			out = append(out, e.Tag)
		case rows[e.When] > 0:
			rows[e.When]--
		default:
			return nil, source.Errorf(journalPath, 0, "Drizzle will skip %s: %s does not record it and its \"when\" (%d) is not newer than the last applied "+
				"migration (%d); generate it again, or select with all or after:<tag>", e.Tag, h.Table, e.When, last)
		}
	}
	return out, nil
}
