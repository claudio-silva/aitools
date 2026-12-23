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

Tools are skills, MCP servers, and global agent rules.
List, install, update, remove, or get information about tools from any
compatible Git repository, and copy them between machines.

Commands:
  use [<repo>]           Show or set the default source repository.
  install [tool...]      Install tools.
  update [tool...]       Check the repositories, and update installed tools.
  uninstall [tool...]    Remove installed tools.
  list [tool...]         List tools in the source repository, by platform.
  installed [tool...]    List tools installed on each platform.
  about|info|show <tool> Show information about a tool.
  pull                   Refresh the source repository snapshot.
  cache                  List or delete cached repository snapshots.
  rules [link|copy|unlink]
                         Share one global rules file between all your agents.
  sync <host|alias>      Copy managed tools and global rules to or from another
                         host.
  setup                  Install or remove the aitools command itself.
  self-update [version]  Update aitools to the latest or a given release.
  version                Show the aitools version (also --version, -v).
  help [command]         Show this help, or the help of a command.

` + globalHeading + ` (type ` + helpHint + ` to see command specific options)
  -g, --global           User-level directories.
  -l, --local            Project directories.
  -C, --directory DIR    Project directory for --local. Default: current
                         directory.
  -p, --platform NAME    codex, claude-code, devin, agy (Antigravity), or grok
                         (Grok Build). Repeat the flag, or separate names with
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
    git@host:owner/repo            any Git server, or a ~/.ssh/config alias
    owner/repo#ref                 a branch, tag, or commit
    owner/repo/dir                 one directory of the repository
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
	optPlatform = `  -p, --platform NAME    codex, claude-code, devin, agy (Antigravity), or grok
                         (Grok Build). Repeat the flag, or separate names with
                         commas. Default: every platform the tool supports;
                         agy and grok only when their agent is installed.
`
	optPlatformFilter = `  -p, --platform NAME    Only these platforms: codex, claude-code, devin,
                         agy, or grok. Repeat the flag, or separate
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
	elsewhereSymbol = `  + found in a location of another agent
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
usage: aitools install --local [options]

Install tools from the source repository. MCP servers are also found in the
mcp.json, Claude Code plugin, and server.json files of a repository.

With --local, the tools are also listed in the project's aitools-lock.json, at
the version that was installed. 'aitools install --local' without tool names
installs what that file lists, for the agents it lists that are installed on
this machine. A project without it can have the skills-lock.json of 'npx skills'
instead. MCP secrets are not in the file: they are taken from the environment,
or asked for.

Options:
` + optScope + optPlatform + `  -a, --all              Install every tool of the repository.
` + optDryRun + `  -f, --force            Replace tools at the destination that aitools did not
                         install, and rewrite JSON configs that contain
                         comments (the comments are lost).
` + optRaw + optChooseBinary + optNoVersionCheck + optHelp + `
Install locations:

  Skills
  Platform      Global                    Local
  codex         $CODEX_HOME/skills        .agents/skills or .codex/skills
  claude-code   ~/.claude/skills          .claude/skills
  devin         ~/.config/devin/skills    .devin/skills
  agy           ~/.gemini/config/skills   .agents/skills
  grok          $GROK_HOME/skills         .grok/skills

  MCP configs
  Platform      Global                            Local
  codex         $CODEX_HOME/config.toml           .codex/config.toml
  claude-code   ~/.claude.json                    .mcp.json
  devin         ~/.config/devin/mcp_config.json   .devin/mcp_config.json
  agy           ~/.gemini/config/mcp_config.json  .agents/mcp_config.json
  grok          $GROK_HOME/config.toml            .grok/config.toml
  grok, with    ~/.cursor/mcp.json                .cursor/mcp.json
  desktop app

  $CODEX_HOME defaults to ~/.codex, $GROK_HOME to ~/.grok. Binaries of MCP
  servers go to ~/bin or ~/.local/bin.

  Agents also read each other's locations. Where an agent has two, aitools uses
  the one that the fewest other agents read. It lists the other agents that will
  find the tool.

Examples:
  aitools install --all
  aitools install imagen
  aitools install imagen --raw
  aitools install @gh/owner/repo cua-driver -p codex
  aitools install auto-routing --local -C ~/my-project
  aitools install --local
`,
	"update": `usage: aitools update [<repo>] [<tool>...] [options]

Reinstall installed tools that changed in their repository. Without tool names,
every outdated install is updated. Remote repositories are checked for changes
first; when one cannot be reached, its cached copy is used. Local directories
are used as they are: run 'aitools pull' first to git pull them.

Installed tools that their repository no longer has, because they were removed
or renamed, are listed at the end, and aitools asks whether to uninstall them.

With --local, the new versions are saved in the project's aitools-lock.json.

Options:
` + optScope + optPlatformFilter + `  -a, --all              Update every outdated install, as without tool names.
` + optDryRun + `  -f, --force            Rewrite JSON configs that contain comments (the
                         comments are lost).
  --keys                 Also re-resolve secrets and rewrite the config entries
                         of installs that are not outdated.
  --yes                  Uninstall the tools that their repository no longer
                         has, without asking.
` + optRaw + optChooseBinary + optNoVersionCheck + optHelp + `
The previous versions of the files the last run changed are kept in
~/.local/state/aitools/trash.

Examples:
  aitools update
  aitools update ./my-tools
  aitools update imagen
  aitools update imagen --keys
`,
	"uninstall": `usage: aitools uninstall [<repo>] <tool>... [options]
usage: aitools uninstall [<repo>] --all [options]

Remove tools that aitools installed. The files the last run removed are kept in
~/.local/state/aitools/trash.

Without --platform, a tool is removed for every agent. With it, other agents
that load the tool from the location being cleared get their own copy first. If
one of them cannot keep the tool, aitools asks before continuing.

With --local, the tools are also removed from the project's aitools-lock.json.

Options:
` + optScope + optPlatformFilter + `  -a, --all              Remove every recorded install in the selected scope and
                         platforms.
` + optDryRun + `  -f, --force            Also remove copies that aitools did not install, and
                         rewrite JSON configs that contain comments (the
                         comments are lost).
  --yes                  Do not ask when other agents lose a tool.
` + optNoVersionCheck + optHelp + `
Examples:
  aitools uninstall auto-routing
  aitools uninstall imagen -p codex
  aitools uninstall --all --dry-run
`,
	"list": `usage: aitools list [<repo>] [<tool>...] [options]

List the tools in the source repository, by platform.

Options:
` + optPlatformFilter + optNoVersionCheck + optHelp + `
Examples:
  aitools list
  aitools list @gh/owner/repo --platform codex
`,
	"installed": `usage: aitools installed [<tool>...] [options]

List the tools installed on each platform, for your user and for the current
project. In your home directory, only the global tools are listed.

Options:
  -g, --global           Only the user-level directories.
  -l, --local            Only the project directories.
` + optDirectory + optPlatformFilter + `  --version              Append each tool's version: vYYMMDDHHmm, the
                         modification time of its newest file.
` + optNoVersionCheck + optHelp + `
` + symbols + elsewhereSymbol + `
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
For remote repositories, 'aitools update' alone is enough.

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
	"rules": `usage: aitools rules
usage: aitools rules link [<file>] [options]
usage: aitools rules copy [<file>] [options]
usage: aitools rules unlink [options]

Share one global rules file (such as ~/.claude/CLAUDE.md) between your agents.
Without an action, show the central file and the state of each agent's file.

Actions:
  link                   Make each agent's file a symbolic link to <file>.
  copy                   Make each agent's file a copy of <file>. Links are
                         replaced with copies. Run it again after editing
                         <file>.
  unlink                 Delete the links to the central file. The central file
                         and any copies are kept.

<file> is ~/AGENTS.md until you name another one, which is then remembered.

Options:
  -p, --platform NAME    Only these agents: codex, claude-code, devin, agy, or
                         grok. Default: the installed ones. Grok also reads
                         Claude Code's, so it is skipped when both are
                         installed, unless named.
` + optDryRun + `  -f, --force            Replace files whose content is different from the
                         central file.
` + optHelp + `
Examples:
  aitools rules
  aitools rules link
  aitools rules link ~/agent-rules.md
  aitools rules copy -p codex,devin
`,
	"sync": `usage: aitools sync <host> <direction> <mode> [options]
usage: aitools sync <alias> [options]
usage: aitools sync --list-alias
usage: aitools sync --delete-alias <alias>

Copy managed skills, managed MCP servers, and global agent rules (such as
~/.claude/CLAUDE.md) to or from another host over ssh. The plan is shown before
anything changes.

<host> is [user@]host[:port], or [user@][ipv6]:port. Host names and other
settings from ~/.ssh/config apply.

Direction (one is required):
  --send                 Copy from this host to <host>.
  --receive              Copy from <host> to this host.

Mode (one is required):
  --overwrite            Mirror: install, replace, and remove managed items so
                         the target matches the source. Asks before removing
                         anything.
  --merge                Install and replace; never remove.
  --update               Only replace items the target already manages.

Options:
  --sync-skills          Sync skills.
  --sync-mcp             Sync MCP servers.
  --sync-rules           Sync global rules. Without any of these three options,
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
  aitools sync dev@devbox.example.com --send --merge --dry-run
  aitools sync devbox --receive --overwrite --sync-skills -p codex
  aitools sync devbox --send --merge --save-alias dev
  aitools sync dev
`,
	"version": `usage: aitools version

Show the aitools version. --version and -v do the same.

Options:
` + optHelp,
}

var helpHeadings = map[string]bool{
	"Commands:": true, "Options:": true, "Examples:": true, "Repository sources:": true,
	"Install locations:": true, "Symbols:": true, "Aliases:": true, "Actions:": true,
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
