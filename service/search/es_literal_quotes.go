package search

import (
	"regexp"
	"strings"
)

// エスケープ済みの文字は引用符や括弧として扱わない。
var (
	escapedOrQuoted = regexp.MustCompile(`(?s)\\.|"(?:\\.|[^"\\])*"`)
	escapedOrParen  = regexp.MustCompile(`(?s)\\.|[()]`)
)

// Lucene はグループの終端を探す際に引用符内の括弧も数える。
func escapeQuotedParentheses(query string) string {
	if !strings.Contains(query, `"`) || !strings.ContainsAny(query, "()") {
		return query
	}
	return escapedOrQuoted.ReplaceAllStringFunc(query, func(part string) string {
		if part[0] != '"' {
			return part
		}
		return escapedOrParen.ReplaceAllStringFunc(part, func(token string) string {
			if token == "(" || token == ")" {
				return `\` + token
			}
			return token
		})
	})
}
