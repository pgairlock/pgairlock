package policy

import (
	"errors"
	"unicode/utf8"
)

// MaxIntent bounds metadata in Unicode characters, not bytes (R08).
const MaxIntent = 2000

func ValidateIntent(intent string) error {
	if utf8.RuneCountInString(intent) > MaxIntent {
		return errors.New("intent is limited to 2000 characters")
	}
	return nil
}
