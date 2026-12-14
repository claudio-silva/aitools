package main

import "strings"

// Some agents (Antigravity) accept JSON configs with // and /* */ comments and
// trailing commas, and leave empty files behind. aitools reads such files, but
// rewriting them drops the comments, so commented files are only rewritten
// with --force (the previous version stays in the trash).

// rewriteCommented is set from --force by commands that edit MCP configs.
var rewriteCommented bool

// stripJSONC removes comments and trailing commas outside strings and reports
// whether any comment was found.
func stripJSONC(text string) (string, bool) {
	var out strings.Builder
	hadComment := false
	inString, escaped := false, false
	for i := 0; i < len(text); i++ {
		c := text[i]
		if inString {
			out.WriteByte(c)
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			continue
		}
		switch {
		case c == '"':
			inString = true
			out.WriteByte(c)
		case c == '/' && i+1 < len(text) && text[i+1] == '/':
			hadComment = true
			for i < len(text) && text[i] != '\n' {
				i++
			}
			if i < len(text) {
				out.WriteByte('\n')
			}
		case c == '/' && i+1 < len(text) && text[i+1] == '*':
			hadComment = true
			end := strings.Index(text[i+2:], "*/")
			if end < 0 {
				i = len(text)
			} else {
				i += end + 3
			}
			out.WriteByte(' ')
		default:
			out.WriteByte(c)
		}
	}
	return dropTrailingCommas(out.String()), hadComment
}

// dropTrailingCommas removes a comma followed only by whitespace before } or ].
func dropTrailingCommas(text string) string {
	var out strings.Builder
	inString, escaped := false, false
	for i := 0; i < len(text); i++ {
		c := text[i]
		if inString {
			switch {
			case escaped:
				escaped = false
			case c == '\\':
				escaped = true
			case c == '"':
				inString = false
			}
			out.WriteByte(c)
			continue
		}
		if c == '"' {
			inString = true
		}
		if c == ',' {
			j := i + 1
			for j < len(text) && strings.IndexByte(" \t\r\n", text[j]) >= 0 {
				j++
			}
			if j < len(text) && (text[j] == '}' || text[j] == ']') {
				continue
			}
		}
		out.WriteByte(c)
	}
	return out.String()
}

// jsonHasComments reports whether the JSON file at path contains comments.
func jsonHasComments(path string) bool {
	if !isFile(path) {
		return false
	}
	_, had := stripJSONC(readFile(path))
	return had
}

// guardJSONComments refuses, before anything changes, to edit a commented
// JSON config unless --force allows dropping the comments.
func guardJSONComments(path string) {
	if strings.HasSuffix(path, ".json") && !rewriteCommented && jsonHasComments(path) {
		die("%s contains comments, which aitools would drop when editing it; rerun with --force to rewrite it (the previous version is kept in the trash)", display(path))
	}
}
