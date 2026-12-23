package lang

import (
	"regexp"
	"strings"
)

// jsdocCandidate marks the tier-1 row whose pre-filter only suggests JSDoc, so
// DetectByHeuristics delegates confirmation to blockComments.confirmsJSDoc.
const jsdocCandidate = "jsdoc_candidate"

// jsdocCandidateRe matches a JSDoc opener (`/**`) or a block-comment line
// carrying a JSDoc tag (` * @typedef`, `@param`, `@property`, `@returns`).
var jsdocCandidateRe = regexp.MustCompile(`(?m)^[\t ]*(?:/\*\*|\*[ \t]+@(?:typedef|param|property|returns)\b)`)

// blockCommentShape recognises JSDoc comments and strips or matches line-anchored
// C-style block comments (`/* ... */` and unclosed `/*` / `/**` comment runs).
type blockCommentShape struct{}

var blockComments blockCommentShape

var (
	codeFenceLineRe        = regexp.MustCompile("(?m)^[\\t ]*(?:\\x60{3,}|~{3,})")
	jsdocOpenerRe          = regexp.MustCompile(`(?m)^[\t ]*/\*\*`)
	jsdocTagRe             = regexp.MustCompile(`@(?:typedef|param|property|returns)\b`)
	jsdocStarTagLineRe     = regexp.MustCompile(`(?m)^[\t ]*\*[ \t]+@(?:typedef|param|property|returns)\b`)
	blockCommentStarRunRe  = regexp.MustCompile(`(?m)^[\t ]*\*[ \t]+.*\r?\n[\t ]*\*[ \t]+`)
	closedBlockCommentRe   = regexp.MustCompile(`(?s)(?m)^[\t ]*/\*.*?\*/`)
	unclosedBlockCommentRe = regexp.MustCompile(`(?m)^[\t ]*/\*+[^\r\n]*(?:\r?\n[\t ]*\*.*)+$`)
)

// confirmsJSDoc reports whether src contains a JSDoc block: either a `/**`
// opener paired with a JSDoc tag, or a run of two or more ` * ` lines with at
// least one ` * @tag` line where every non-blank line starts with `*`. Inputs
// containing a markdown code fence are rejected so notes with fenced JSDoc
// samples stay markdown.
func (blockCommentShape) confirmsJSDoc(src string) bool {
	if codeFenceLineRe.MatchString(src) {
		return false
	}
	if jsdocOpenerRe.MatchString(src) && jsdocTagRe.MatchString(src) {
		return true
	}
	if !blockCommentStarRunRe.MatchString(src) || !jsdocStarTagLineRe.MatchString(src) {
		return false
	}
	for _, line := range strings.Split(src, "\n") {
		trimmed := strings.TrimSpace(line)
		if trimmed != "" && !strings.HasPrefix(trimmed, "*") {
			return false
		}
	}
	return true
}

// strip removes line-anchored C-style block comments (closed `/* ... */` and
// unclosed `/*` or `/**` followed by ` * ` lines). Inline `/*` within prose is
// left intact.
func (blockCommentShape) strip(src string) string {
	s := closedBlockCommentRe.ReplaceAllString(src, "")
	return unclosedBlockCommentRe.ReplaceAllString(s, "")
}

// matches reports whether src contains a line-anchored C-style block comment
// (closed `/* ... */` or unclosed `/*` / `/**` followed by ` * ` lines).
func (blockCommentShape) matches(src string) bool {
	return closedBlockCommentRe.MatchString(src) || unclosedBlockCommentRe.MatchString(src)
}
