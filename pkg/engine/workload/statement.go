package workload

import (
	"fmt"
	"strings"
	"unicode"
)

// txControl are the leading keywords of transaction-control statements.
var txControl = map[string]bool{
	"BEGIN": true, "START": true, "COMMIT": true, "END": true, "ROLLBACK": true,
	"ABORT": true, "SAVEPOINT": true, "RELEASE": true,
}

// checkStatement rejects a template that is not exactly one statement or
// that controls transactions. A replay worker reuses its connection: an
// explicit transaction cut short by statement_timeout would leave it aborted
// and fail every later query on it, so templates run in autocommit only.
// The check is lexical (quotes, dollar quotes and comments are skipped); it
// does not parse SQL.
func checkStatement(sql string) error {
	words, extra := scanStatement(sql)
	if extra {
		return fmt.Errorf("must be a single statement (found ';' before the end)")
	}
	if len(words) > 0 && (txControl[words[0]] || words[0] == "PREPARE" && len(words) > 1 && words[1] == "TRANSACTION") {
		return fmt.Errorf("must not control transactions (%s): templates run in autocommit", words[0])
	}
	return nil
}

// scanStatement returns the first two upper-cased words outside quotes and
// comments, and whether any non-blank text follows a ';'.
func scanStatement(sql string) (words []string, extra bool) {
	ended := false
	for i := 0; i < len(sql); {
		c := sql[i]
		switch {
		case c == '-' && strings.HasPrefix(sql[i:], "--"):
			if j := strings.IndexByte(sql[i:], '\n'); j >= 0 {
				i += j + 1
			} else {
				i = len(sql)
			}
			continue
		case c == '/' && strings.HasPrefix(sql[i:], "/*"):
			i = skipBlockComment(sql, i)
			continue
		case unicode.IsSpace(rune(c)):
			i++
			continue
		}
		if ended {
			return words, true
		}
		switch {
		case c == ';':
			ended = true
			i++
		case c == '\'' || c == '"':
			i = skipQuoted(sql, i, c)
		case c == '$' && dollarTag(sql[i:]) != "":
			tag := dollarTag(sql[i:])
			if j := strings.Index(sql[i+len(tag):], tag); j >= 0 {
				i += len(tag) + j + len(tag)
			} else {
				i = len(sql)
			}
		case isWordByte(c):
			j := i
			for j < len(sql) && isWordByte(sql[j]) {
				j++
			}
			if len(words) < 2 {
				words = append(words, strings.ToUpper(sql[i:j]))
			}
			i = j
		default:
			if len(words) < 2 {
				words = append(words, "") // punctuation ends the leading keywords
			}
			i++
		}
	}
	return words, false
}

func isWordByte(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c >= 0x80
}

// skipQuoted skips a '...' or "..." token; a doubled quote is an escape.
func skipQuoted(sql string, i int, q byte) int {
	for i++; i < len(sql); i++ {
		if sql[i] == q {
			if i+1 < len(sql) && sql[i+1] == q {
				i++
				continue
			}
			return i + 1
		}
	}
	return len(sql)
}

// skipBlockComment skips a (nested) /* ... */ comment.
func skipBlockComment(sql string, i int) int {
	depth := 0
	for i < len(sql) {
		switch {
		case strings.HasPrefix(sql[i:], "/*"):
			depth++
			i += 2
		case strings.HasPrefix(sql[i:], "*/"):
			depth--
			i += 2
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return len(sql)
}

// dollarTag returns the opening $tag$ at the start of s, or "" when s starts
// with a parameter placeholder ($1) or a plain '$'.
func dollarTag(s string) string {
	for j := 1; j < len(s); j++ {
		c := s[j]
		if c == '$' {
			return s[:j+1]
		}
		if !(c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= 0x80 || j > 1 && c >= '0' && c <= '9') {
			return ""
		}
	}
	return ""
}
