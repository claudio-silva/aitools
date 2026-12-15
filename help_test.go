package main

import (
	"regexp"
	"strings"
	"testing"
)

func TestHelpTopic(t *testing.T) {
	for line, want := range map[string]string{
		"help": "", "--help": "", "-h": "", "help sync": "sync", "sync --help": "sync", "sync -h": "sync",
		"install imagen -p codex --help": "install", "--help list": "list", "help --help": "", "help cache clear": "cache",
	} {
		if topic, asks := helpTopic(strings.Fields(line)); !asks || topic != want {
			t.Errorf("%q = %q, %v", line, topic, asks)
		}
	}
	for _, line := range []string{"", "list", "install x -- --help"} {
		if _, asks := helpTopic(strings.Fields(line)); asks {
			t.Errorf("%q asks for help", line)
		}
	}
	mustDie(t, func() { showHelp("nope") })
}

// Every command has help, and every option is described by a command.
func TestHelpIsComplete(t *testing.T) {
	flag := regexp.MustCompile(`(?m)^  (?:-\w, )?(--[\w-]+)`)
	described := map[string]bool{}
	for name := range commandNames {
		if name == "help" {
			continue
		}
		topic := name
		if a := helpAliases[name]; a != "" {
			topic = a
		}
		text := commandHelp[topic]
		if text == "" {
			t.Errorf("no help for %s", name)
		}
		if !strings.Contains(helpText, name) {
			t.Errorf("%s is not in the general help", name)
		}
		for _, m := range flag.FindAllStringSubmatch(text, -1) {
			described[m[1]] = true
			if boolLong[m[1]] == nil && valueLong[m[1]] == nil {
				t.Errorf("help %s: no such option %s", name, m[1])
			}
		}
	}
	for name := range boolLong {
		if !described[name] {
			t.Errorf("%s is not described", name)
		}
	}
	for name := range valueLong {
		if !described[name] {
			t.Errorf("%s is not described", name)
		}
	}
	for _, text := range commandHelp {
		for _, line := range strings.Split(text, "\n") {
			if len([]rune(line)) > 80 {
				t.Errorf("line over 80 columns: %s", line)
			}
		}
	}
}
