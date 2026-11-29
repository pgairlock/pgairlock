package engineadapter

import (
	"context"
	"github.com/jackc/pgx/v5"
	"github.com/pgairlock/pgairlock/internal/store"
	"github.com/pgairlock/pgairlock/pkg/proof"
	"reflect"
	"testing"
)

func TestOptionsTransformations(t *testing.T) {
	e := New(Config{DSN: "unused", Connect: func(context.Context, string) (*pgx.Conn, error) { return nil, nil }})
	c := change(store.File{Kind: "V", Name: "V1.sql", Body: []byte("SELECT 1;")})
	delta := int64(0)
	c.ExpectedTransformations = []proof.Transformation{{Kind: proof.RowCountDelta, Table: "public.t", Delta: &delta}, {Kind: proof.ColumnChanged, Table: "public.t", Column: "a"}}
	got, _, err := e.options(context.Background(), c)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Transformations, c.ExpectedTransformations) {
		t.Fatalf("options lost declarations: %+v", got.Transformations)
	}
}
