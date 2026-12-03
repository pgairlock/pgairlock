// Package rules registers every lint rule. Import it for its side effect.
package rules

import (
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules/pga001"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules/pga006"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules/pga007"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules/pga008"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules/pga009"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules/pga010"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules/pga011"
	_ "github.com/pgairlock/pgairlock/pkg/engine/lint/rules/pga012"
)
