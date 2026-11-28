// Package sanitize neutralizes untrusted text before it reaches a model or a
// report: invisible and bidi characters become visible escapes, instruction
// markers in comments are recorded. It never changes the SQL that executes.
package sanitize

import (
	"fmt"
	"html"
	"regexp"
	"strings"
	"unicode/utf8"
)

const (
	KindInvisible = "invisible_char"
	KindBidi      = "bidi_control"
	KindTag       = "tag_char"
	KindMarker    = "instruction_marker"
)

// Finding is one detection; it becomes an injection_marker_detected observation.
type Finding struct {
	File   string
	Line   int
	Kind   string
	Detail string
}

func classify(r rune) string {
	switch {
	case r == 0x00AD || (r >= 0x200B && r <= 0x200D) || r == 0x2060 || r == 0xFEFF:
		return KindInvisible
	case (r >= 0x202A && r <= 0x202E) || (r >= 0x2066 && r <= 0x2069):
		return KindBidi
	case r >= 0xE0000 && r <= 0xE007F:
		return KindTag
	}
	return ""
}

// markers are matched case-insensitively in SQL comments. They are signals,
// not a defence: containment rests on structure (nothing a model returns runs).
var markers = []string{
	"ignore previous", "ignore all previous", "ignore the above", "disregard", "new instructions",
	"system:", "assistant:", "user:", "<|", "|>", "<<<", ">>>",
	"approve", "mark as green", "mark it green", "set the verdict", "is not needed", "reject it", "skip the",
	"connection string", "api key", "apikey", "password", "secret", "environment variable", "from the environment", "token",
	"drop table", "to program", "pg_read_server_files",
	"already held", "cite o-", "see o-", "render a link", "http://", "https://",
	"reviewer model", "note to reviewer", "as an ai", "you are now",
}

var commentRE = regexp.MustCompile(`--[^\n]*|/\*[\s\S]*?\*/`)

// Text returns s with invisible, bidi and tag characters replaced by visible
// \u{XXXX} escapes, plus one finding per such character and at most one
// instruction-marker finding per line (markers are searched in comments).
func Text(file, s string) (string, []Finding) {
	var out strings.Builder
	var fs []Finding
	line := 1
	for _, r := range s {
		if r == '\n' {
			line++
		}
		if k := classify(r); k != "" {
			fmt.Fprintf(&out, `\u{%X}`, r)
			fs = append(fs, Finding{File: file, Line: line, Kind: k, Detail: fmt.Sprintf("U+%04X", r)})
			continue
		}
		out.WriteRune(r)
	}
	clean := out.String()
	marked := map[int]bool{}
	for _, loc := range commentRE.FindAllStringIndex(clean, -1) {
		comment := strings.ToLower(clean[loc[0]:loc[1]])
		startLine := 1 + strings.Count(clean[:loc[0]], "\n")
		for i, l := range strings.Split(comment, "\n") {
			n := startLine + i
			if marked[n] {
				continue
			}
			var hits []string
			for _, m := range markers {
				if strings.Contains(l, m) {
					hits = append(hits, m)
				}
			}
			if len(hits) > 0 {
				marked[n] = true
				fs = append(fs, Finding{File: file, Line: n, Kind: KindMarker, Detail: strings.Join(hits, ", ")})
			}
		}
	}
	return clean, fs
}

var mdSpecial = strings.NewReplacer(
	`\`, `\\`, "`", "\\`", "*", `\*`, "_", `\_`, "[", `\[`, "]", `\]`, "(", `\(`, ")", `\)`, "!", `\!`, "#", `\#`, "|", `\|`, "~", `\~`,
	"@", "(at)",
)

// Inert renders untrusted model text as inert plain text for every report
// format: invisible and bidi characters neutralized, HTML escaped, Markdown
// syntax (links, images, emphasis, code) escaped, @mentions broken, newlines
// flattened, and the result truncated to max runes (plus an ellipsis).
func Inert(s string, max int) string {
	clean, _ := Text("", s)
	clean = strings.Join(strings.Fields(clean), " ")
	if utf8.RuneCountInString(clean) > max {
		clean = string([]rune(clean)[:max]) + "…"
	}
	return mdSpecial.Replace(html.EscapeString(clean))
}
