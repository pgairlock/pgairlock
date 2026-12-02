package flyway

import (
	"regexp"
	"strings"
	"unicode"
)

// Flyway's PostgreSQL non-transactional statement patterns, copied from
// flyway-13.13.0, flyway/flyway@106acda188f75d033976f0eb41025de376667122,
// flyway-database/flyway-database-postgresql/src/main/java/org/flywaydb/database/postgresql/PostgreSQLParser.java#L34-L43
// (used in detectCanExecuteInTransaction, #L146-L168). They are Flyway's rule,
// not PostgreSQL's: REINDEX … CONCURRENTLY on an index or table and DETACH
// PARTITION … CONCURRENTLY are not listed, so Flyway runs them in a
// transaction. Java's Matcher.matches() needs the whole simplified statement
// to match, hence the trailing $.
//
// Not copied: ALTER_TYPE_ADD_VALUE_REGEX, which Flyway applies only when the
// server is older than PostgreSQL 12.
var nonTransactionalPatterns = []*regexp.Regexp{
	regexp.MustCompile(`^(CREATE|DROP) (DATABASE|TABLESPACE|SUBSCRIPTION)$`),
	regexp.MustCompile(`^ALTER SYSTEM$`),
	regexp.MustCompile(`^(CREATE|DROP)( UNIQUE)? INDEX CONCURRENTLY$`),
	regexp.MustCompile(`^REINDEX( VERBOSE)? (SCHEMA|DATABASE|SYSTEM)$`),
	regexp.MustCompile(`^VACUUM$`),
	regexp.MustCompile(`^DISCARD ALL$`),
}

// copyFromStdin is Flyway's COPY_FROM_STDIN_REGEX (same file, #L34): such a
// statement carries an inline data block that pgairlock does not send.
var copyFromStdin = regexp.MustCompile(`^COPY( .*)? FROM STDIN$`)

// transactionalDetectionCutoff is Parser.getTransactionalDetectionCutoff()
// (flyway-core/src/main/java/org/flywaydb/core/internal/parser/Parser.java#L360).
const transactionalDetectionCutoff = 10

// nonTransactional reports whether Flyway marks the statement as unable to run
// in a transaction.
func nonTransactional(sql string) bool {
	return simplifiedMatches(sql, nonTransactionalPatterns...)
}

// simplifiedMatches rebuilds Flyway's "simplified statement" (Parser.java
// #L287-L306): the keyword tokens at parenthesis depth 0, upper-cased and
// joined by one space, checked after each keyword while at most
// transactionalDetectionCutoff keywords have been read. A keyword token is an
// unquoted word made only of letters and underscores; strings, quoted
// identifiers, dollar-quoted bodies and comments are skipped.
func simplifiedMatches(sql string, patterns ...*regexp.Regexp) bool {
	simplified, keywords, depth := "", 0, 0
	r := []rune(sql)
	for i := 0; i < len(r); {
		c := r[i]
		switch {
		case c == '-' && i+1 < len(r) && r[i+1] == '-':
			for i < len(r) && r[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(r) && r[i+1] == '*':
			i = skipBlockComment(r, i)
		case (c == 'E' || c == 'e') && i+1 < len(r) && r[i+1] == '\'':
			i = skipQuoted(r, i+1, '\'', true)
		case c == '\'':
			i = skipQuoted(r, i, '\'', false)
		case c == '"':
			i = skipQuoted(r, i, '"', false)
		case c == '$':
			i = skipDollar(r, i)
		case c == '(':
			depth++
			i++
		case c == ')':
			depth--
			i++
		case c == '_' || unicode.IsLetter(c):
			j := i
			for j < len(r) && (r[j] == '_' || r[j] == '$' || unicode.IsLetter(r[j]) || unicode.IsDigit(r[j])) {
				j++
			}
			word := string(r[i:j])
			i = j
			if i < len(r) && r[i] == '.' { // schema.name: an identifier, not a keyword
				continue
			}
			if !isKeyword(word) || depth != 0 {
				continue
			}
			keywords++
			if keywords > transactionalDetectionCutoff {
				return false
			}
			if simplified != "" {
				simplified += " "
			}
			simplified += strings.ToUpper(word)
			for _, p := range patterns {
				if p.MatchString(simplified) {
					return true
				}
			}
		default:
			i++
		}
	}
	return false
}

func isKeyword(w string) bool {
	for _, c := range w {
		if c != '_' && !unicode.IsLetter(c) {
			return false
		}
	}
	return true
}

func skipBlockComment(r []rune, i int) int {
	depth := 0
	for i < len(r) {
		switch {
		case i+1 < len(r) && r[i] == '/' && r[i+1] == '*':
			depth++
			i += 2
		case i+1 < len(r) && r[i] == '*' && r[i+1] == '/':
			depth--
			i += 2
			if depth == 0 {
				return i
			}
		default:
			i++
		}
	}
	return i
}

// skipQuoted skips a quoted run starting at r[i] == q; a doubled quote is an
// escaped quote, and with backslash a backslash escapes the next rune.
func skipQuoted(r []rune, i int, q rune, backslash bool) int {
	for i++; i < len(r); i++ {
		switch {
		case backslash && r[i] == '\\':
			i++
		case r[i] == q && i+1 < len(r) && r[i+1] == q:
			i++
		case r[i] == q:
			return i + 1
		}
	}
	return i
}

// skipDollar skips $tag$ … $tag$ the way PostgreSQLParser.handleAlternativeStringLiteral does.
func skipDollar(r []rune, i int) int {
	j := i + 1
	for j < len(r) && r[j] != '$' {
		j++
	}
	if j >= len(r) {
		return len(r)
	}
	tag := string(r[i : j+1])
	rest := string(r[j+1:])
	k := strings.Index(rest, tag)
	if k < 0 {
		return len(r)
	}
	return j + 1 + len([]rune(rest[:k])) + len([]rune(tag))
}
