package plan

import (
	"slices"
	"strings"

	"github.com/pgairlock/pgairlock/pkg/engine/parse"
	"github.com/pgairlock/pgairlock/pkg/proof"
)

// ChangeClass summarizes the forward plan. Unknown and restrictive operations
// fail conservatively to one_way. A down plan can make an index/constraint
// removal a contract, but cannot undo information loss or old-reader breakage.
// Matching recreation is structural intent only: ATK-004 proves restoration.
func (p Plan) ChangeClass(down *Plan) proof.ChangeClass {
	class, changed := proof.ClassExpand, false
	restored := restoredObjects(down)
	for _, s := range p.Statements {
		if s.Unknown || s.OneWay {
			return proof.ClassOneWay
		}
		for _, op := range s.Operations {
			switch op {
			case SetOp, TransactionOp:
				continue
			case CreateIndex, CreateIndexConcurrently, CreateTableOp, AddColumnOp:
				// A NOT NULL addition with a default still restricts explicit NULL writes.
				for _, c := range s.Alter {
					if c.Op == parse.AddColumn && c.NotNull {
						return proof.ClassOneWay
					}
				}
			case DropIndexOp, DropIndexConcurrentlyOp:
				for _, name := range s.Drop.Names {
					if !slices.Contains(s.Subjects, restored["index:"+name]) {
						return proof.ClassOneWay
					}
				}
				class = proof.ClassContract
			case DropConstraintOp:
				for _, c := range s.Alter {
					if c.Op == parse.DropConstraint && restored["constraint:"+constraintKey(s.Table, c.Name)] != s.Table {
						return proof.ClassOneWay
					}
				}
				class = proof.ClassContract
			default:
				return proof.ClassOneWay
			}
			changed = true
		}
	}
	if !changed {
		return proof.ClassOneWay
	}
	return class
}

// Track the final set of recreations, not merely the presence of a CREATE
// somewhere in the down file. Unsupported down plans establish no restoration.
func restoredObjects(p *Plan) map[string]string {
	out := map[string]string{}
	if p == nil || p.Unknown() {
		return out
	}
	for _, s := range p.Statements {
		switch s.Kind {
		case parse.KindIndex:
			if !s.Index.IfNotExists {
				schema, _, _ := strings.Cut(s.Table, ".")
				out["index:"+schema+"."+s.Index.Name] = s.Table
			}
		case parse.KindAlterTable:
			for _, c := range s.Alter {
				key := "constraint:" + constraintKey(s.Table, c.Name)
				switch c.Op {
				case parse.AddCheck, parse.AddForeignKey, parse.AddOtherConstraint:
					out[key] = s.Table
				case parse.DropConstraint:
					delete(out, key)
				}
			}
		case parse.KindDrop:
			if s.Drop.Object != "index" {
				return map[string]string{}
			}
			for _, name := range s.Drop.Names {
				delete(out, "index:"+name)
			}
		case parse.KindSet, parse.KindTransaction:
		default:
			// Renames/type changes may invalidate an earlier recreation's identity.
			return map[string]string{}
		}
	}
	return out
}
