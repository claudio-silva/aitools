# aitools

The tool manager for AI coding agents.

`aitools` manages the tools of AI coding agents (**skills**, **MCP servers**, and **rules**): it installs, updates, and uninstalls skills and MCP servers from any repository that holds them, in any layout, and can install and update your managed tools, rules included, on a remote machine over SSH.

It currently supports Cursor, Codex, Claude Code, Devin, Antigravity, and Grok.

Think npm for agent tools: every repository is a registry, with no central index, no accounts, and no permission needed. Publish a repository, and anyone can install your tools with one command.

## Contents

- [Features](#features)
- [What is a tool?](#what-is-a-tool)
- [Install](#install)
  - [Update aitools](#update-aitools)
- [Quick start](#quick-start)
- [Usage](#usage)
  - [Sources](#sources)
  - [Commands](#commands)
  - [Options](#options)
- [Syncing between hosts](#syncing-between-hosts)
- [Supported agents](#supported-agents)
- [Windows (WSL2)](#windows-wsl2)
- [Reference](#reference)
  - [Install locations](#install-locations)
  - [MCP server binaries](#mcp-server-binaries)
  - [Ownership and safety](#ownership-and-safety)
  - [Sync in detail](#sync-in-detail)
  - [State and trash](#state-and-trash)
  - [Operating systems](#operating-systems)
- [Development](#development)
- [License](#license)

## Features

- **Any repository is a source.** Any `owner/repo` on GitHub, GitLab, or Bitbucket, or a local directory, can serve tools. Skills are found the same way `npx skills add` finds them, so one repository serves both tools.
- **Six agents.** Cursor, Codex, Claude Code, Devin, Antigravity (`agy`), and Grok, in user-level (global) and project (local) scope.
- **Managed installs.** Every install is recorded, so `update` and `uninstall` know exactly which files they own. Files `aitools` did not install are never replaced or removed without `--force`.
- **Sync over SSH.** `aitools sync` copies managed skills, MCP servers, and rules between machines, for example from your laptop to a development server, choosing the right MCP binary when their operating systems differ.
- **Undo for the last run.** Files the last run removed or rewrote are kept in a trash directory until the next run that changes something.
- **One static binary.** No runtime to install. macOS, Linux, and Windows through WSL2, on arm64 and amd64.

## What is a tool?

A tool is something that extends what an agent can do or how it behaves. `aitools` manages three kinds; hooks, plugins, and other agent artifacts are planned.

- **Skills**: any directory with a `SKILL.md`. The whole directory is installed for every platform by default. An optional `aitools.json` limits the platforms, leaves files out, or places files anywhere the platform's configuration allows, such as Codex agent TOML files in `$CODEX_HOME/agents`.
- **MCP servers**: any directory with an `aitools.json` that holds `settings`, or an entry in the repository's root `aitools.json`. A server can ship a native binary (copied to `~/bin` or `~/.local/bin`; a repository can ship one per operating system and CPU, and `aitools` finds the right one or asks you), ship scripts (copied to a managed directory exposed as `$SERVER_DIR`), or only launch an external command such as `npx` or `uvx`. The `settings` block is written into each platform's MCP configuration.
- **Rules**: the instruction files agents load in every session, such as `AGENTS.md`, `CLAUDE.md`, and the agents' rules folders. Rules are written by you rather than installed from a repository, so `aitools` manages them through [sync](#syncing-between-hosts) only.

Skills and MCP servers are installed *globally* (for your user, in the agent's home directory) or *locally* (in a project directory). Tool authors: discovery, `aitools.json`, variables, and safety rules are specified in [ABOUT.md](ABOUT.md). A working example is [claudio-silva/ai-toolbox](https://github.com/claudio-silva/ai-toolbox).

## Install

```sh
curl -fsSL https://raw.githubusercontent.com/claudio-silva/aitools/main/install.sh | sh
```

On Windows, run it inside WSL2; see [Windows (WSL2)](#windows-wsl2).

The script downloads the binary for your system from the [latest release](https://github.com/claudio-silva/aitools/releases/latest), verifies it against the release's `checksums.txt`, and runs `aitools setup`, which copies it to `~/bin` or `~/.local/bin` (whichever is on `PATH`). To pick a specific release, set `AITOOLS_VERSION=0.3.0` before `sh`.

To install manually, download `aitools-<os>-<arch>` (for example `aitools-darwin-arm64` or `aitools-linux-amd64`) from the [releases page](https://github.com/claudio-silva/aitools/releases), then run:

```sh
chmod +x aitools-darwin-arm64
./aitools-darwin-arm64 setup
```

`setup` updates an older installed copy in place. `aitools setup --remove` undoes the install. To build from source, see [Development](#development).

### Update aitools

```sh
aitools self-update          # install the latest release
aitools self-update 0.3.0    # install a specific release
```

`self-update` downloads the release for the running system, verifies its checksum, and replaces the installed copy in `~/bin` or `~/.local/bin`. It does not downgrade unless you name a version. Running the install script again has the same effect.

## Quick start

```sh
# pick a default source: any repository with skills or MCP servers
aitools use @gh/claudio-silva/ai-toolbox

# see what it offers
aitools list

# install tools
aitools install cua-browser-automation
aitools install --all -p cursor

# or use a one-off source, without changing the default
aitools install owner/repo some-skill

# see what is installed, and what is outdated
aitools installed --version

# refresh the cached snapshot, then update everything outdated
aitools pull
aitools update

# copy your managed tools to a development server
aitools sync dev@devbox.example.com --outbound --merge --dry-run
```

## Usage

### Sources

The optional first argument of most commands selects the repository for that operation; otherwise the default set with `use` applies. `aitools use -` clears the default.

| Form | Meaning |
| --- | --- |
| `owner/repo` | `github.com/owner/repo` |
| `@gh/owner/repo` | GitHub |
| `@bb/owner/repo` | Bitbucket |
| `@gl/group/repo` | GitLab (nested groups are supported) |
| `https://…`, `git@host:…`, `ssh://…` | Full URLs |
| `./path`, `~/path`, `/path` | Local directories |

Remote sources must currently be public repositories. A remote repository is downloaded once into a local cache and reused until `pull`, `use`, or a first use of a new source fetches it again; `aitools` never checks the network on its own. `aitools cache` lists the cached snapshots, and `aitools cache clear [repo]` deletes them.

### Commands

| Command | What it does |
| --- | --- |
| `use [repo]` | Show or set the default source; `use -` clears it |
| `install [repo] [tool...]` | Install tools; `--all` installs every matching tool |
| `update [repo] [tool...]` | Reinstall tools whose repository copy is newer |
| `uninstall [repo] [tool...]` | Remove tools that `aitools` installed |
| `list [repo] [tool...]` | List the repository's tools, by platform |
| `installed [tool...]` | List installed tools: ◉ managed, ◎ other, ▲ update available |
| `about`, `info`, `show <tool>` | Show details and install status for one tool |
| `pull [repo]` | Refresh the source snapshot (`git pull`, or a new download) |
| `cache`, `cache clear [repo]` | List or delete cached remote snapshots |
| `sync <host>` | Copy managed tools and rules to or from another host; see [Syncing between hosts](#syncing-between-hosts) |
| `setup [--remove]` | Install or remove the `aitools` binary itself |
| `self-update [version]` | Replace the installed `aitools` with the latest or a given release |
| `help [command]` | Show the general help, or a command's options and examples |
| `version`, `--version`, `-v` | Print the `aitools` version |

### Options

| Option | Meaning |
| --- | --- |
| `-g`, `--global` | User-level directories. Default for `install`, `update`, and `uninstall` |
| `-l`, `--local` | Project directories. Combine with `--global` to use both scopes |
| `-C`, `--directory DIR` | Project directory for `--local` (default: the current directory) |
| `-p`, `--platform NAME` | `cursor`, `codex`, `claude-code`, `devin`, `agy`, or `grok`; repeat the option or separate names with commas |
| `-a`, `--all` | `install`: every matching tool. `update`: every outdated install. `uninstall`: every recorded install in scope |
| `-n`, `--dry-run` | Show the changes without making them |
| `-f`, `--force` | Replace or remove tools that `aitools` did not install, and rewrite JSON configs that contain comments (the comments are lost) |
| `--raw` | With `install` or `update`, write MCP `$NAME` placeholders instead of filling them in |
| `--choose-binary` | With `install` or `update`, choose again which repository file is an MCP server's binary; see [MCP server binaries](#mcp-server-binaries) |
| `--no-version-check` | Use a repository whose manifest requires a newer `aitools` |
| `--keys` | With `update`, also re-resolve secrets in config entries that are not outdated |
| `--version` | With `installed`, append each tool's version |

Without `--platform`, a tool is installed for every platform it supports. Antigravity and Grok are only included when their agent is installed, so `aitools` does not create `~/.gemini` or `~/.grok` on machines that don't use them. `aitools help <command>`, or `aitools <command> --help`, shows a command's options and examples.

## Syncing between hosts

`aitools sync` copies your managed skills, MCP servers, and global rules between this machine and another one over SSH:

```sh
# preview, then copy everything from this machine to a server
aitools sync dev@devbox.example.com --outbound --merge --dry-run
aitools sync dev@devbox.example.com --outbound --merge

# make this machine's Codex skills mirror the server's
aitools sync devbox --inbound --overwrite --sync-skills -p codex
```

To repeat a sync, save it under an alias. `--save-alias` saves the host and options without running the sync:

```sh
aitools sync dev@devbox.example.com --outbound --merge --save-alias dev
aitools sync dev                  # run it
aitools sync dev --dry-run        # options can be added or replaced
aitools sync --list-alias
aitools sync --delete-alias dev
```

Every sync needs:

- **A host**: `[user@]host[:port]`, or `[user@][address]:port` for an IPv6 address. Keys, jump hosts, host aliases, and other SSH settings come from `~/.ssh/config`.
- **A direction**: `--outbound` copies from this machine to the host; `--inbound` copies from the host to this machine.
- **A mode**:

  | Mode | Missing on the target | Different on the target | Managed, but only on the target |
  | --- | --- | --- | --- |
  | `--overwrite` | install | replace | remove (after confirmation) |
  | `--merge` | install | replace | keep |
  | `--update` | skip | replace, if the target manages it | keep |

What gets copied:

- **Skills and MCP servers** that `aitools` installed globally on the source. Tools installed by other means are not copied.
- **Rules**: `AGENTS.md`, `CLAUDE.md`, `GEMINI.md`, and the agents' rules folders (see [Sync in detail](#sync-in-detail)).
- `--sync-skills`, `--sync-mcp`, and `--sync-rules` limit the kinds; without them, all three are synced. `--platform` limits the agents.
- Only agents installed on **both** machines are synced. Other agents are skipped and their files left alone.

The remote host needs `aitools` too. `--bootstrap` installs it there when it is missing, and `--auto-update` updates it when it is older than the local copy. Both run as the SSH user and never use `sudo`.

Before changing anything, `aitools` shows the plan and checks every conflict. A sync stops without changes when it would replace something `aitools` did not install; `--force` allows the replacement. `--overwrite` asks before removing anything; `--yes` accepts without a prompt, which scripts need. A rules file that is a symbolic link on the target is never replaced.

An alias holds the host, direction, mode, kinds, platforms, `--bootstrap`, and `--auto-update`. Options given with an alias replace the saved ones of the same sort: `aitools sync dev --inbound` reverses the direction and keeps the rest. `--dry-run`, `--force`, and `--yes` are never saved, so a saved `--overwrite` still asks before removing anything. Aliases are stored in this machine's `config.json` and are not copied by sync. An alias takes precedence over an SSH host with the same name.

> **Trust:** syncing in either direction means trusting the other machine. An MCP server entry is a command that the agent runs, and sync copies secrets stored in managed MCP configurations as they are.

## Supported agents

| Platform name | Agent | Skills (global) | MCP config (global) |
| --- | --- | --- | --- |
| `cursor` | Cursor | `~/.cursor/skills` | `~/.cursor/mcp.json` |
| `codex` | OpenAI Codex | `$CODEX_HOME/skills` | `$CODEX_HOME/config.toml` |
| `claude-code` | Claude Code | `~/.claude/skills` | `~/.claude.json` |
| `devin` | Devin | `~/.config/devin/skills` | `~/.config/devin/mcp_config.json` |
| `agy` | Google Antigravity | `~/.gemini/config/skills` | `~/.gemini/config/mcp_config.json` |
| `grok` | Grok Build | `$GROK_HOME/skills` | `$GROK_HOME/config.toml` |

`$CODEX_HOME` defaults to `~/.codex` and `$GROK_HOME` to `~/.grok`. Project-scope locations are listed under [Install locations](#install-locations).

## Windows (WSL2)

There is no native Windows version yet. On Windows, `aitools` runs inside [WSL2](https://learn.microsoft.com/windows/wsl/install), where it is the regular Linux version: it manages the agents that run **inside WSL**, whose files are in your Linux home directory. Agents installed on Windows read their configuration from `C:\Users\<you>` and are not managed.

| Where the agent runs | Managed by `aitools` in WSL |
| --- | --- |
| In a WSL terminal, such as Claude Code or the Codex CLI installed in WSL | Yes |
| As a Windows application or in PowerShell | No |
| As a Windows editor connected to WSL, such as Cursor | Project installs (`--local`); see below |

**Setup.** In a WSL terminal, not in PowerShell:

1. Install your agents inside WSL, even if you already have them on Windows.
2. Create the directory for the command with `mkdir -p ~/.local/bin`, and run the [install command](#install).
3. If `aitools` is not found afterwards, open a new WSL terminal. Ubuntu adds `~/.local/bin` to `PATH` at login, and only when the directory exists.

**Recommendations and limitations:**

- **Keep projects in the Linux file system** (`~/projects`, not `/mnt/c/...`). It is faster, and file permissions work as on Linux.
- **Windows agents can be mistaken for WSL agents.** WSL adds the Windows `PATH` to its own, so an agent installed only on Windows can look installed. `aitools` may then create configuration in WSL that nothing reads. Name the agents you use with `--platform`, or turn the behavior off with `appendWindowsPath=false` under `[interop]` in `/etc/wsl.conf`, followed by `wsl --shutdown` in PowerShell. Turning it off also removes commands such as `code` and `explorer.exe` from the WSL `PATH`.
- **Cursor is a Windows application** even when it has a WSL folder open, and depending on the window it may read its user-level configuration from Windows. Install tools for it in the project instead: `aitools install <tool> --local -p cursor`.
- **Don't share one configuration between Windows and WSL**, for example by pointing `CODEX_HOME` at `/mnt/c/Users/<you>/.codex`. Skills would work in both, but MCP servers are written with Linux paths and Linux binaries, which Windows agents cannot run.
- **SSH settings are separate.** [Sync](#syncing-between-hosts) uses the keys and `~/.ssh/config` of WSL, not those of Windows.
- **Start syncs from WSL.** Other machines usually cannot reach WSL over SSH, because it runs no SSH server by default and is behind Windows' network. From WSL, use `--outbound` to send and `--inbound` to receive.

## Reference

### Install locations

Skills:

| Platform | Global | Local (project) |
| --- | --- | --- |
| cursor | `~/.cursor/skills` | `.cursor/skills` |
| codex | `$CODEX_HOME/skills` | `.agents/skills` |
| claude-code | `~/.claude/skills` | `.claude/skills` |
| devin | `~/.config/devin/skills` | `.devin/skills` |
| agy | `~/.gemini/config/skills` | `.agents/skills` |
| grok | `$GROK_HOME/skills` | `.grok/skills` |

MCP configurations:

| Platform | Global | Local (project) |
| --- | --- | --- |
| cursor | `~/.cursor/mcp.json` | `.cursor/mcp.json` |
| codex | `$CODEX_HOME/config.toml` | `.codex/config.toml` |
| claude-code | `~/.claude.json` | `.mcp.json` |
| devin | `~/.config/devin/mcp_config.json` | `.devin/mcp_config.json` |
| agy | `~/.gemini/config/mcp_config.json` | `.agents/mcp_config.json` |
| grok | `$GROK_HOME/config.toml` | `.grok/config.toml` |

Codex and Antigravity share a project's `.agents/skills`. A skill installed there for both stays until it is uninstalled for both, or until the other agent is no longer installed.

Antigravity accepts comments and trailing commas in its JSON configuration and may leave an empty file. `aitools` reads such files, but rewriting a file with comments would drop them, so it only does that with `--force`. Edits to agent configurations preserve the file's permissions and the configuration outside the edited entry.

### MCP server binaries

When a server runs a native binary, `aitools` installs the one for your operating system and CPU. It uses the repository's manifest if that lists the binaries, and otherwise recognizes the usual build directories and file names, such as `bin/<name>-linux-amd64` or `dist/<name>_darwin_arm64/<name>`. The executable's header is checked, so a binary for another system is never installed.

When the binary cannot be identified, `aitools` lists the executables in the repository and asks which one to use. The choice is saved for later installs and updates, and [sync](#syncing-between-hosts) copies it to the other machine. `aitools update <name> --choose-binary` changes it. The rules are specified in [ABOUT.md](ABOUT.md#binaries).

### Ownership and safety

- `aitools` records every install. A file or entry at a destination without a record is *foreign*: `install` stops instead of replacing it, and `uninstall` leaves it alone, unless `--force` is given.
- Destinations are validated: a skill's files can only land inside the agent directories and the project directory, never in the home directory itself or a skills directory root.
- A symbolic link at a destination is never followed for writing.

### Sync in detail

**Scope.** A sync covers the selected kinds and platforms, global scope only. Within that scope, `--overwrite` makes the target's managed items match the source's; items outside the scope, and foreign items anywhere, are left alone. A platform is in scope only when its agent is installed on both machines, so a machine without Cursor never mirrors "no Cursor skills" onto one that has them.

**Rules files.** These files are synced when they exist on the source:

| Platform | Files | Folders |
| --- | --- | --- |
| agy | `~/.gemini/AGENTS.md`, `~/.gemini/GEMINI.md`, `~/.gemini/config/AGENTS.md`, `~/.gemini/config/GEMINI.md` | `~/.gemini/config/rules/` |
| codex | `$CODEX_HOME/AGENTS.md` | |
| claude-code | `~/.claude/CLAUDE.md`, `~/.claude/AGENTS.md` | `~/.claude/rules/` |
| devin | `~/.config/devin/AGENTS.md` | |
| cursor | | `~/.cursor/rules/` |
| grok | `AGENTS.md`, `Agents.md`, `AGENT.md`, `CLAUDE.md`, `Claude.md`, and `CLAUDE.local.md` in `$GROK_HOME` | `$GROK_HOME/rules/` |

Rules files follow the same ownership rules as tools: a rules file that already exists on the target and was not put there by a sync is foreign. A symbolic link on the source is copied as the file it points to. A symbolic link on the target is skipped, even with `--force`, so a setup that links several agents' `AGENTS.md` to one shared file stays intact. Grok also reads Claude Code's and Cursor's rules by default, so syncing those affects Grok on the target as well.

**MCP servers.** The current entry in the source's agent configuration is copied, including changes made after installation. Paths of the server's binary and payload are rewritten for the target. Secrets stored literally in the entry are copied as they are; placeholders stay placeholders, and the target never prompts. Plans and logs never show configuration values. For an MCP server with a native binary, the target receives the binary for its own operating system and CPU: the installed one when both machines match, otherwise the variant kept from the same install (see [ABOUT.md](ABOUT.md#binaries)). The target keeps the other variants too, so it can sync the server onward. A binary shared by several agents travels once per sync. Binaries you chose by hand are remembered on the target as well. When the repository shipped no binary for the target's system, sync leaves that server out with a note, and `--overwrite` keeps any copy the target already has.

**Install records on the target.** Synced skills and MCP servers are recorded on the target as if installed there, so `installed`, `update`, and `uninstall` work on them. A source that is a local checkout on the source machine is recorded as its `origin` URL.

**Transport.** `aitools` runs the system `ssh` once per step (version check, optional bootstrap or update, plan, apply). With password or two-factor authentication, that means several prompts; a `ControlMaster` and `ControlPersist` entry in `~/.ssh/config` avoids them. Temporary bundles are private to the user and deleted after the run.

**Versions.** Both machines must run the same major and minor version of `aitools`; patch versions may differ. Without `--auto-update`, a mismatch stops the sync with the command to fix it. `--auto-update` only ever updates the remote copy to the local version, never downgrades it.

### State and trash

`~/.local/state/aitools/` (or `$XDG_STATE_HOME/aitools/`) holds:

- `installs.json`: the install records behind `installed`, `update`, `uninstall`, and `sync`
- `rules.json`: the rules files that sync manages
- `config.json`: the default source set with `use`, the MCP server binaries you chose, and the sync aliases
- `repos/`: cached remote snapshots
- `trash/`: the files the last run removed or rewrote

`~/.local/share/aitools/` (or `$XDG_DATA_HOME/aitools/`) holds MCP server payloads (`mcp/`) and the per-system binaries of installed MCP servers (`binaries/`), which sync sends to machines with another operating system.

Versions before 0.3.0 used another name for these directories; `aitools` moves them, and updates the paths that depend on them, the first time it runs.

The trash keeps exactly one run: the first time a run removes or rewrites something, it empties the trash and stores the previous versions of what it changes, listed with their original paths in `trash/manifest.json`. To undo a run, copy the files back. A file that cannot be moved or copied into the trash is deleted, with a note.

### Operating systems

macOS and Linux, on arm64 and amd64. OS-specific code is isolated in `os_darwin.go` and `os_linux.go`; Windows is supported through WSL2 only; see [Windows (WSL2)](#windows-wsl2).

## Development

Requirements: Go (see `go.mod` for the version) and `make`.

```sh
git clone https://github.com/claudio-silva/aitools.git
cd aitools
make test       # go test and go vet
make dist       # binaries for every platform, and checksums, in dist/
make install    # make dist, then install the binary for this system
```

`make install` copies the binary to `~/bin` or `~/.local/bin`, whichever is on `PATH`.

`make release` tags `v$(cat VERSION)`, builds every platform, and publishes a GitHub release with the binaries and `checksums.txt` that `install.sh`, `self-update`, and `sync --bootstrap` download. The only dependency is [BurntSushi/toml](https://github.com/BurntSushi/toml), compiled into the binary. Implementation plans live in [plans/](plans/).

Issues and pull requests are welcome. Please run `make test` before submitting a change.

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
