package flyway

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// The checksums below were read from flyway_schema_history after
// `flyway migrate` with Flyway 13.13.0 (flyway/flyway:13.13.0 image, lab
// Postgres) on exactly these files, with placeholders.col=id.
const (
	v1SQL   = "CREATE TABLE t1 (id int);\n"
	v2SQL   = "CREATE TABLE t2 (id int);\r\n-- comment ä\n"
	viewSQL = "\uFEFFCREATE VIEW v1 AS\r\nSELECT ${col} AS c\r\n  FROM t1;\n\n"

	v1Sum      int32 = -1030005526
	v2Sum      int32 = 53680981
	viewSum    int32 = -148026107 // after placeholder replacement (the checksum Flyway records)
	viewRawSum int32 = 788172887  // the file as written (Flyway's "equivalent" checksum)
)

func TestFlywayChecksum_MatchesFlyway(t *testing.T) {
	for _, c := range []struct {
		text string
		want int32
	}{{v1SQL, v1Sum}, {v2SQL, v2Sum}, {viewSQL, viewRawSum}, {strings.ReplaceAll(viewSQL, "${col}", "id"), viewSum}} {
		if got := checksum(c.text); got != c.want {
			t.Errorf("checksum(%q) = %d, want %d (Flyway 13.13.0)", c.text, got, c.want)
		}
	}
}

// historyDir writes V1, V2 and R__view with flyway.placeholders.col=col.
func historyDir(t *testing.T, col string, extra ...string) string {
	t.Helper()
	dir := t.TempDir()
	write(t, dir, "flyway.conf", "flyway.locations=filesystem:sql\nflyway.placeholders.col="+col+"\n")
	write(t, dir, "sql/V1__one.sql", v1SQL)
	write(t, dir, "sql/V2__two.sql", v2SQL)
	write(t, dir, "sql/R__view.sql", viewSQL)
	for i := 0; i+1 < len(extra); i += 2 {
		write(t, dir, extra[i], extra[i+1])
	}
	return dir
}

func sum(v int32) *int32 { return &v }

func applied(rows ...source.FlywayApplied) *source.History {
	for i := range rows {
		rows[i].InstalledRank = i + 1
		if rows[i].Type == "" {
			rows[i].Type = "SQL"
		}
	}
	return &source.History{Flyway: rows}
}

var (
	rowV1   = source.FlywayApplied{Version: "1", Description: "one", Script: "V1__one.sql", Checksum: sum(v1Sum), Success: true}
	rowV2   = source.FlywayApplied{Version: "2", Description: "two", Script: "V2__two.sql", Checksum: sum(v2Sum), Success: true}
	rowView = source.FlywayApplied{Description: "view", Script: "R__view.sql", Checksum: sum(viewSum), Success: true}
)

func loadHistory(t *testing.T, dir string, h *source.History) (source.Result, error) {
	t.Helper()
	return Adapter{}.Load(source.Options{Dir: dir, ToolVersion: "13.13.0", Pending: source.Pending{History: true, Applied: h}})
}

func wantPending(t *testing.T, dir string, h *source.History, want ...string) source.Result {
	t.Helper()
	r, err := loadHistory(t, dir, h)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(r.Source.Pending, want) && (len(want) > 0 || len(r.Source.Pending) > 0) {
		t.Errorf("pending %v, want %v", r.Source.Pending, want)
	}
	return r
}

func TestFlywayHistory_OnlyNewerVersions(t *testing.T) {
	dir := historyDir(t, "id")
	r := wantPending(t, dir, applied(rowV1), "2", "R:view")
	wantShape(t, r, "tx sql/V2__two.sql:1", "tx sql/R__view.sql:1")
	if r.Source.Config["pending"] != "history" || r.Source.Config["history.table"] != "public.flyway_schema_history" {
		t.Errorf("config %v", r.Source.Config)
	}
	wantPending(t, dir, applied(rowV1, rowV2, rowView))
	// A missing history table: nothing is applied.
	wantPending(t, dir, &source.History{Missing: true}, "1", "2", "R:view")
	// Review of #305: Flyway 13.13.0 refuses a non-empty schema without a history
	// table (baselineOnMigrate is off): NON_EMPTY_SCHEMA_WITHOUT_SCHEMA_HISTORY_TABLE.
	_, err := loadHistory(t, dir, &source.History{Missing: true, NonEmptySchema: true})
	wantSemanticsError(t, err, "", "non-empty schema")
}

// Repeatables are pending when the latest applied row's checksum matches
// neither the placeholder-replaced nor the raw checksum (verified with
// Flyway 13.13.0 `info`: Outdated + Pending after a placeholder change).
func TestFlywayHistory_RepeatableChecksum(t *testing.T) {
	dir := historyDir(t, "id")
	raw := rowView
	raw.Checksum = sum(viewRawSum)
	wantPending(t, dir, applied(rowV1, rowV2, raw))
	stale := rowView
	stale.Checksum = sum(1)
	wantPending(t, dir, applied(rowV1, rowV2, rowView, stale), "R:view") // the latest row decides
	wantPending(t, dir, applied(rowV1, rowV2, stale, rowView))
	wantPending(t, historyDir(t, "1"), applied(rowV1, rowV2, rowView), "R:view")
}

// A failed row blocks, as Flyway's validation does ("Detected failed migration").
func TestFlywayHistory_FailedRowBlocks(t *testing.T) {
	dir := historyDir(t, "id")
	failed := rowV2
	failed.Success = false
	_, err := loadHistory(t, dir, applied(rowV1, failed))
	wantSemanticsError(t, err, "", "Detected failed migration to version 2")
	// Review of #305: Flyway 13.13.0 DbMigrate.migrateGroup only warns about a
	// single failed FUTURE migration (default ignoreMigrationPatterns *:future).
	future := source.FlywayApplied{Version: "3", Description: "three", Script: "V3__three.sql", Checksum: sum(3), Success: false}
	wantPending(t, dir, applied(rowV1, rowV2, future), "R:view")
	// Review of #305: the failed future version is still the last applied one, so an
	// older unapplied version is refused (Flyway marks it ignored and validation fails).
	_, err = loadHistory(t, dir, applied(rowV1, future))
	wantSemanticsError(t, err, "sql/V2__two.sql", "Detected resolved migration not applied to database: 2")
	_, err = loadHistory(t, dir, applied(rowV1, failed, future))
	wantSemanticsError(t, err, "", "Detected failed migration to version 2")
	failedR := rowView
	failedR.Success = false
	_, err = loadHistory(t, dir, applied(rowV1, rowV2, failedR))
	wantSemanticsError(t, err, "", "Detected failed repeatable migration: view")
}

// Flyway's default validation refuses these (each verified with 13.13.0 migrate).
func TestFlywayHistory_ValidationRejects(t *testing.T) {
	older := historyDir(t, "id", "sql/V1_5__mid.sql", "CREATE TABLE t15 (id int);\n")
	_, err := loadHistory(t, older, applied(rowV1, rowV2))
	wantSemanticsError(t, err, "sql/V1_5__mid.sql", "Detected resolved migration not applied to database: 1.5")

	changed := rowV1
	changed.Checksum = sum(7)
	_, err = loadHistory(t, historyDir(t, "id"), applied(changed))
	wantSemanticsError(t, err, "sql/V1__one.sql", "Migration checksum mismatch for migration version 1")

	gone := source.FlywayApplied{Version: "0.5", Description: "gone", Script: "V0_5__gone.sql", Checksum: sum(1), Success: true}
	_, err = loadHistory(t, historyDir(t, "id"), applied(gone, rowV1))
	wantSemanticsError(t, err, "", "Detected applied migration not resolved locally: 0.5")

	goneR := source.FlywayApplied{Description: "gone", Script: "R__gone.sql", Checksum: sum(1), Success: true}
	_, err = loadHistory(t, historyDir(t, "id"), applied(rowV1, goneR))
	wantSemanticsError(t, err, "", "Detected applied migration not resolved locally: repeatable gone")

	undo := source.FlywayApplied{Version: "2", Description: "two", Type: "UNDO_SQL", Success: true}
	_, err = loadHistory(t, historyDir(t, "id"), applied(rowV1, undo))
	wantSemanticsError(t, err, "", "history row 2 has type UNDO_SQL")

	_, err = loadHistory(t, historyDir(t, "id"), nil)
	wantSemanticsError(t, err, "", "history was not read")

	// Review of #305: Flyway 13.13.0 MigrationInfoImpl.descriptionMismatch — a
	// renamed applied migration with unchanged SQL is refused (DESCRIPTION_MISMATCH);
	// the applied side may be abbreviated to 200 characters or the empty marker.
	renamed := rowV1
	renamed.Description = "renamed"
	_, err = loadHistory(t, historyDir(t, "id"), applied(renamed))
	wantSemanticsError(t, err, "sql/V1__one.sql", "Migration description mismatch for migration version 1")
	if !descriptionMismatch("", "x") || descriptionMismatch("", "<< no description >>") || !descriptionMismatch("one", "<< no description >>") {
		t.Error("empty-description marker handled wrongly")
	}
	ł := strings.Repeat("ł", 210) // two bytes, one UTF-16 unit
	if descriptionMismatch(ł, string([]rune(ł)[:197])+"...") {
		t.Error("abbreviation must count UTF-16 units, not bytes")
	}
	long := strings.Repeat("d", 210)
	if descriptionMismatch(long, long[:197]+"...") || !descriptionMismatch(long, long) {
		t.Error("200-character abbreviation handled wrongly")
	}
}

// A baseline marks versions at or below it as applied (Flyway info:
// "Below Baseline", "Ignored (Baseline)"); they are neither pending nor an error.
func TestFlywayHistory_Baseline(t *testing.T) {
	dir := historyDir(t, "id", "sql/V1_5__mid.sql", "CREATE TABLE t15 (id int);\n")
	base := source.FlywayApplied{Version: "1.5", Description: "<< Flyway Baseline >>", Type: "BASELINE", Script: "<< Flyway Baseline >>", Success: true}
	wantPending(t, dir, applied(base), "2", "R:view")
}

func TestFlywayHistoryTable(t *testing.T) {
	dir := historyDir(t, "id")
	write(t, dir, "flyway.conf", "flyway.locations=filesystem:sql\nflyway.table=my_history\n")
	ht, err := Adapter{}.HistoryTable(source.Options{Dir: dir, ToolVersion: "13.13.0"})
	if err != nil || ht != (source.HistoryTable{Tool: "flyway", Schema: "public", Table: "my_history"}) {
		t.Errorf("HistoryTable = %+v, %v", ht, err)
	}
	// #292: the table is in the default schema, and so is the recorded name.
	write(t, dir, "flyway.conf", "flyway.locations=filesystem:sql\nflyway.placeholders.col=id\nflyway.schemas=app\n")
	ht, err = Adapter{}.HistoryTable(source.Options{Dir: dir, ToolVersion: "13.13.0"})
	if err != nil || ht != (source.HistoryTable{Tool: "flyway", Schema: "app", Table: "flyway_schema_history"}) {
		t.Errorf("HistoryTable = %+v, %v", ht, err)
	}
	r, err := loadHistory(t, dir, &source.History{Table: ht, Missing: true})
	if err != nil || r.Source.Config["history.table"] != "app.flyway_schema_history" {
		t.Errorf("history.table = %q, %v", r.Source.Config["history.table"], err)
	}
	// Schemas other than the default one stay refused (review of #305).
	for _, conf := range []string{"flyway.schemas=app,other\n", "flyway.defaultSchema=app\nflyway.schemas=public\n"} {
		write(t, dir, "flyway.conf", "flyway.locations=filesystem:sql\n"+conf)
		_, err = loadHistory(t, dir, &source.History{Table: ht, Missing: true})
		wantSemanticsError(t, err, "flyway.conf", "schemas")
	}
}

// Review of #305: settings that change Flyway's history validation are not
// modelled; with --pending history they are refused instead of assumed default.
func TestFlywayHistory_RefusesValidationSettings(t *testing.T) {
	for _, line := range []string{"flyway.ignoreMigrationPatterns=", "flyway.validateOnMigrate=false", "flyway.baselineOnMigrate=true", "flyway.baselineVersion=3"} {
		dir := historyDir(t, "id")
		conf := filepath.Join(dir, "flyway.conf")
		old, _ := os.ReadFile(conf)
		if err := os.WriteFile(conf, append(old, []byte(line+"\n")...), 0o600); err != nil {
			t.Fatal(err)
		}
		_, err := loadHistory(t, dir, applied(rowV1))
		wantSemanticsError(t, err, "flyway.conf", "history validation")
	}
	// Review of #305: several schemas are checked by Flyway's preflight; not modelled.
	dir := historyDir(t, "id")
	conf := filepath.Join(dir, "flyway.conf")
	old, _ := os.ReadFile(conf)
	if err := os.WriteFile(conf, append(old, []byte("flyway.schemas=public,tenant\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := loadHistory(t, dir, applied(rowV1))
	wantSemanticsError(t, err, "flyway.conf", "several schemas")
	// Review of #305: a configured schema other than the default schema is not checked either.
	dir = historyDir(t, "id")
	conf = filepath.Join(dir, "flyway.conf")
	old, _ = os.ReadFile(conf)
	if err := os.WriteFile(conf, append(old, []byte("flyway.defaultSchema=public\nflyway.schemas=tenant\n")...), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = loadHistory(t, dir, applied(rowV1))
	wantSemanticsError(t, err, "flyway.conf", "schemas")
}
