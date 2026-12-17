package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// Rules are user-authored instruction files (AGENTS.md, CLAUDE.md, rules
// folders). Sync copies them as logical artifacts; the destination of each
// comes from this fixed map on the target, never from the bundle.

type ruleArtifact struct {
	ID   string // stable ID, e.g. "claude-code:AGENTS.md"
	Path string
	Tree bool // a folder of rule files rather than one file
}

func ruleArtifacts(platform string) []ruleArtifact {
	h := homeDir()
	file := func(id, p string) ruleArtifact { return ruleArtifact{platform + ":" + id, p, false} }
	tree := func(id, p string) ruleArtifact { return ruleArtifact{platform + ":" + id, p, true} }
	switch platform {
	case "agy":
		g := filepath.Join(h, ".gemini")
		return []ruleArtifact{
			file("AGENTS.md", filepath.Join(g, "AGENTS.md")),
			file("GEMINI.md", filepath.Join(g, "GEMINI.md")),
			file("config/AGENTS.md", filepath.Join(agyHome(), "AGENTS.md")),
			file("config/GEMINI.md", filepath.Join(agyHome(), "GEMINI.md")),
			tree("config/rules", filepath.Join(agyHome(), "rules")),
		}
	case "codex":
		return []ruleArtifact{file("AGENTS.md", filepath.Join(codexHome(), "AGENTS.md"))}
	case "claude-code":
		c := filepath.Join(h, ".claude")
		return []ruleArtifact{
			file("CLAUDE.md", filepath.Join(c, "CLAUDE.md")),
			file("AGENTS.md", filepath.Join(c, "AGENTS.md")),
			tree("rules", filepath.Join(c, "rules")),
		}
	case "devin":
		return []ruleArtifact{file("AGENTS.md", filepath.Join(h, ".config", "devin", "AGENTS.md"))}
	case "grok":
		g := grokHome()
		var out []ruleArtifact
		for _, name := range []string{"AGENTS.md", "Agents.md", "AGENT.md", "CLAUDE.md", "Claude.md", "CLAUDE.local.md"} {
			out = append(out, file(name, filepath.Join(g, name)))
		}
		// the desktop app keeps its rules in the folder it had as Cursor, and
		// the terminal agent reads them too
		return append(out, tree("rules", filepath.Join(g, "rules")), tree("cursor-rules", filepath.Join(h, ".cursor", "rules")))
	}
	return nil
}

func findRuleArtifact(platform, id string) (ruleArtifact, bool) {
	for _, a := range ruleArtifacts(platform) {
		if a.ID == id {
			return a, true
		}
	}
	return ruleArtifact{}, false
}

// exactNameExists reports whether a directory entry with exactly this name
// exists: on case-insensitive filesystems os.Stat("Agents.md") also finds
// AGENTS.md, which would export one file under two names.
func exactNameExists(p string) bool {
	entries, err := os.ReadDir(filepath.Dir(p))
	if err != nil {
		return false
	}
	base := filepath.Base(p)
	for _, e := range entries {
		if e.Name() == base {
			return true
		}
	}
	return false
}

// --- rules.json ------------------------------------------------------------------

type ruleRecord struct {
	Platform   string `json:"platform"`
	Artifact   string `json:"artifact"`
	Path       string `json:"path"`
	SHA256     string `json:"sha256"`
	SourceHost string `json:"sourceHost,omitempty"`
}

type rulesState struct {
	Version int          `json:"version"`
	Rules   []ruleRecord `json:"rules"`
}

func rulesFile() string {
	return filepath.Join(stateRoot(), "aitools", "rules.json")
}

func loadRules() *rulesState {
	st := &rulesState{Version: 1}
	raw, err := os.ReadFile(rulesFile())
	if os.IsNotExist(err) {
		return st
	}
	if err != nil {
		die("cannot read %s: %v", display(rulesFile()), err)
	}
	if err := json.Unmarshal(raw, st); err != nil || st.Version != 1 {
		die("%s: unrecognized rules record", display(rulesFile()))
	}
	for i := range st.Rules {
		if r := &st.Rules[i]; r.Platform == formerCursor {
			r.Platform, r.Artifact = "grok", "grok:cursor-rules"
		}
	}
	return st
}

func saveRules(st *rulesState) {
	sort.Slice(st.Rules, func(i, j int) bool { return st.Rules[i].Path < st.Rules[j].Path })
	if st.Rules == nil {
		st.Rules = []ruleRecord{}
	}
	raw, _ := json.MarshalIndent(st, "", "  ")
	writeKept(rulesFile(), string(raw)+"\n")
}

func (st *rulesState) find(p string) *ruleRecord {
	for i := range st.Rules {
		if st.Rules[i].Path == p {
			return &st.Rules[i]
		}
	}
	return nil
}

func (st *rulesState) set(rec ruleRecord) {
	if old := st.find(rec.Path); old != nil {
		*old = rec
		return
	}
	st.Rules = append(st.Rules, rec)
}

func (st *rulesState) drop(p string) {
	kept := st.Rules[:0]
	for _, r := range st.Rules {
		if r.Path != p {
			kept = append(kept, r)
		}
	}
	st.Rules = kept
}

// caseInsensitiveFS probes whether dir's filesystem ignores case.
func caseInsensitiveFS(dir string) bool {
	probe, err := os.CreateTemp(dir, ".aitools-case-")
	if err != nil {
		return false
	}
	name := probe.Name()
	probe.Close()
	defer os.Remove(name)
	upper := filepath.Join(filepath.Dir(name), strings.ToUpper(filepath.Base(name)))
	if upper == name {
		return false
	}
	_, err = os.Stat(upper)
	return err == nil
}
