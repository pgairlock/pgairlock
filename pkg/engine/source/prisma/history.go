package prisma

import "github.com/pgairlock/pgairlock/pkg/engine/source"

// HistoryTable implements source.HistorySource: _prisma_migrations in the
// connection URL's schema. The URL lives in prisma.config.ts or the
// environment, so only its default, public, is supported (a table in another
// schema is found by the reader and refused: History.Others).
func (Adapter) HistoryTable(opts source.Options) (source.HistoryTable, error) {
	if _, err := resolveVersion(opts, &source.Source{}); err != nil {
		return source.HistoryTable{}, err
	}
	return source.HistoryTable{Tool: "prisma", Schema: "public", Table: "_prisma_migrations"}, nil
}

// selectHistory is `prisma migrate deploy` (prisma-engines schema-engine,
// commands/src/commands/apply_migrations.rs, the same file from 7.0.0 to
// 7.10.1):
//   - a row with neither finished_at nor rolled_back_at blocks the run
//     (L107-L142, P3009), also when its directory is gone;
//   - a directory is pending unless a row that is not rolled back has its name
//     (L36-L45), also when later migrations are applied; applied migrations
//     that changed or are missing on disk are not checked;
//   - without the table, a schema that holds tables is refused
//     (sql_migration_persistence.rs L24-L37, P3005). Prisma checks the schemas
//     its datasource names; any schema counts here, as those are not read.
func selectHistory(dirs []string, h *source.History) ([]string, error) {
	if err := source.CheckHistory(h); err != nil {
		return nil, err
	}
	if h.Missing && h.NonEmptySchema {
		return nil, source.Errorf("", 0, "the database holds tables but no migrations table %s; Prisma refuses to migrate a schema that is not empty (P3005): "+
			"baseline the database first, or select with all or after:<dir>", h.Table)
	}
	applied := map[string]bool{}
	for _, r := range h.Prisma {
		if !r.Finished && !r.RolledBack {
			return nil, source.Errorf("", 0, "Prisma refuses to migrate (P3009): the migration %s failed and is not resolved; "+
				"resolve it with prisma migrate resolve", r.Name)
		}
		if !r.RolledBack {
			applied[r.Name] = true
		}
	}
	var out []string
	for _, d := range dirs {
		if !applied[d] {
			out = append(out, d)
		}
	}
	return out, nil
}
