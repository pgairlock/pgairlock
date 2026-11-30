package render

import (
	"fmt"
	"strings"
	"unicode"
)

// displayText exposes format and control characters without changing source data.
// LF and tab remain available for multiline text; Markdown flattens LF separately.
func displayText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.Is(unicode.Cf, r) || (unicode.IsControl(r) && r != '\n' && r != '\t') {
			fmt.Fprintf(&b, `\u{%X}`, r)
		} else {
			b.WriteRune(r)
		}
	}
	return b.String()
}
