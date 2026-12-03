package prisma

import (
	"path/filepath"
	"reflect"
	"testing"

	"github.com/pgairlock/pgairlock/pkg/engine/source"
)

func loadHistory(h *source.History) (source.Result, error) {
	if h != nil {
		h.Table = source.HistoryTable{Tool: "prisma", Schema: "public", Table: "_prisma_migrations"}
	}
	return Adapter{}.Load(source.Options{Dir: filepath.Join("testdata", "cic_mixed"), ToolVersion: "7.10.1",
		Pending: source.Pending{History: true, Applied: h}})
}

// Selection as `prisma migrate deploy` (apply_migrations.rs L36-L45).
func TestPrismaHistory_Selects(t *testing.T) {
	done := func(n string) source.PrismaApplied { return source.PrismaApplied{Name: n, Finished: true} }
	for name, c := range map[string]struct {
		h    source.History
		want []string
	}{
		"no table, empty database": {source.History{Missing: true}, []string{initDir, indexDir}},
		"one applied":              {source.History{Prisma: []source.PrismaApplied{done(initDir)}}, []string{indexDir}},
		"older one not applied":    {source.History{Prisma: []source.PrismaApplied{done(indexDir)}}, []string{initDir}},
		"all applied":              {source.History{Prisma: []source.PrismaApplied{done(initDir), done(indexDir)}}, nil},
		"applied, not on disk":     {source.History{Prisma: []source.PrismaApplied{done("20200101000000_gone"), done(initDir)}}, []string{indexDir}},
		"rolled back is retried": {source.History{Prisma: []source.PrismaApplied{done(initDir), {Name: indexDir, RolledBack: true}}},
			[]string{indexDir}},
		"finished and rolled back is retried": {source.History{Prisma: []source.PrismaApplied{done(initDir), {Name: indexDir, Finished: true, RolledBack: true}}},
			[]string{indexDir}},
		"rolled back, then applied": {source.History{Prisma: []source.PrismaApplied{done(initDir), {Name: indexDir, RolledBack: true}, done(indexDir)}}, nil},
	} {
		r, err := loadHistory(&c.h)
		if err != nil || !reflect.DeepEqual(r.Source.Pending, c.want) || len(r.Script.Segments) != len(c.want) {
			t.Errorf("%s: pending %v, %v; want %v", name, r.Source.Pending, err, c.want)
		}
		if cfg := r.Source.Config; err == nil && (cfg["pending"] != "history" || cfg["history.table"] != "public._prisma_migrations") {
			t.Errorf("%s: config %v", name, cfg)
		}
	}
}

// M-AC6: what Prisma refuses, and what pgairlock cannot establish, is refused.
func TestPrismaHistory_Refuses(t *testing.T) {
	for reason, h := range map[string]*source.History{
		"not read":                   nil,
		"P3009":                      {Prisma: []source.PrismaApplied{{Name: "20200101000000_gone"}}},
		"P3005":                      {Missing: true, NonEmptySchema: true},
		"also has tenant._prisma_mi": {Others: []string{"tenant._prisma_migrations"}},
	} {
		_, err := loadHistory(h)
		wantSemanticsError(t, err, "", 0, reason)
	}
}
