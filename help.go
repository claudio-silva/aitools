package main

import (
	"fmt"
	"regexp"
	"strings"
)

// helpTopic reports whether argv asks for help, and about which command (""
// is the general help): "help [command]", or -h or --help anywhere.
func helpTopic(argv []string) (topic string, asks bool) {
	asks = len(argv) > 0 && argv[0] == "help"
	for _, arg := range argv {
		if arg == "--" {
			break
		}
		asks = asks || arg == "-h" || arg == "--help"
		if topic == "" && arg != "help" && !strings.HasPrefix(arg, "-") {
			topic = arg
		}
	}
	return topic, asks
}

func showHelp(topic string) {
	text := helpText
	if topic != "" {
		if name := helpAliases[topic]; name != "" {
			topic = name
		}
		var ok bool
		if text, ok = commandHelp[topic]; !ok {
			die("unknown command %s; see aitools help", topic)
		}
	}
	fmt.Print(colorizeHelp(strings.ReplaceAll(text, "ABOUT_URL", aboutURL)))
}

const (
	globalHeading = "Global options:"
	helpHint      = "aitools help command"
)

const helpText = `usage: aitools <command> [options] [tool...]

The tool manager for AI coding agents.

Tools are skills, MCP servers, and rules (rules through sync only). List,
install, update, remove, or get information about tools from any compatible Git
repository, and copy them between machines.

Commands:
  use [<repo>]           Show or set the default source repository.
  install [tool...]      Install tools.
  update [tool...]       Reinstall tools whose repository copy is newer.
  uninstall [tool...]    Remove installed tools.
  list [tool...]         List tools in the source repository, by platform.
  installed [tool...]    List tools installed on each platform.
  about|info|show <tool> Show information about a tool.
  pull                   Refresh the source repository snapshot.
  cache                  List or delete cached repository snapshots.
  sync <host|alias>      Copy managed tools and rules to or from another host.
  setup                  Install or remove the aitools command itself.
  self-update [version]  Update aitools to the latest or a given release.
  version                Show the aitools version (also --version, -v).
  help [command]         Show this help, or the help of a command.

` + globalHeading + ` (type ` + helpHint + ` to see command specific options)
  -g, --global           User-level directories.
  -l, --local            Project directories.
  -C, --directory DIR    Project directory for --local. Default: current
                         directory.
  -p, --platform NAME    cursor, codex, claude-code, devin, agy (Antigravity),
                         or grok. Repeat the flag, or separate names with
                         commas. Default: every platform the tool supports.
  -a, --all              Every tool, instead of naming them.
  -n, --dry-run          Show what would change, without changing anything.
  -f, --force            Replace or remove items aitools did not install.
  --no-version-check     Use a repository whose aitools.json was written for a
                         newer aitools.
  -h, --help             Show this help, or the help of a command.

Repository sources:
  The optional first argument of most commands selects the repository;
  otherwise the default set with 'aitools use' applies.
    owner/repo                     github.com/owner/repo
    @gh/owner/repo                 github.com
    @bb/owner/repo                 bitbucket.org
    @gl/group/repo                 gitlab.com
    https://github.com/owner/repo  full URLs
    ./path or /path                local directories

Examples:
  aitools use @gh/claudio-silva/ai-toolbox
  aitools list
  aitools install imagen
  aitools update
  aitools help install

The repository format (discovery and aitools.json) is specified at ABOUT_URL
`

// Option descriptions shared by several commands.
const (
	optDirectory = `  -C, --directory DIR    Project directory for --local. Default: current
                         directory.
`
	optScope = `  -g, --global           User-level directories. This is the default; combine
                         with --local to use both.
  -l, --local            Project directories.
` + optDirectory
	optPlatform = `  -p, --platform NAME    cursor, codex, claude-code, devin, agy (Antigravity),
                         or grok. Repeat the flag, or separate names with
                         commas. Default: every platform the tool supports;
                         agy and grok only when their agent is installed.
`
	optPlatformFilter = `  -p, --platform NAME    Only these platforms: cursor, codex, claude-code,
                         devin, agy, or grok. Repeat the flag, or separate
                         names with commas.
`
	optNoVersionCheck = `  --no-version-check     Use a repository whose aitools.json was written for a
                         newer aitools.
`
	optDryRun = `  -n, --dry-run          Show what would change, without changing anything.
`
	optRaw = `  --raw                  Write MCP $NAME placeholders instead of filling them
                         from the environment.
`
	optChooseBinary = `  --choose-binary        Choose again which file of the repository is the MCP
                         server's binary. aitools asks by itself when it cannot
                         tell, and saves the answer. Needs tool names.
`
	optHelp = `  -h, --help             Show this help.
`
	symbols = `Symbols:
  ◉ installed by aitools
  ◎ installed by other means
  ▲ installed by aitools, with an update available
`
)

var helpAliases = map[string]string{"info": "about", "show": "about"}

var commandHelp = map[string]string{
	"use": `usage: aitools use [<repo>]
usage: aitools use -

Show the default source repository, or set it. Setting a remote repository
downloads it again. 'use -' clears the default.

Options:
` + optNoVersionCheck + optHelp + `
Examples:
  aitools use
  aitools use owner/repo
  aitools use ./my-toolbox
`,
	"install": `usage: aitools install [<repo>] <tool>... [options]
usage: aitools install [<repo>] --all [options]

Install tools from the source repository.

Options:
` + optScope + optPlatform + `  -a, --all              Install every tool of the repository.
` + optDryRun + `  -f, --force            Replace tools at the destination that aitools did not
                         install, and rewrite JSON configs that contain
                         comments (the comments are lost).
` + optRaw + optChooseBinary + optNoVersionCheck + optHelp + `
Install locations:

  Skills
  Platform      Global                    Local
  cursor        ~/.cursor/skills          .cursor/skills
  codex         $CODEX_HOME/skills        .agents/skills
  claude-code   ~/.claude/skills          .claude/skills
  devin         ~/.config/devin/skills    .devin/skills
  agy           ~/.gemini/config/skills   .agents/skills
  grok          $GROK_HOME/skills         .grok/skills

  MCP configs
  Platform      Global                            Local
  cursor        ~/.cursor/mcp.json                .cursor/mcp.json
  codex         $CODEX_HOME/config.toml           .codex/config.toml
  claude-code   ~/.claude.json                    .mcp.json
  devin         ~/.config/devin/mcp_config.json   .devin/mcp_config.json
  agy           ~/.gemini/config/mcp_config.json  .agents/mcp_config.json
  grok          $GROK_HOME/config.toml            .grok/config.toml

  $CODEX_HOME defaults to ~/.codex, $GROK_HOME to ~/.grok. Binaries of MCP
  servers go to ~/bin or ~/.local/bin.

Examples:
  aitools install --all
  aitools install imagen
  aitools install imagen --raw
  aitools install @gh/owner/repo cua-driver -p codex
  aitools install auto-routing --local -C ~/my-project
`,
	"update": `usage: aitools update [<repo>] [<tool>...] [options]

Reinstall installed tools whose repository copy is newer. Without tool names,
every outdated install is updated. Remote repositories are not checked for
changes; run 'aitools pull' first.

Options:
` + optScope + optPlatformFilter + `  -a, --all              Update every outdated install, as without tool names.
` + optDryRun + `  -f, --force            Rewrite JSON configs that contain comments (the
                         comments are lost).
  --keys                 Also re-resolve secrets and rewrite the config entries
                         of installs that are not outdated.
` + optRaw + optChooseBinary + optNoVersionCheck + optHelp + `
The previous versions of the files the last run changed are kept in
~/.local/state/aitools/trash.

Examples:
  aitools update
  aitools update imagen
  aitools update imagen --keys
`,
	"uninstall": `usage: aitools uninstall [<repo>] <tool>... [options]
usage: aitools uninstall [<repo>] --all [options]

Remove tools that aitools installed. The files the last run removed are kept in
~/.local/state/aitools/trash.

Options:
` + optScope + optPlatformFilter + `  -a, --all              Remove every recorded install in the selected scope and
                         platforms.
` + optDryRun + `  -f, --force            Also remove copies that aitools did not install, and
                         rewrite JSON configs that contain comments (the
                         comments are lost).
` + optNoVersionCheck + optHelp + `
Examples:
  aitools uninstall auto-routing
  aitools uninstall imagen -p cursor
  aitools uninstall --all --dry-run
`,
	"list": `usage: aitools list [<repo>] [<tool>...] [options]

List the tools in the source repository, by platform.

Options:
` + optPlatformFilter + optNoVersionCheck + optHelp + `
Examples:
  aitools list
  aitools list @gh/owner/repo --platform cursor
`,
	"installed": `usage: aitools installed [<tool>...] [options]

List the tools installed on each platform, for your user and for the current
project.

Options:
  -g, --global           Only the user-level directories.
  -l, --local            Only the project directories.
` + optDirectory + optPlatformFilter + `  --version              Append each tool's version: vYYMMDDHHmm, the
                         modification time of its newest file.
` + optNoVersionCheck + optHelp + `
` + symbols + `
Examples:
  aitools installed
  aitools installed --version
  aitools installed --local -p codex
`,
	"about": `usage: aitools about|info|show [<repo>] <tool> [options]

Show a tool's description, version, supported platforms, and where it is
installed.

Options:
` + optNoVersionCheck + optHelp + `
` + symbols + `
Examples:
  aitools show imagen
`,
	"pull": `usage: aitools pull [<repo>] [options]

Refresh the source repository: git pull for a local clone, a new download for a
remote repository. Run 'aitools update' afterwards to update installed tools.

Options:
` + optHelp + `
Examples:
  aitools pull
  aitools pull @gh/owner/repo
`,
	"cache": `usage: aitools cache
usage: aitools cache clear [<repo>]

List the cached snapshots of remote repositories, or delete all of them, or only
the one given.

Options:
` + optHelp + `
Examples:
  aitools cache
  aitools cache clear
  aitools cache clear @gh/owner/repo
`,
	"setup": `usage: aitools setup [--remove]

Copy this aitools executable to ~/bin or ~/.local/bin, whichever is on PATH, so
that it can be run from anywhere.

Options:
  --remove               Remove ~/bin/aitools or ~/.local/bin/aitools when it
                         is a copy of, or a link to, this executable.
` + optHelp,
	"self-update": `usage: aitools self-update [<version>] [options]

Replace the installed aitools with the latest release, or with the given
version. The download is verified against the release's checksums.

Options:
` + optDryRun + optHelp + `
Examples:
  aitools self-update
  aitools self-update 0.3.0
`,
	"sync": `usage: aitools sync <host> <direction> <mode> [options]
usage: aitools sync <alias> [options]
usage: aitools sync --list-alias
usage: aitools sync --delete-alias <alias>

Copy managed skills and MCP servers, and rules files, to or from another host
over ssh. The plan is shown before anything changes.

<host> is [user@]host[:port], or [user@][ipv6]:port. Host names and other
settings from ~/.ssh/config apply.

Direction (one is required):
  --outbound             Copy from this host to <host>.
  --inbound              Copy from <host> to this host.

Mode (one is required):
  --overwrite            Mirror: install, replace, and remove managed items so
                         the target matches the source. Asks before removing
                         anything.
  --merge                Install and replace; never remove.
  --update               Only replace items the target already manages.

Options:
  --sync-skills          Sync skills.
  --sync-mcp             Sync MCP servers.
  --sync-rules           Sync rules files. Without any of these three options,
                         all kinds are synced.
  -p, --platform NAME    Only these platforms. Repeat the flag, or separate
                         names with commas. Only platforms whose agent is
                         installed on both hosts are synced.
  --bootstrap            Install aitools on <host> when it is missing.
  --auto-update          Update aitools on <host> when it is older than this
                         one (major or minor version).
` + optDryRun + `  -f, --force            Replace items aitools did not install.
  --yes                  Accept the removals --overwrite implies, without a
                         prompt.
` + optHelp + `
Aliases:
  --save-alias NAME      Save the host and options as an alias on this machine,
                         without syncing. --dry-run, --force, and --yes are not
                         saved.
  --list-alias           List the saved aliases.
  --delete-alias NAME    Delete an alias.

  Options given with an alias replace the saved ones.

Examples:
  aitools sync dev@devbox.example.com --outbound --merge --dry-run
  aitools sync devbox --inbound --overwrite --sync-skills -p codex
  aitools sync devbox --outbound --merge --save-alias dev
  aitools sync dev
`,
	"version": `usage: aitools version

Show the aitools version. --version and -v do the same.

Options:
` + optHelp,
}

var helpHeadings = map[string]bool{
	"Commands:": true, "Options:": true, "Examples:": true, "Repository sources:": true,
	"Install locations:": true, "Symbols:": true, "Aliases:": true,
	"Direction (one is required):": true, "Mode (one is required):": true,
}

var (
	reUsage   = regexp.MustCompile(`^(Usage: |usage: )(\S+)(.*)$`)
	reCommand = regexp.MustCompile(`^(  )([a-z][\w-]*)(.*)$`)
	reOption  = regexp.MustCompile(`^(  )(-.*?)(\s{2,}.*)?$`)
	reExample = regexp.MustCompile(`^(  )(aitools)(.*)$`)
)

func colorizeHelp(text string) string {
	if !colorEnabled() {
		return text
	}
	// palette from Python's argparse theme
	const (
		usage, prog, progExtra = "1;34", "1;35", "35"
		heading, action        = "1;34", "1;32"
		longOpt, shortOpt      = "1;36", "1;32"
	)
	st := func(code, s string) string { return "\x1b[" + code + "m" + s + "\x1b[0m" }
	colorFlags := func(s string) string {
		var parts []string
		for _, token := range strings.Split(s, ", ") {
			if strings.HasPrefix(token, "--") {
				parts = append(parts, st(longOpt, token))
			} else if strings.HasPrefix(token, "-") {
				parts = append(parts, st(shortOpt, token))
			} else {
				parts = append(parts, token)
			}
		}
		return strings.Join(parts, ", ")
	}
	var out strings.Builder
	for _, line := range strings.SplitAfter(text, "\n") {
		body := strings.TrimSuffix(line, "\n")
		nl := ""
		if body != line {
			nl = "\n"
		}
		if m := reUsage.FindStringSubmatch(body); m != nil {
			out.WriteString(st(usage, m[1]) + st(prog, m[2]) + st(progExtra, m[3]) + nl)
			continue
		}
		if helpHeadings[body] {
			out.WriteString(st(heading, body) + nl)
			continue
		}
		if m := reCommand.FindStringSubmatch(body); m != nil {
			if commandNames[m[2]] {
				out.WriteString(m[1] + st(action, m[2]) + m[3] + nl)
				continue
			}
		}
		if m := reOption.FindStringSubmatch(body); m != nil {
			out.WriteString(m[1] + colorFlags(m[2]) + m[3] + nl)
			continue
		}
		if m := reExample.FindStringSubmatch(body); m != nil {
			out.WriteString(m[1] + st(prog, m[2]) + m[3] + nl)
			continue
		}
		const aboutPrefix = "The repository format (discovery and aitools.json) is specified at "
		if strings.HasPrefix(body, aboutPrefix) {
			path := strings.TrimSuffix(strings.TrimPrefix(body, aboutPrefix), ".")
			period := ""
			if strings.HasSuffix(body, ".") {
				period = "."
			}
			out.WriteString(aboutPrefix + "\x1b[34m" + path + "\x1b[0m" + period + nl)
			continue
		}
		if rest, ok := strings.CutPrefix(body, globalHeading); ok {
			rest = strings.Replace(rest, helpHint, st(action, helpHint), 1)
			out.WriteString(st(heading, globalHeading) + rest + nl)
			continue
		}
		if body == "  Skills" || body == "  MCP configs" {
			out.WriteString(st(heading, body) + nl)
			continue
		}
		if matched, _ := regexp.MatchString(`^  Platform\s+Global\s+Local`, body); matched {
			out.WriteString("\x1b[1m" + body + "\x1b[0m" + nl)
			continue
		}
		out.WriteString(line)
	}
	return out.String()
}
