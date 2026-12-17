package main

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"

	"go.yaml.in/yaml/v3"
)

// frontmatter is the metadata block of a SKILL.md.
type frontmatter struct {
	fields   map[string]string // scalars as text; nested values flattened
	internal bool              // metadata.internal: hidden unless named
	problem  string            // why strict parsers, such as npx skills, skip the skill
}

var (
	frontmatterRe = regexp.MustCompile(`(?s)^---\r?\n(.*?)\r?\n---`)
	terminalEsc   = regexp.MustCompile(`\x1b(?:\[[0-?]*[ -/]*[@-~]|[\]P^_][^\x07\x1b]*(?:\x07|\x1b\\)?|.)?`)
	asciiNameGap  = regexp.MustCompile(`[^a-z0-9._]+`)
	wordNameGap   = regexp.MustCompile(`[^\p{L}\p{M}\p{N}]+`)
	orphanMarks   = regexp.MustCompile(`(^|-)[\p{M}-]+`)
)

// frontmatterBody returns the YAML between the --- lines. A byte order mark,
// blank lines, and HTML comments may precede it.
func frontmatterBody(text string) (string, bool) {
	text = strings.TrimPrefix(text, "\ufeff")
	rest := text
	for {
		rest = strings.TrimLeft(rest, " \t\r\n")
		if !strings.HasPrefix(rest, "<!--") {
			break
		}
		end := strings.Index(rest[4:], "-->")
		if end == -1 {
			return "", false
		}
		rest = rest[4+end+3:]
	}
	if at := len(text) - len(rest); at > 0 && text[at-1] != '\n' {
		return "", false // the opening --- must start its line
	}
	m := frontmatterRe.FindStringSubmatch(rest)
	if m == nil {
		return "", false
	}
	return m[1], true
}

func parseFrontmatter(path string) frontmatter {
	body, ok := frontmatterBody(readFile(path))
	if !ok {
		return frontmatter{fields: map[string]string{}, problem: "SKILL.md has no frontmatter"}
	}
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(body), &doc); err != nil {
		reason := strings.TrimPrefix(strings.ReplaceAll(err.Error(), "\n", " "), "yaml: ")
		return frontmatter{fields: lenientFields(body), problem: "frontmatter is not valid YAML (" + reason + "); values containing \": \" need quotes"}
	}
	fm := frontmatter{fields: map[string]string{}}
	if len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		fm.problem = "SKILL.md has no frontmatter fields"
		return fm
	}
	root := doc.Content[0]
	seen := map[string]bool{}
	for i := 0; i+1 < len(root.Content); i += 2 {
		key, value := root.Content[i].Value, deref(root.Content[i+1])
		if seen[key] {
			fm.problem = fmt.Sprintf("frontmatter repeats %s", key)
		}
		seen[key] = true
		fm.fields[key] = cleanText(flatten(value))
		if (key == "name" || key == "description") && fm.fields[key] != "" &&
			(value.Kind != yaml.ScalarNode || value.Tag != "!!str" && value.Tag != "!!timestamp") {
			fm.problem = fmt.Sprintf("frontmatter %s is not a string", key)
		}
		if key == "metadata" && value.Kind == yaml.MappingNode {
			for j := 0; j+1 < len(value.Content); j += 2 {
				v := deref(value.Content[j+1])
				if value.Content[j].Value == "internal" && v.Kind == yaml.ScalarNode {
					fm.internal = strings.EqualFold(v.Value, "true") || v.Tag == "!!str" && v.Value == "1"
				}
			}
		}
	}
	return fm
}

func deref(n *yaml.Node) *yaml.Node {
	if n.Kind == yaml.AliasNode && n.Alias != nil && n.Alias.Kind == yaml.ScalarNode {
		return n.Alias
	}
	return n
}

// flatten renders a value on one line, for display.
func flatten(n *yaml.Node) string {
	var parts []string
	switch n.Kind {
	case yaml.ScalarNode:
		if n.Tag == "!!null" {
			return ""
		}
		return n.Value
	case yaml.SequenceNode:
		for _, item := range n.Content {
			parts = append(parts, flatten(item))
		}
	case yaml.MappingNode:
		for i := 0; i+1 < len(n.Content); i += 2 {
			parts = append(parts, n.Content[i].Value+": "+flatten(n.Content[i+1]))
		}
	}
	return strings.Join(parts, ", ")
}

// lenientFields reads "key: value" lines, for frontmatter that is not valid
// YAML but whose meaning is clear, such as an unquoted description with ": ".
func lenientFields(body string) map[string]string {
	fields := map[string]string{}
	current := ""
	for _, line := range strings.Split(body, "\n") {
		if current != "" && (strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t")) {
			fields[current] = cleanText(fields[current] + " " + strings.TrimSpace(line))
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			current = ""
			continue
		}
		current = strings.TrimSpace(key)
		value = strings.TrimSpace(value)
		if len(value) >= 2 && value[0] == value[len(value)-1] && (value[0] == '"' || value[0] == '\'') {
			value = value[1 : len(value)-1]
		}
		fields[current] = cleanText(value)
	}
	return fields
}

// cleanText makes repository text safe to print: one line, without terminal
// escape sequences or control characters.
func cleanText(s string) string {
	s = terminalEsc.ReplaceAllString(s, "")
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\n' || r == '\r' || r == '\t':
			return ' '
		case unicode.IsControl(r):
			return -1
		}
		return r
	}, s)
	return strings.TrimSpace(s)
}

// skillDirName turns a skill's name into its directory name, as npx skills
// does: "My Skill" becomes my-skill. Scripts without Latin letters are kept.
func skillDirName(name string) string {
	lower := strings.ToLower(name)
	ascii := strings.Trim(asciiNameGap.ReplaceAllString(lower, "-"), ".-")
	if strings.ContainsFunc(ascii, func(r rune) bool { return r != '.' && r != '-' && r != '_' }) {
		return strings.TrimRight(truncate(ascii, 255), ".-")
	}
	words := orphanMarks.ReplaceAllString(wordNameGap.ReplaceAllString(lower, "-"), "$1")
	if words = strings.TrimRight(truncate(words, 255), "-"); words != "" {
		return words
	}
	if ascii != "" {
		return ascii
	}
	return "unnamed-skill"
}

func truncate(s string, max int) string {
	if len(s) <= max {
		return s
	}
	for max > 0 && !utf8.RuneStart(s[max]) {
		max--
	}
	return s[:max]
}

// validSkillName reports whether name is already a directory name.
func validSkillName(name string) bool {
	return name != "" && skillDirName(name) == name
}
