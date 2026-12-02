package store

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/pgairlock/pgairlock/internal/migsource"
	"github.com/pgairlock/pgairlock/internal/policy"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// Source is a change request's migration source (migration sources spec): a
// tool's settings and its files (path → content under a virtual root). A
// change has either single files (V/U) or a source.
type Source struct {
	migsource.Spec
	Files map[string][]byte
}

// validateSource checks the settings and the files (paths and limits), not
// the migrations themselves (the app loads them before storing).
func validateSource(src Source) error {
	if _, _, err := src.Resolve(); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	if err := migsource.ValidFiles(src.Files); err != nil {
		return fmt.Errorf("store: %w", err)
	}
	return nil
}

// validateInput accepts single files or a source, not both and not neither.
func validateInput(files []File, src *Source) error {
	if src == nil {
		return validateFiles(files)
	}
	if len(files) > 0 {
		return errors.New("store: a change has single files or a migration source, not both")
	}
	return validateSource(*src)
}

func writeSource(ctx context.Context, tx pgx.Tx, crID int64, src Source) error {
	if _, err := tx.Exec(ctx, `DELETE FROM source_files WHERE cr_id = $1`, crID); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO change_sources (cr_id, tool, tool_version, pending, prisma_parse, dir)
		VALUES ($1,$2,$3,$4,$5,$6) ON CONFLICT (cr_id) DO UPDATE SET tool = $2, tool_version = $3, pending = $4,
		prisma_parse = $5, dir = $6`, crID, src.Tool, src.ToolVersion, src.Pending, src.PrismaParse, src.Dir); err != nil {
		return err
	}
	for p, body := range src.Files {
		if _, err := tx.Exec(ctx, `INSERT INTO source_files (cr_id, path, sha, body) VALUES ($1,$2,$3,$4)`,
			crID, p, proof.FileSHA(body), body); err != nil {
			return err
		}
	}
	return nil
}

// readSource returns the change's source, or nil for a single-file change.
func readSource(ctx context.Context, q Querier, crID int64) (*Source, error) {
	var src Source
	err := q.QueryRow(ctx, `SELECT tool, tool_version, pending, prisma_parse, dir FROM change_sources WHERE cr_id = $1`, crID).
		Scan(&src.Tool, &src.ToolVersion, &src.Pending, &src.PrismaParse, &src.Dir)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := q.Query(ctx, `SELECT path, body FROM source_files WHERE cr_id = $1`, crID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	src.Files = map[string][]byte{}
	for rows.Next() {
		var p string
		var b []byte
		if err := rows.Scan(&p, &b); err != nil {
			return nil, err
		}
		src.Files[p] = b
	}
	return &src, rows.Err()
}

func hasFiles(ctx context.Context, q Querier, crID int64) (bool, error) {
	var n int
	err := q.QueryRow(ctx, `SELECT count(*) FROM migration_files WHERE cr_id = $1`, crID).Scan(&n)
	return n > 0, err
}

// ChangeSource returns the migration source of a change, or nil when it has single files.
func (s *Store) ChangeSource(ctx context.Context, crID int64) (*Source, error) {
	if _, err := getChange(ctx, s.pool, crID, false); err != nil {
		return nil, err
	}
	return readSource(ctx, s.pool, crID)
}

// EditChangeSource replaces the source of a source change (P-AC20: before a
// proof → draft; after → stale). A single-file change cannot become one.
func (s *Store) EditChangeSource(ctx context.Context, a Actor, crID, expectedVersion int64, src Source) (Change, error) {
	if err := validateSource(src); err != nil {
		return Change{}, err
	}
	return s.transition(ctx, a, crID, expectedVersion, policy.Edit, "",
		func(tx pgx.Tx, c Change, _ int64) error {
			if single, err := hasFiles(ctx, tx, crID); err != nil || single {
				return errors.Join(err, errNotSourceChange)
			}
			return writeSource(ctx, tx, crID, src)
		}, nil)
}

var (
	errNotSourceChange = errors.New("store: this change has single files, not a migration source")
	errSourceChange    = errors.New("store: this change has a migration source, not single files")
)

// sourceManifest sets the v2 description of the change's source on m: the
// script the shared loader builds from the stored files and settings. A
// source that no longer loads (a newer engine refuses it) gets an empty
// description, so no recorded manifest matches it and its proof is stale.
func sourceManifest(m *proof.Manifest, src Source) {
	m.Schema, m.Files, m.Source, m.Segments, m.ScriptSHA = proof.SchemaManifestV2, nil, nil, nil, ""
	res, err := migsource.LoadFiles(src.Spec, src.Files)
	if err != nil {
		return
	}
	d, err := migsource.Describe(res)
	if err != nil {
		return
	}
	m.Source, m.Segments, m.ScriptSHA = &d.Source, d.Segments, d.ScriptSHA
}
