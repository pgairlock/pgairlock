package lint

import "strings"

// NoTxFile is where a fix puts CREATE INDEX CONCURRENTLY in a pgairlock file.
const NoTxFile = "in a file whose first line is -- pgairlock:no-transaction"

// noTx says the same for a migration tool, which does not read that header
// (package documentation of pkg/engine/source/<tool>).
var noTx = map[string]string{
	"flyway": "alone in its own script (or with executeInTransaction=false in <script>.sql.conf), " +
		"with flyway.postgresql.transactional.lock=false, or the build waits forever for Flyway's own lock transaction",
	"prisma":  "alone in its own migration.sql (before Prisma 7.4.0 a file with several statements is one transaction)",
	"drizzle": "outside Drizzle's migrator, before this migration (the migrator runs everything in one transaction)",
}

// ToolFix is a fix that contains NoTxFile as the tool that runs the migration
// can apply it.
func ToolFix(tool, fix string) string {
	if w, ok := noTx[tool]; ok {
		return strings.Replace(fix, NoTxFile, w, 1)
	}
	return fix
}

// ToolIndexFix is ToolFix for a plain index. One built outside the tool still
// needs its statement in the migration.
func ToolIndexFix(tool, fix string) string {
	fix = ToolFix(tool, fix)
	if tool == "drizzle" {
		fix += "; check pg_index.indisvalid before this migration runs (if the index is invalid, drop it and build it again), " +
			"then write CREATE INDEX IF NOT EXISTS here and suppress PGA001 on it"
	}
	return fix
}
