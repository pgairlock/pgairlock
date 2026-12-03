package flyway

import (
	"hash/crc32"
	"os"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

// HistoryTable implements source.HistorySource: flyway.table (default
// flyway_schema_history) in the default schema, which this adapter only
// supports as public.
func (Adapter) HistoryTable(opts source.Options) (source.HistoryTable, error) {
	if err := checkVersion(opts.ToolVersion); err != nil {
		return source.HistoryTable{}, err
	}
	cfg, _, err := loadConfig(opts)
	if err != nil {
		return source.HistoryTable{}, err
	}
	return source.HistoryTable{Tool: "flyway", Schema: "public", Table: cfg.table}, nil
}

// checksum is Flyway's checksum of one script (ChecksumCalculator.java at
// flyway-13.13.0): CRC32 over the UTF-8 bytes of every line read by
// BufferedReader.readLine (line terminators \n, \r and \r\n dropped), with a
// leading byte order mark removed, as a signed 32-bit integer. Verified
// against flyway_schema_history written by Flyway 13.13.0 (history_test.go).
func checksum(text string) int32 {
	text = strings.TrimPrefix(text, "\uFEFF")
	text = strings.NewReplacer("\r", "", "\n", "").Replace(text)
	return int32(crc32.ChecksumIEEE([]byte(text)))
}

// selectHistory applies Flyway 13's default migrate rules to the applied
// rows (MigrationInfoServiceImpl.java, validateOnMigrate=true, outOfOrder=false,
// ignoreMigrationPatterns=*:future; each rejection below was reproduced with
// Flyway 13.13.0):
//   - a failed row (success=false) blocks the run;
//   - an applied versioned migration must still resolve with the same checksum;
//     one that no longer resolves is "missing" unless it is newer than every
//     resolved version (future);
//   - a resolved versioned migration that is not applied is pending when it is
//     newer than the last applied version, skipped at or below a baseline, and
//     otherwise rejected (ignored migration);
//   - a repeatable migration is pending unless the latest row for its
//     description has its checksum (after placeholder replacement) or the
//     checksum of the file as written.
func (c config) selectHistory(migs []migration, h *source.History) ([]migration, error) {
	if h == nil {
		return nil, source.Errorf("", 0, "--pending history: the history was not read (internal error: no history supplied)")
	}
	if c.historySetting != nil {
		return nil, c.historySetting
	}
	all, err := selectPending(migs, source.Pending{})
	if err != nil {
		return nil, err
	}
	if h.Missing && h.NonEmptySchema {
		// Flyway 13.13.0 (baselineOnMigrate off): NON_EMPTY_SCHEMA_WITHOUT_SCHEMA_HISTORY_TABLE (review of #305).
		return nil, source.Errorf("", 0, "Flyway refuses to migrate: found non-empty schema %q but no schema history table %s; baseline the database first", h.Table.Schema, h.Table)
	}
	if h.Missing {
		return all, nil
	}
	resolvedV := map[string]migration{}
	resolvedR := map[string]migration{}
	var lastResolved *version
	for _, m := range all {
		if m.kind == 'R' {
			resolvedR[m.desc] = m
			continue
		}
		resolvedV[m.version.key] = m
		lastResolved = &m.version
	}
	rows := slices.Clone(h.Flyway)
	slices.SortStableFunc(rows, func(a, b source.FlywayApplied) int { return a.InstalledRank - b.InstalledRank })
	// Flyway 13.13.0 DbMigrate.migrateGroup: exactly one failed migration that is
	// a FUTURE_FAILED versioned migration (newer than every resolved version) only
	// warns under the default ignoreMigrationPatterns "*:future"; any other failed
	// history is refused (review of #305).
	failedRows := 0
	for _, row := range rows {
		if !row.Success && row.Type != "SCHEMA" {
			failedRows++
		}
	}
	futureFailed := func(row source.FlywayApplied) bool {
		if failedRows != 1 || row.Version == "" {
			return false
		}
		v, err := parseVersion(row.Version)
		return err == nil && (lastResolved == nil || v.compare(*lastResolved) > 0)
	}
	var last, baseline *version
	appliedV := map[string]bool{}
	latestR := map[string]source.FlywayApplied{}
	for _, row := range rows {
		switch row.Type {
		case "SQL", "BASELINE":
		case "SCHEMA":
			continue // Flyway's marker for schemas it created
		default:
			return nil, source.Errorf("", 0, "history row %d has type %s, which pgairlock does not model (supported: SQL, BASELINE, SCHEMA)", row.InstalledRank, row.Type)
		}
		if !row.Success && futureFailed(row) {
			// Flyway warns and migrates the rest, but the failed version still bounds
			// the last applied one (MigrationInfoServiceImpl lastApplied; review of #305).
			if v, err := parseVersion(row.Version); err == nil && (last == nil || v.compare(*last) > 0) {
				last = &v
			}
			continue
		}
		if !row.Success {
			if row.Version == "" {
				return nil, source.Errorf("", 0, "Flyway refuses to migrate: Detected failed repeatable migration: %s (history row %d)", row.Description, row.InstalledRank)
			}
			return nil, source.Errorf("", 0, "Flyway refuses to migrate: Detected failed migration to version %s (%s) (history row %d)", row.Version, row.Description, row.InstalledRank)
		}
		if row.Version == "" {
			latestR[row.Description] = row
			continue
		}
		v, err := parseVersion(row.Version)
		if err != nil {
			return nil, source.Errorf("", 0, "history row %d: %v", row.InstalledRank, err)
		}
		if last == nil || v.compare(*last) > 0 {
			last = &v
		}
		if row.Type == "BASELINE" {
			if baseline == nil || v.compare(*baseline) > 0 {
				baseline = &v
			}
			continue
		}
		appliedV[v.key] = true
		m, ok := resolvedV[v.key]
		if !ok {
			if lastResolved != nil && v.compare(*lastResolved) <= 0 {
				return nil, source.Errorf("", 0, "Flyway refuses to migrate: Detected applied migration not resolved locally: %s", row.Version)
			}
			continue // future
		}
		raw, err := os.ReadFile(m.abs)
		if err != nil {
			return nil, source.Errorf(m.path, 0, "read: %v", err)
		}
		if row.Checksum == nil || *row.Checksum != checksum(string(raw)) {
			return nil, source.Errorf(m.path, 0, "Flyway refuses to migrate: Migration checksum mismatch for migration version %s (applied %s, resolved locally %d)",
				row.Version, fmtChecksum(row.Checksum), checksum(string(raw)))
		}
		if (baseline == nil || v.compare(*baseline) > 0) && descriptionMismatch(m.desc, row.Description) {
			return nil, source.Errorf(m.path, 0, "Flyway refuses to migrate: Migration description mismatch for migration version %s (applied %q, resolved locally %q)",
				row.Version, row.Description, m.desc)
		}
	}
	for desc := range latestR {
		if _, ok := resolvedR[desc]; !ok {
			return nil, source.Errorf("", 0, "Flyway refuses to migrate: Detected applied migration not resolved locally: repeatable %s", desc)
		}
	}
	var out []migration
	for _, m := range all {
		if m.kind == 'R' {
			row, ok := latestR[m.desc]
			if ok {
				same, err := c.sameChecksum(m, row.Checksum)
				if err != nil {
					return nil, err
				}
				if same {
					continue
				}
			}
			out = append(out, m)
			continue
		}
		switch {
		case appliedV[m.version.key], baseline != nil && m.version.compare(*baseline) <= 0:
		case last != nil && m.version.compare(*last) < 0:
			return nil, source.Errorf(m.path, 0, "Flyway refuses to migrate: Detected resolved migration not applied to database: %s (older than the last applied version %s; outOfOrder is off)",
				m.version.display, last.display)
		default:
			out = append(out, m)
		}
	}
	return out, nil
}

// descriptionMismatch is Flyway 13.13.0 MigrationInfoImpl.descriptionMismatch:
// the applied description is the resolved one abbreviated to 200 characters
// (AbbreviationUtils: 197 + "..."), or the marker for an empty description
// (review of #305).
func descriptionMismatch(resolved, applied string) bool {
	if applied == "<< no description >>" {
		return resolved != ""
	}
	// Java counts UTF-16 code units.
	if u := utf16.Encode([]rune(resolved)); len(u) > 200 {
		resolved = string(utf16.Decode(u[:197])) + "..."
	}
	return resolved != applied
}

// sameChecksum: ResolvedMigration.checksumMatches, the checksum after
// placeholder replacement or the "equivalent" checksum of the raw file.
func (c config) sameChecksum(m migration, applied *int32) (bool, error) {
	if applied == nil {
		return false, nil
	}
	raw, err := os.ReadFile(m.abs)
	if err != nil {
		return false, source.Errorf(m.path, 0, "read: %v", err)
	}
	replaced, err := c.substitute(m, string(raw))
	if err != nil {
		return false, err
	}
	return *applied == checksum(replaced) || *applied == checksum(string(raw)), nil
}

func fmtChecksum(c *int32) string {
	if c == nil {
		return "null"
	}
	return strconv.Itoa(int(*c))
}
