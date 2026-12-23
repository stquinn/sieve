package lang

import (
	"errors"
	"io"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"
)

// yamlCandidate marks the tier-1 row whose pre-filter only suggests YAML, so
// DetectByHeuristics delegates structural confirmation to yamlDocuments.confirms.
const yamlCandidate = "yaml_candidate"

// yamlCandidateRe is the cheap pre-filter for YAML: an identifier-shaped key
// followed by a colon at line start (optionally after a sequence dash).
var yamlCandidateRe = regexp.MustCompile(`(?m)^[\t ]*(?:-[ \t]+)?[A-Za-z_][\w.-]*:(?:[ \t]|$)`)

// yamlShape confirms YAML by parsing the full document stream with yaml.v3 and
// requiring every document to carry structural YAML cues that prose and
// markdown do not produce.
type yamlShape struct{}

var yamlDocuments yamlShape

var (
	yamlKeyRe           = regexp.MustCompile(`^\S+$`)
	yamlPlainKeyRe      = regexp.MustCompile(`^[a-z_]`)
	yamlSemicolonLineRe = regexp.MustCompile(`(?m);[\t ]*$`)
	yamlMarkdownSignals = []*regexp.Regexp{
		regexp.MustCompile(`(?m)^##+\s+`),
		regexp.MustCompile(`(?m)^>\s+`),
		regexp.MustCompile(`(?m)\*\*([^\*\n]+)\*\*|__([^\_\n]+)__`),
		regexp.MustCompile("(?m)`([^`\n]+)`"),
		regexp.MustCompile(`\[[^\]\n]+\]\(https?://[^"'\s)]+\)`),
		regexp.MustCompile(`(?m)!\[([^\]\n]*)\]\([^)\n]+\)`),
		regexp.MustCompile("(?m)^\\x60{3,4}[a-zA-Z0-9_-]*\\r?\\n"),
		regexp.MustCompile(`(?m)^[\t ]*\|(?:\s*:?-+:?\s*\|)+\s*$`),
	}
)

// matches reports whether src passes the YAML pre-filter and full structural
// confirmation.
func (y yamlShape) matches(src string) bool {
	return yamlCandidateRe.MatchString(src) && y.confirms(src)
}

// confirms decodes every YAML document in src and returns true only when at
// least one document is present, every document is a block mapping or block
// sequence whose mapping keys contain no whitespace, and every document
// independently satisfies a non-markdown YAML shape.
func (y yamlShape) confirms(src string) bool {
	dec := yaml.NewDecoder(strings.NewReader(src))
	docs := 0
	for {
		var doc yaml.Node
		err := dec.Decode(&doc)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return false
		}
		if doc.Kind != yaml.DocumentNode || len(doc.Content) != 1 {
			return false
		}
		root := doc.Content[0]
		if root.Kind != yaml.MappingNode && root.Kind != yaml.SequenceNode {
			return false
		}
		if root.Style == yaml.FlowStyle {
			return false
		}
		if !y.validMappingKeys(root) {
			return false
		}
		if !y.documentQualifies(root, src) {
			return false
		}
		docs++
	}
	return docs > 0
}

// validMappingKeys recursively checks that every mapping key in node is a
// non-empty scalar with no whitespace (matching yamlKeyRe) or a YAML merge
// key (`<<`).
func (y yamlShape) validMappingKeys(node *yaml.Node) bool {
	switch node.Kind {
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			key, val := node.Content[i], node.Content[i+1]
			if key.Kind != yaml.ScalarNode {
				return false
			}
			if key.Tag != "!!merge" && !yamlKeyRe.MatchString(key.Value) {
				return false
			}
			if !y.validMappingKeys(val) {
				return false
			}
		}
	case yaml.SequenceNode:
		for _, el := range node.Content {
			if !y.validMappingKeys(el) {
				return false
			}
		}
	}
	return true
}

// documentQualifies reports whether a single decoded document root exhibits
// structure that distinguishes YAML from markdown and prose.
func (y yamlShape) documentQualifies(root *yaml.Node, src string) bool {
	if y.hasQualifyingSequenceOfMappings(root) {
		return true
	}
	if y.hasNestedMapping(root) {
		return true
	}
	if y.hasIndentedSequence(root) {
		return true
	}
	return y.isQualifyingFlatMapping(root, src)
}

// hasQualifyingSequenceOfMappings reports whether node or any mapping value
// inside it is a block sequence of mappings where at least one element has two
// or more keys or a nested container value.
func (y yamlShape) hasQualifyingSequenceOfMappings(node *yaml.Node) bool {
	switch node.Kind {
	case yaml.SequenceNode:
		if y.isQualifyingMappingSequence(node) {
			return true
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(node.Content); i += 2 {
			val := node.Content[i+1]
			if val.Kind == yaml.SequenceNode && y.isQualifyingMappingSequence(val) {
				return true
			}
			if y.hasQualifyingSequenceOfMappings(val) {
				return true
			}
		}
	}
	return false
}

// isQualifyingMappingSequence reports whether seq is a non-empty block sequence
// whose elements are all mappings and where at least one element carries
// multiple keys or a nested mapping/sequence value.
func (y yamlShape) isQualifyingMappingSequence(seq *yaml.Node) bool {
	if seq.Kind != yaml.SequenceNode || seq.Style == yaml.FlowStyle || len(seq.Content) == 0 {
		return false
	}
	hasRichElement := false
	for _, el := range seq.Content {
		if el.Kind != yaml.MappingNode {
			return false
		}
		if len(el.Content)/2 >= 2 {
			hasRichElement = true
			continue
		}
		for i := 0; i+1 < len(el.Content); i += 2 {
			v := el.Content[i+1]
			if v.Kind == yaml.MappingNode || v.Kind == yaml.SequenceNode {
				hasRichElement = true
				break
			}
		}
	}
	return hasRichElement
}

// hasNestedMapping reports whether any mapping key in node holds a block
// mapping value.
func (y yamlShape) hasNestedMapping(node *yaml.Node) bool {
	if node.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		val := node.Content[i+1]
		if val.Kind == yaml.MappingNode && val.Style != yaml.FlowStyle {
			return true
		}
	}
	return false
}

// hasIndentedSequence reports whether any mapping key in node holds a block
// sequence indented strictly past its key column. When the sequence holds plain
// values (not a qualifying sequence of mappings), the key must start with a
// lower-case letter or `_`.
func (y yamlShape) hasIndentedSequence(node *yaml.Node) bool {
	if node.Kind != yaml.MappingNode {
		return false
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		key, val := node.Content[i], node.Content[i+1]
		if val.Kind == yaml.SequenceNode && val.Style != yaml.FlowStyle && val.Column > key.Column && len(val.Content) > 0 {
			if yamlPlainKeyRe.MatchString(key.Value) {
				return true
			}
		}
	}
	return false
}

// isQualifyingFlatMapping reports whether root is a block mapping of two or
// more lower-case/`_`-led keys with at least one non-empty scalar value, no
// semicolon-terminated lines, and no markdown signals in src.
func (y yamlShape) isQualifyingFlatMapping(root *yaml.Node, src string) bool {
	if root.Kind != yaml.MappingNode || root.Style == yaml.FlowStyle {
		return false
	}
	if len(root.Content)/2 < 2 {
		return false
	}
	hasValue := false
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, val := root.Content[i], root.Content[i+1]
		if !yamlPlainKeyRe.MatchString(key.Value) {
			return false
		}
		if val.Kind == yaml.ScalarNode && val.Tag != "!!null" && strings.TrimSpace(val.Value) != "" {
			hasValue = true
		}
	}
	if !hasValue {
		return false
	}
	if yamlSemicolonLineRe.MatchString(src) {
		return false
	}
	return !y.hasMarkdownSignal(src)
}

// hasMarkdownSignal reports whether src contains any markdown structural cue.
func (yamlShape) hasMarkdownSignal(src string) bool {
	for _, re := range yamlMarkdownSignals {
		if re.MatchString(src) {
			return true
		}
	}
	return false
}
