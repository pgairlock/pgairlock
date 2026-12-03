// Package catalog registers every catalog attack. Import it for its side effect.
package catalog

import (
	_ "github.com/pgairlock/pgairlock/pkg/engine/attack/atk001"
	_ "github.com/pgairlock/pgairlock/pkg/engine/attack/atk003"
	_ "github.com/pgairlock/pgairlock/pkg/engine/attack/atk004"
	_ "github.com/pgairlock/pgairlock/pkg/engine/attack/atk005a"
	_ "github.com/pgairlock/pgairlock/pkg/engine/attack/atk005b"
	_ "github.com/pgairlock/pgairlock/pkg/engine/attack/atk006"
)
