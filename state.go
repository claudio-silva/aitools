package main

import (
	"encoding/json"
	"os"
	"strings"
)

type installEntry struct {
	Kind          string   `json:"kind,omitempty"`
	Skill         string   `json:"skill,omitempty"`
	Name          string   `json:"name,omitempty"`
	Platform      string   `json:"platform"`
	Scope         string   `json:"scope"`
	Project       string   `json:"project"`
	SkillDir      string   `json:"skillDir,omitempty"`
	ExternalFiles []string `json:"externalFiles,omitempty"`
	ConfigPath    string   `json:"configPath,omitempty"`
	BinaryPath    string   `json:"binaryPath,omitempty"`
	ServerDir     string   `json:"serverDir,omitempty"`
	Source        string   `json:"source,omitempty"`
	Fingerprint   string   `json:"fingerprint,omitempty"` // see fingerprint.go
}

type stateData struct {
	Version  int            `json:"version"`
	Installs []installEntry `json:"installs"`
	// cursorCopies are copies made for Cursor of tools Grok also has.
	cursorCopies []installEntry
}

func loadState() *stateData {
	path := stateFile()
	if !exists(path) {
		return &stateData{Version: 1}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		die("cannot read %s: %v", path, err)
	}
	var probe struct {
		Version  int             `json:"version"`
		Installs json.RawMessage `json:"installs"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		die("%s: %v", path, err)
	}
	var installs []installEntry
	ok := probe.Version == 1 && len(probe.Installs) > 0 &&
		probe.Installs[0] == '[' && json.Unmarshal(probe.Installs, &installs) == nil
	if !ok {
		die("%s: unrecognized install record", path)
	}
	data := &stateData{Version: 1, Installs: installs}
	adoptCursorInstalls(data)
	return data
}

func saveState(data *stateData) {
	if data.Installs == nil {
		data.Installs = []installEntry{}
	}
	for i := range data.Installs {
		if data.Installs[i].Scope != "local" {
			data.Installs[i].Project = ""
		}
	}
	stored := *data
	stored.Installs = append(data.Installs[:len(data.Installs):len(data.Installs)], data.cursorCopies...)
	raw, err := json.MarshalIndent(stored, "", "  ")
	if err != nil {
		die("cannot encode install record: %v", err)
	}
	writeKept(stateFile(), string(raw)+"\n")
}

func (e *installEntry) kind() string {
	if e.Kind != "" {
		return e.Kind
	}
	// legacy records carry no kind: skills use "skill", MCPs use "name"
	if e.Name != "" && e.Skill == "" {
		return "mcp"
	}
	return "skill"
}

func (e *installEntry) toolName() string {
	if e.Skill != "" {
		return e.Skill
	}
	return e.Name
}

func (e *installEntry) key() entryKey {
	// Project only scopes local installs; records written by the old tool may
	// carry a stale project on global entries, so ignore it for other scopes.
	project := e.Project
	if e.Scope != "local" {
		project = ""
	}
	return entryKey{e.toolName(), e.Platform, e.Scope, project}
}

func findEntry(installs []installEntry, key entryKey, kind string) *installEntry {
	for i := range installs {
		if installs[i].kind() == kind && installs[i].key() == key {
			return &installs[i]
		}
	}
	return nil
}

func dropInstall(data *stateData, name string, target Target, kind string) {
	key := target.key(name)
	kept := data.Installs[:0]
	for _, e := range data.Installs {
		if !(e.kind() == kind && e.key() == key) {
			kept = append(kept, e)
		}
	}
	data.Installs = kept
}

// stillNeeded reports whether path is used by another recorded skill install
// outside skipKeys.
func stillNeeded(installs []installEntry, path string, skipKeys map[entryKey]bool) bool {
	text := resolve(path)
	removing := map[string]bool{}
	for key := range skipKeys {
		removing[key.platform] = true
	}
	for i := range installs {
		e := &installs[i]
		if e.kind() != "skill" {
			continue
		}
		if skipKeys[e.key()] {
			continue
		}
		// A directory shared by two platforms (codex and agy both use a
		// project's .agents/skills) stays while the other platform needs it,
		// unless that platform's agent is no longer installed.
		if len(removing) > 0 && !removing[e.Platform] && !agentInstalled(e.Platform) {
			continue
		}
		skillDir := e.SkillDir
		if text == skillDir || contains(e.ExternalFiles, text) {
			return true
		}
		if skillDir != "" && strings.HasPrefix(text, strings.TrimSuffix(skillDir, "/")+"/") {
			return true
		}
	}
	return false
}

// dropOrphanedShares removes the records of other platforms' installs whose
// skill directory was removed because their agent is gone (see stillNeeded).
func dropOrphanedShares(data *stateData, removedDir string) []string {
	var dropped []string
	kept := data.Installs[:0]
	for _, e := range data.Installs {
		if e.kind() == "skill" && e.SkillDir == removedDir && !present(removedDir) && !agentInstalled(e.Platform) {
			dropped = append(dropped, e.Platform)
			continue
		}
		kept = append(kept, e)
	}
	data.Installs = kept
	return dropped
}

func recordSkillInstall(data *stateData, plan *Plan) {
	key := plan.Target.key(plan.Skill.Name)
	kept := data.Installs[:0]
	for _, e := range data.Installs {
		if !(e.kind() == "skill" && e.key() == key) {
			kept = append(kept, e)
		}
	}
	data.Installs = append(kept, installEntry{
		Kind:          "skill",
		Skill:         plan.Skill.Name,
		Platform:      plan.Target.Platform,
		Scope:         plan.Target.Scope,
		Project:       plan.Target.projectKey(),
		SkillDir:      resolve(plan.Target.SkillDir),
		ExternalFiles: plan.ExternalFiles,
		Source:        plan.Skill.Source,
		Fingerprint:   skillFingerprint(plan.Skill, plan.Target),
	})
}

// config.json: persistent user settings.
type toolConfig struct {
	Source string `json:"source,omitempty"`
	// Binaries holds the MCP binaries the user picked when a repository did
	// not identify them: "<repo>#<server>" → "os/arch" → path in the repo.
	Binaries map[string]map[string]string `json:"binaries,omitempty"`
	// SyncAliases are the hosts and options saved with sync --save-alias.
	SyncAliases map[string]syncAlias `json:"syncAliases,omitempty"`
	// RulesFile is the central file of the rules command.
	RulesFile string `json:"rulesFile,omitempty"`
}

func loadConfig() toolConfig {
	var cfg toolConfig
	raw, err := os.ReadFile(configFile())
	if err != nil {
		return cfg
	}
	if err := json.Unmarshal(raw, &cfg); err != nil {
		die("%s: %v", configFile(), err)
	}
	return cfg
}

func saveConfig(cfg toolConfig) {
	raw, _ := json.MarshalIndent(cfg, "", "  ")
	atomicWrite(configFile(), string(raw)+"\n")
}

// loadJSONObject decodes a JSON object file; a missing or empty file is an
// empty object. Comments and trailing commas are accepted (see jsonc.go).
func loadJSONObject(path string) map[string]any {
	if !exists(path) {
		return map[string]any{}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		die("cannot read %s: %v", display(path), err)
	}
	if strings.TrimSpace(string(raw)) == "" {
		return map[string]any{}
	}
	clean, _ := stripJSONC(string(raw))
	var data map[string]any
	if err := json.Unmarshal([]byte(clean), &data); err != nil {
		die("%s: %v", display(path), err)
	}
	if data == nil {
		die("%s: expected a JSON object", display(path))
	}
	return data
}

func writeJSONObject(path string, data map[string]any) {
	guardJSONComments(path)
	raw, err := marshalJSON(data)
	if err != nil {
		die("cannot encode %s: %v", display(path), err)
	}
	writeKept(path, raw+"\n")
}

// marshalJSON renders an object the way Python's json.dumps(indent=2) does:
// two-space indents, no HTML escaping, UTF-8 output.
func marshalJSON(v any) (string, error) {
	var buf strings.Builder
	enc := json.NewEncoder(&buf)
	enc.SetIndent("", "  ")
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return "", err
	}
	return strings.TrimSuffix(buf.String(), "\n"), nil
}
