package sqlite

// singleStatement reports whether script holds one SQL statement. SQLite's
// driver runs every statement of a script even when it is prepared, so the
// read-only boundary alone would not stop a tail such as
// "PRAGMA query_only = OFF; DROP TABLE t".
//
// A semicolon ends the statement unless it sits inside a string literal, a
// quoted identifier or a comment; only whitespace and comments may follow it.
// This is a lexical check, not a SQL parser: it knows SQLite's quoting rules
// ('...', "...", `...`, [...], -- and /* */) and nothing else.
func singleStatement(script string) bool {
	ended := false
	for i := 0; i < len(script); {
		c := script[i]
		switch {
		case c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f':
			i++
		case c == '-' && i+1 < len(script) && script[i+1] == '-':
			i = skipUntil(script, i+2, "\n")
		case c == '/' && i+1 < len(script) && script[i+1] == '*':
			i = skipUntil(script, i+2, "*/")
		case c == ';':
			ended = true
			i++
		case ended:
			return false
		case c == '\'' || c == '"' || c == '`':
			i = skipQuoted(script, i+1, c)
		case c == '[':
			i = skipUntil(script, i+1, "]")
		default:
			i++
		}
	}
	return true
}

// skipUntil returns the index after the first occurrence of end at or after
// from, or len(s) when it never closes (SQLite reads an unterminated comment
// to the end of the input and rejects an unterminated literal).
func skipUntil(s string, from int, end string) int {
	for i := from; i+len(end) <= len(s); i++ {
		if s[i:i+len(end)] == end {
			return i + len(end)
		}
	}
	return len(s)
}

// skipQuoted returns the index after the closing quote; a doubled quote is an
// escaped quote, not the end.
func skipQuoted(s string, from int, quote byte) int {
	for i := from; i < len(s); i++ {
		if s[i] != quote {
			continue
		}
		if i+1 < len(s) && s[i+1] == quote {
			i++
			continue
		}
		return i + 1
	}
	return len(s)
}
