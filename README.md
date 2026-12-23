# aitools

**The unified tool manager for AI coding agents.**

`aitools` is a unified CLI for managing the tools and configuration of your AI coding agents, wherever they run.

- **Skills:** install, update, and uninstall skills from any repository, regardless of its layout.
- **MCP servers:** install servers straight from their own repositories, which already describe them in standard formats, and manage their configurations and secrets.
- **Global rules:** keep your agent-wide instructions consistent across agents and machines.
- **Remote sync:** synchronize your setup across machines over SSH.

### One command for every agent

Choose a repository, and install its skills and MCP servers for all the agents they support:

```sh
aitools use owner/repo        # set the default repository
aitools list                  # see what it offers
aitools install some-tool     # install a skill or an MCP server
```

Later, update everything that has a newer version:

```sh
aitools update                # check the repositories, and update the installed tools
```

### MCP servers from their own repositories

Install an MCP server from the repository that publishes it, for every agent at once:

```sh
aitools install perplexityai/modelcontextprotocol perplexity
```

`aitools` reads the definitions that the repository already has for other clients, asks for the API key, and writes each agent's configuration in that agent's own format.

### Develop your own tools

Keep the skills and MCP servers you write in a folder, edit them there, and update every agent with one command:

```sh
aitools use ~/my-tools        # a plain folder is enough; Git is optional
aitools install --all         # install your tools for all your agents
aitools update                # after each change: reinstall what changed
```

### Your agent setup on every machine

Bring a remote machine up to date with your local setup, including the skills and MCP servers you manage with `aitools`, their secrets, and your global rules:

```sh
aitools sync dev@devbox.example.com --send --merge
```

**Supported agents:** Codex · Claude Code · Devin · Antigravity · Grok Build

## Contents

- [What is a tool?](#what-is-a-tool)
- [Why aitools?](#why-aitools)
  - [One tool manager for all your agents](#one-tool-manager-for-all-your-agents)
  - [Aware of what your agents share](#aware-of-what-your-agents-share)
  - [Any repository can be a tool repository](#any-repository-can-be-a-tool-repository)
  - [MCP servers without extra configuration](#mcp-servers-without-extra-configuration)
  - [Made for tool developers too](#made-for-tool-developers-too)
  - [Your tools follow you across machines](#your-tools-follow-you-across-machines)
- [Features](#features)
- [How it compares](#how-it-compares)
  - [Compared with `npx skills`](#compared-with-npx-skills)
- [Developing and publishing tools](#developing-and-publishing-tools)
  - [The development loop](#the-development-loop)
  - [Publishing](#publishing)
- [Install](#install)
  - [Update aitools](#update-aitools)
- [Quick start](#quick-start)
- [Usage](#usage)
  - [Sources](#sources)
  - [Commands](#commands)
  - [Options](#options)
- [Project tools](#project-tools)
  - [The lock file](#the-lock-file)
- [Global rules](#global-rules)
- [Syncing between hosts](#syncing-between-hosts)
- [Supported agents](#supported-agents)
  - [Which agents read each location](#which-agents-read-each-location)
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

## What is a tool?

In `aitools`, a **tool** is anything that extends an AI coding agent's capabilities or shapes its behavior.

Currently, three types of tools are supported:

- **Skills:** reusable instructions, workflows, scripts, and supporting resources that give agents specialized capabilities.
- **MCP servers:** integrations that connect agents to external services, APIs, data sources, and executable tools.
- **Global agent rules:** persistent instructions that define how an agent behaves across all your projects.

Skills and MCP servers can be installed globally (for your user) or locally (for a specific project). Global rules are your own: they are shared between your agents and machines, not installed from a repository. Project-specific rules remain part of their respective project repositories.

Support for hooks, plugins, and other agent artifacts is planned.

## Why aitools?

Your choice of coding agent should not dictate how you manage your tools. Nor should moving to another machine mean rebuilding your agent environment from scratch.

`aitools` addresses both problems through a single, agent-independent tool management system.

### One tool manager for all your agents

Every coding agent has its own conventions for storing skills, configuring MCP servers, and loading instructions. Managing these individually becomes increasingly cumbersome as you adopt more agents and tools.

With `aitools`, you use the same commands regardless of the agent. It takes care of installation paths, configuration formats, supporting files, and platform-specific differences.

### Aware of what your agents share

Many agents also load tools from the folders of other agents. Grok Build and Devin, for example, read Claude Code's skills, so a skill installed for Claude Code alone reaches all three, and deleting it takes it away from all three.

`aitools` knows [which agents read each location](#which-agents-read-each-location), and uses that when you install or uninstall a tool for specific agents:

- **Installing** uses the location that the fewest other agents read, and tells you which other agents will find the tool anyway.
- **Uninstalling** keeps the tool for the agents you did not name. If they were loading it from the location being cleared, they get their own copy first. `aitools` asks for confirmation only when that is not possible.

### Any repository can be a tool repository

There is no central registry to depend on, no account to create, and no mandatory repository structure.

Install tools directly from public and private repositories on GitHub, GitLab, Bitbucket, or your own Git server, or from a local directory. Use existing community skill repositories, maintain your own personal toolbox, or publish a collection of skills and MCP servers for others to install.

Standard skills, and MCP servers described in [standard formats](#mcp-servers-without-extra-configuration), work without additional configuration. An optional `aitools.json` manifest enables more advanced installations, including agent-specific files, custom installation layouts, and MCP servers that ship native binaries.

### MCP servers without extra configuration

Every agent configures MCP servers in its own file and format, so MCP server repositories describe their servers in formats meant for other clients. `aitools` reads these formats, so that the servers described in them can be installed from their own repositories:

- **`mcp.json`** of [Agent Plugins](https://agent-plugins.org).
- **Claude Code plugins and marketplaces:** a plugin's `.mcp.json`, and the `mcpServers` of `plugin.json` and `marketplace.json`.
- **`server.json`** of the [MCP Registry](https://registry.modelcontextprotocol.io): its npm, PyPI, Docker, and NuGet packages, or its remote endpoints.

What `aitools` adds to these definitions:

- **One install for every agent:** the same server is written to Codex, Claude Code, Devin, Antigravity, and Grok Build, each in its own format. This includes remote servers, whose address and headers each agent names differently.
- **Secrets:** API keys referenced as `${VAR}`, or declared as required in `server.json`, are taken from the environment or asked for, and kept when the server is updated.
- **Combined definitions:** when a repository describes the same server in several places, such as a plain `mcp.json` and a marketplace entry that adds the API key, `aitools` combines them.
- **Updates and lock files:** servers installed this way are updated with `aitools update` and recorded in [project lock files](#the-lock-file), like any other tool.

`aitools.json` is still read first, and takes precedence when a repository has both.

### Made for tool developers too

Writing a skill or an MCP server means changing it many times, and each change has to reach every agent that uses it, often on more than one machine. `aitools` was written with this in mind: your working folder is the source, `aitools update` brings the changes to all your agents, and `aitools sync` sends them to a remote machine.

There is nothing to publish, commit, or version first. See [Developing and publishing tools](#developing-and-publishing-tools).

### Your tools follow you across machines

Whether you work on a laptop, run autonomous agents on a remote server, or distribute workloads across several machines, keeping your agent environments consistent should not require maintaining custom scripts or repeating installations.

Install your tools with `aitools`, adjust your global rules as you normally would, then synchronize over SSH:

```sh
# Save the remote host and the sync options under an alias (does not sync yet)
aitools sync dev@devbox.example.com --send --merge --save-alias dev

# Synchronize, now and after each change
aitools sync dev
```

The remote machine also needs `aitools`; add `--bootstrap` to install it there automatically.

Synchronization goes beyond copying files:

- **Complete managed setup:** globally installed skills and MCP servers, with their configurations, secrets, and supporting files, and global rules.
- **Platform awareness:** paths are adapted to the target machine, and compatible native MCP binaries are selected when available.
- **Private by design:** secrets travel directly between your machines over SSH, without passing through a repository or third-party service.
- **Controlled changes:** preview the plan with `--dry-run`. A sync stops before replacing anything that `aitools` did not install, and asks before removing anything.

Your machines can run different operating systems and architectures without requiring separate tool collections.

## Features

| Capability | Description |
| --- | --- |
| **Unified tool management** | Install, update, and uninstall skills and MCP servers using a consistent CLI. |
| **Multi-agent support** | Codex, Claude Code, Devin, Antigravity (`agy`), and Grok Build. |
| **Overlap handling** | Know which agents share each tool location, and uninstall a tool from one agent without taking it from the others. |
| **Flexible tool sources** | Public and private repositories on GitHub, GitLab, Bitbucket, and other Git servers, and local directories, with no mandatory structure. |
| **Tool development** | Use a working folder as the source, and update all your agents after each change. |
| **All kinds of MCP servers** | Install servers that ship a native binary or scripts, run an external command, or connect to a remote URL. |
| **Standard MCP formats** | Install MCP servers from repositories that describe them in `mcp.json`, Claude Code plugins, or `server.json`, with no `aitools.json`. |
| **Secret management** | Read API keys from environment variables or request them during installation. |
| **Shared global rules** | Keep one rules file, and link or copy it to every agent. |
| **Bidirectional SSH sync** | Synchronize managed tools, MCP secrets, and global rules between machines. |
| **Cross-platform awareness** | Adapt installation paths and select compatible binaries for the target OS and CPU. |
| **Global and local installs** | Manage tools for your entire user environment or individual projects. |
| **Project lock file** | Commit the list of a project's skills and MCP servers, and install the same versions on every machine. |
| **Installation tracking** | Track installed files, and protect files that `aitools` did not install. |
| **Recovery** | Files removed or overwritten by the last modifying operation are kept, so that you can restore them. |
| **Zero runtime dependencies** | A single static binary for macOS, Linux, and Windows via WSL2, on arm64 and amd64. |

## How it compares

`aitools` is designed for managing an agent's broader tool environment, rather than addressing only one category of tools or relying on generic configuration file synchronization.

### Compared with `npx skills`

[`npx skills`](https://github.com/vercel-labs/skills), by Vercel, is a popular package manager dedicated to agent skills. Both tools find the same skills in a repository: `aitools` searches the same locations, including the skills declared in Claude Code plugin manifests and in `skills.sh.json`. Existing skill collections work with either.

The main difference is scope: `npx skills` focuses on skill discovery, installation, and distribution, while `aitools` focuses on managing a broader agent tool environment across agents and machines.

| Capability | `aitools` | `npx skills` |
| --- | --- | --- |
| Skill management | ✅ | ✅ |
| MCP server management | ✅ | ❌ |
| MCP servers from `mcp.json`, Claude Code plugins, and `server.json` | ✅ | ❌ |
| Native MCP binary installation | ✅ | ❌ |
| MCP secret synchronization | ✅ | ❌ |
| Global rules management and synchronization | ✅ | ❌ |
| Cross-machine synchronization | ✅ Over SSH | ❌ |
| Installation of additional agent artifacts | ✅ With `aitools.json` | ❌ |
| Private remote repositories | ✅ | ✅ |
| Project lock file for skills | ✅ Also reads `skills-lock.json` | ✅ |
| Project lock file for MCP servers | ✅ | ❌ |
| Searchable skill directory | ❌ | ✅ [skills.sh](https://skills.sh) |
| No runtime required | ✅ | ❌ Requires Node.js |
| Supported agents | 5 | 70+ |

*Comparison as of December 2026.*

**Choose `npx skills`** if you primarily need skills, want access to a searchable skill ecosystem, or use an agent not yet supported by `aitools`.

**Choose `aitools`** if you also manage MCP servers, develop your own tools, maintain multiple coding agents, need to distribute additional agent-specific artifacts, or want to keep your tool environments synchronized across machines.

The two tools can coexist. `aitools` does not synchronize installations made by other tools, and does not modify them unless you use `--force`. To bring an existing skill under its management, uninstall it using its original installer and reinstall it with `aitools`.

## Developing and publishing tools

### The development loop

A folder with your tools can be as simple as this:

```text
my-tools/
├── skills/
│   └── code-review/
│       └── SKILL.md
└── mcp/
    └── my-server/
        ├── aitools.json
        └── server.py
```

Select it once, and install your tools:

```sh
aitools use ~/my-tools
aitools install --all
```

Then repeat as you work:

```sh
aitools update                # reinstall the tools whose files changed, for every agent
aitools sync dev              # send them to a remote machine (a saved sync alias)
```

- **What `update` picks up:** edited, added, and deleted files, changed MCP server settings, and rebuilt MCP server binaries. Tools that did not change are left alone, and so are the API keys already in your agents' configurations.
- **New tools:** `update` only updates what is installed. Install a new tool with `aitools install <name>`.
- **Renamed and deleted tools:** `update` lists the installed tools that are no longer in your folder, and asks whether to uninstall them. A renamed tool counts as a new one.
- **Platforms:** on a remote machine with another operating system or CPU, an MCP server that ships a binary needs a build for that system in your folder. Scripts and skills work everywhere.
- **Restarting agents:** some agents read skills only when a session starts, and a running session keeps the MCP servers it started. `update` reminds you when it changes an MCP server: reconnect it, or restart the session.

### Publishing

To share your tools, push the folder to a Git server. Others can then use it as their source with `aitools use owner/repo`.

Standard skills require only a `SKILL.md` file and their supporting resources. An MCP server that is already described in `mcp.json`, a Claude Code plugin, or `server.json` needs nothing more. For other MCP servers and more advanced installations, the `aitools.json` manifest provides control over configuration, binaries, scripts, supported agents, and installation destinations.

See [ABOUT.md](ABOUT.md) for the complete specification, including tool discovery, manifests, variables, and safety checks.

For a working example of a repository containing agent tools, see [claudio-silva/ai-toolbox](https://github.com/claudio-silva/ai-toolbox).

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
aitools install --all -p codex

# or use a one-off source, without changing the default
aitools install owner/repo some-skill

# see what is installed, and what is outdated
aitools installed --version

# update everything that has a newer version
aitools update

# copy your managed tools and global rules to a development server
aitools sync dev@devbox.example.com --send --merge --dry-run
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
| `https://…`, `git@host:…`, `ssh://…` | Full URLs, for any Git server; `host` can be a host alias from `~/.ssh/config` |
| `owner/repo#ref` | A branch, tag, or commit, with any of the forms above |
| `owner/repo/path`, `owner/repo#ref:path` | Only the tools in one directory of the repository |
| `https://github.com/owner/repo/tree/main/path` | The same, as copied from the browser (GitHub, GitLab, and Bitbucket) |
| `./path`, `~/path`, `/path` | Local directories |

**Cache.** A remote repository is downloaded into a local cache when it is first used. `update` checks the repositories of the tools it updates and downloads those that changed; if a repository cannot be reached, it warns and uses the cached copy. `pull` and `use` always download again. Other commands, such as `list`, `install`, and `installed`, read the cached copy. `aitools cache` lists the cached snapshots, and `aitools cache clear [repo]` deletes them.

**Local clones.** `update` installs from a local directory as it is. To get new commits first, run `aitools pull` (which runs `git pull` there) or update the clone yourself.

**Private repositories.** Public repositories on GitHub, GitLab, and Bitbucket are downloaded over HTTPS, without an account or Git. When the host refuses the download, `aitools` reads the repository with `git` and your own credentials: first over HTTPS with Git's credential helpers, then over SSH with your keys. Repositories on other servers are always read with `git`.

To use a specific SSH key, define a host alias in `~/.ssh/config`:

```
Host github-work
  HostName github.com
  User git
  IdentityFile ~/.ssh/id_work
  IdentitiesOnly yes
```

Then use the alias as the host:

```sh
aitools use git@github-work:acme/tools
```

### Commands

| Command | What it does |
| --- | --- |
| `use [repo]` | Show or set the default source; `use -` clears it |
| `install [repo] [tool...]` | Install tools; `--all` installs every matching tool |
| `install --local` | Install the tools in the project's [lock file](#the-lock-file) |
| `update [repo] [tool...]` | Check the repositories for changes, reinstall the tools whose files changed, and offer to uninstall those that no longer exist there |
| `uninstall [repo] [tool...]` | Remove tools that `aitools` installed |
| `list [repo] [tool...]` | List the repository's tools, by platform |
| `installed [tool...]` | List installed tools: ◉ managed, ◎ other, ▲ update available |
| `about`, `info`, `show <tool>` | Show details and install status for one tool |
| `pull [repo]` | Refresh the source snapshot (`git pull`, or a new download) |
| `cache`, `cache clear [repo]` | List or delete cached remote snapshots |
| `rules [link\|copy\|unlink]` | Share one global rules file between your agents; see [Global rules](#global-rules) |
| `sync <host>` | Copy managed tools and global rules to or from another host; see [Syncing between hosts](#syncing-between-hosts) |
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
| `-p`, `--platform NAME` | `codex`, `claude-code`, `devin`, `agy`, or `grok`; repeat the option or separate names with commas |
| `-a`, `--all` | `install`: every matching tool. `update`: every outdated install. `uninstall`: every recorded install in scope |
| `-n`, `--dry-run` | Show the changes without making them |
| `-f`, `--force` | Replace or remove tools that `aitools` did not install, and rewrite JSON configs that contain comments (the comments are lost) |
| `--raw` | With `install` or `update`, write MCP `$NAME` placeholders instead of filling them in |
| `--choose-binary` | With `install` or `update`, choose again which repository file is an MCP server's binary; see [MCP server binaries](#mcp-server-binaries) |
| `--no-version-check` | Use a repository whose manifest requires a newer `aitools` |
| `--yes` | With `update`, `uninstall`, or `sync`, accept without a prompt what `aitools` would otherwise ask about |
| `--keys` | With `update`, also re-resolve secrets in config entries that are not outdated |
| `--version` | With `installed`, append each tool's version |

Without `--platform`, a tool is installed for every platform it supports. Antigravity and Grok Build are only included when their agent is installed, so `aitools` does not create `~/.gemini` or `~/.grok` on machines that don't use them. `aitools help <command>`, or `aitools <command> --help`, shows a command's options and examples.

## Project tools

With `--local`, `aitools` installs tools for one project instead of your whole user account. The project is the current directory, or the one given with `-C`:

```sh
aitools install owner/repo some-skill --local    # for the project in the current directory
aitools installed --local                        # what the project has
aitools update --local                           # update the project's tools
```

Your home directory is not a project: the agent folders in it are the global ones. `--local` is refused there, and `installed` lists only the global tools.

### The lock file

Local installs are listed in `aitools-lock.json`, in the project's directory, with the repository and the exact commit each tool came from. Commit the file to share the project's tools with your team and your other machines. To install what it lists, run this in the project:

```sh
aitools install --local
```

- **What it covers:** skills and MCP servers. Global rules are not project tools, so they are not included.
- **Versions:** everyone gets the recorded commits, even when the repositories have newer ones. `aitools update --local` moves to the newer versions and records them.
- **Agents:** each tool is installed for the agents it was recorded for. Those that are not installed on your machine are skipped and listed.
- **Secrets:** the file never contains them. An MCP server that needs an API key takes it from the environment, or `aitools` asks for it. The agents' own configurations in the project, such as `.mcp.json`, do contain the keys, so add them to `.gitignore`, or install with `--raw` to keep placeholders in them.
- **Local edits:** skills you changed in the project are not replaced while the recorded version is the one you have. A tool that `aitools` did not install is replaced only with `--force`.
- **Tools from a local folder:** a folder inside the project is recorded with its relative path. A folder outside it is recorded as its Git remote, if the tool's files are committed and pushed. Otherwise, `aitools` installs the tool and tells you why it is not in the lock file.

**Using it with `npx skills`.** If a project has no `aitools-lock.json`, `aitools install --local` installs the skills listed in the `skills-lock.json` of `npx skills`. `aitools` never changes that file. The first time you install, update, or uninstall one of the project's tools with `aitools`, it creates `aitools-lock.json` with the same skills, and uses only that file from then on.

The format is described in [ABOUT.md](ABOUT.md#the-project-lock-file).

## Global rules

Each agent reads its global rules from its own file, such as `~/.claude/CLAUDE.md` or `~/.codex/AGENTS.md`. `aitools rules` lets you keep them in one central file:

```sh
aitools rules link                    # link each agent's file to ~/AGENTS.md
aitools rules link ~/my-rules.md      # or to another file, which is then remembered
aitools rules                         # show the state of each agent's file
aitools rules unlink                  # remove the links
aitools rules copy                    # give each agent a copy instead of a link
```

- **Links or copies:** with links, an edit to the central file applies to every agent at once. With copies, run `aitools rules copy` again after each edit. `copy` also turns existing links into copies, and `link` turns unedited copies into links.
- **Existing files:** a file whose content is different from the central file is replaced only with `--force`. Merge what you want to keep first. Replaced files are kept in the [trash](#state-and-trash) until the next run that changes something.
- **After `unlink`,** the agents that were linked have no global rules until you link or copy again.
- **Agents:** the installed ones, or those given with `--platform`. Grok Build also reads Claude Code's global rules, so it is skipped when both are installed, unless you name it.

To share the rules with your other machines, use `aitools sync`. It copies the content of linked files, so the target does not need the central file. On a target where an agent's file is itself a link, sync leaves that file alone.

## Syncing between hosts

`aitools sync` copies your managed skills, MCP servers, and global rules between this machine and another one over SSH:

```sh
# preview, then copy everything from this machine to a server
aitools sync dev@devbox.example.com --send --merge --dry-run
aitools sync dev@devbox.example.com --send --merge

# make this machine's Codex skills mirror the server's
aitools sync devbox --receive --overwrite --sync-skills -p codex
```

To repeat a sync, save it under an alias. `--save-alias` saves the host and options without running the sync:

```sh
aitools sync dev@devbox.example.com --send --merge --save-alias dev
aitools sync dev                  # run it
aitools sync dev --dry-run        # options can be added or replaced
aitools sync --list-alias
aitools sync --delete-alias dev
```

Every sync needs:

- **A host**: `[user@]host[:port]`, or `[user@][address]:port` for an IPv6 address. Keys, jump hosts, host aliases, and other SSH settings come from `~/.ssh/config`.
- **A direction**: `--send` copies from this machine to the host; `--receive` copies from the host to this machine.
- **A mode**:

  | Mode | Missing on the target | Different on the target | Managed, but only on the target |
  | --- | --- | --- | --- |
  | `--overwrite` | install | replace | remove (after confirmation) |
  | `--merge` | install | replace | keep |
  | `--update` | skip | replace, if the target manages it | keep |

What gets copied:

- **Skills and MCP servers** that `aitools` installed globally on the source. Tools installed by other means are not copied.
- **Global rules**: the `AGENTS.md`, `CLAUDE.md`, and `GEMINI.md` files in the agents' home directories, and their global rules folders (see [Sync in detail](#sync-in-detail)).
- `--sync-skills`, `--sync-mcp`, and `--sync-rules` limit the kinds (`--sync-rules` refers to global rules); without them, all three are synced. `--platform` limits the agents.
- Only agents installed on **both** machines are synced. Other agents are skipped and their files left alone.

The remote host needs `aitools` too. `--bootstrap` installs it there when it is missing, and `--auto-update` updates it when it is older than the local copy. Both run as the SSH user and never use `sudo`.

Before changing anything, `aitools` shows the plan and checks every conflict. A sync stops without changes when it would replace something `aitools` did not install; `--force` allows the replacement. `--overwrite` asks before removing anything; `--yes` accepts without a prompt, which scripts need. A global rules file that is a symbolic link on the target is never replaced.

An alias holds the host, direction, mode, kinds, platforms, `--bootstrap`, and `--auto-update`. Options given with an alias replace the saved ones of the same sort: `aitools sync dev --receive` reverses the direction and keeps the rest. `--dry-run`, `--force`, and `--yes` are never saved, so a saved `--overwrite` still asks before removing anything. Aliases are stored in this machine's `config.json` and are not copied by sync. An alias takes precedence over an SSH host with the same name.

> **Trust:** syncing in either direction means trusting the other machine. An MCP server entry is a command that the agent runs, and sync copies secrets stored in managed MCP configurations as they are.

## Supported agents

| Platform name | Agent | Skills (global) | MCP config (global) |
| --- | --- | --- | --- |
| `codex` | OpenAI Codex | `$CODEX_HOME/skills` | `$CODEX_HOME/config.toml` |
| `claude-code` | Claude Code | `~/.claude/skills` | `~/.claude.json` |
| `devin` | Devin | `~/.config/devin/skills` | `~/.config/devin/mcp_config.json` |
| `agy` | Google Antigravity | `~/.gemini/config/skills` | `~/.gemini/config/mcp_config.json` |
| `grok` | Grok Build: the terminal agent, and the desktop app (formerly Cursor) | `$GROK_HOME/skills` | `~/.cursor/mcp.json` or `$GROK_HOME/config.toml` |

`$CODEX_HOME` defaults to `~/.codex` and `$GROK_HOME` to `~/.grok`. Project-scope locations are listed under [Install locations](#install-locations).

**Grok Build.** Its terminal agent and desktop app read the same skills, but the desktop app reads MCP servers only from `.cursor/mcp.json`. `aitools` writes them there when the desktop app or the former Cursor CLI is installed, because the terminal agent reads that file too, and to `config.toml` otherwise. If you install the desktop app later, the next `aitools update` moves the servers. `cursor` is still accepted as another name for `grok`, in options and in `aitools.json`.

### Which agents read each location

🏠 the agent's own location, where `aitools` installs · 👁️ the agent also reads it · ➖ the agent does not read it. Where Grok Build's terminal agent and desktop app differ, the cell says which one reads the location.

**Skills**

| Location | Codex | Claude Code | Devin | Antigravity | Grok Build |
| --- | :---: | :---: | :---: | :---: | :---: |
| `~/.codex/skills` | 🏠 | ➖ | 👁️ | ➖ | 👁️ desktop |
| `~/.claude/skills` | ➖ | 🏠 | 👁️ | ➖ | 👁️ |
| `~/.config/devin/skills` | ➖ | ➖ | 🏠 | ➖ | ➖ |
| `~/.gemini/config/skills` | ➖ | ➖ | ➖ | 🏠 | ➖ |
| `~/.grok/skills` | ➖ | ➖ | ➖ | ➖ | 🏠 |
| `~/.agents/skills` | 👁️ | ➖ | 👁️ | 👁️ | 👁️ |
| `~/.cursor/skills` | ➖ | ➖ | 👁️ | ➖ | 👁️ |
| `<project>/.agents/skills` | 🏠 | ➖ | 👁️ | 🏠 | 👁️ |
| `<project>/.codex/skills` | 🏠 | ➖ | 👁️ | ➖ | 👁️ desktop |
| `<project>/.claude/skills` | ➖ | 🏠 | 👁️ | ➖ | 👁️ |
| `<project>/.devin/skills` | ➖ | ➖ | 🏠 | ➖ | ➖ |
| `<project>/.grok/skills` | ➖ | ➖ | ➖ | ➖ | 🏠 |
| `<project>/.cursor/skills` | ➖ | ➖ | 👁️ | ➖ | 👁️ |

**MCP servers**

| Location | Codex | Claude Code | Devin | Antigravity | Grok Build |
| --- | :---: | :---: | :---: | :---: | :---: |
| `~/.codex/config.toml` | 🏠 | ➖ | ➖ | ➖ | ➖ |
| `~/.claude.json` | ➖ | 🏠 | 👁️ | ➖ | 👁️ terminal |
| `~/.config/devin/mcp_config.json` | ➖ | ➖ | 🏠 | ➖ | ➖ |
| `~/.gemini/config/mcp_config.json` | ➖ | ➖ | ➖ | 🏠 | ➖ |
| `~/.cursor/mcp.json` | ➖ | ➖ | 👁️ | ➖ | 🏠 |
| `~/.grok/config.toml` | ➖ | ➖ | ➖ | ➖ | 🏠 terminal |
| `<project>/.codex/config.toml` | 🏠 | ➖ | ➖ | ➖ | ➖ |
| `<project>/.mcp.json` | ➖ | 🏠 | 👁️ | ➖ | 👁️ terminal |
| `<project>/.devin/mcp_config.json` | ➖ | ➖ | 🏠 | ➖ | ➖ |
| `<project>/.agents/mcp_config.json` | ➖ | ➖ | ➖ | 🏠 | ➖ |
| `<project>/.cursor/mcp.json` | ➖ | ➖ | 👁️ | ➖ | 🏠 |
| `<project>/.grok/config.toml` | ➖ | ➖ | ➖ | ➖ | 🏠 terminal |

With `$CODEX_HOME` or `$GROK_HOME` set, `aitools` installs to that directory instead of `~/.codex` or `~/.grok`.

The map describes the agents as of December 2026. `aitools` uses it as follows:

- **Only installed agents count,** and settings that turn off the sharing are respected: `read_config_from` in Devin's `config.json`, and `[compat.claude]` and `[compat.cursor]` in Grok Build's `config.toml`.
- **`install`** picks, among an agent's own locations, the one the fewest other agents read. For a project skill for Codex alone, for example, that is `.codex/skills` instead of `.agents/skills` when Antigravity is installed. It then lists the other agents that find the tool as well.
- **`uninstall --platform`** gives the tool to the agents that would lose it, in their own location, and lists the named agents that still find it somewhere else. If an agent cannot keep the tool, for example because something else has its name there, `aitools` asks before continuing; `--yes` accepts without a prompt, which scripts need.
- **`uninstall` without `--platform`** removes the tool for every agent.
- **`installed`** shows the tools an agent finds outside its own location on a line starting with `+`.

## Windows (WSL2)

There is no native Windows version yet. On Windows, `aitools` runs inside [WSL2](https://learn.microsoft.com/windows/wsl/install), where it is the regular Linux version: it manages the agents that run **inside WSL**, whose files are in your Linux home directory. Agents installed on Windows read their configuration from `C:\Users\<you>` and are not managed.

| Where the agent runs | Managed by `aitools` in WSL |
| --- | --- |
| In a WSL terminal, such as Claude Code or the Codex CLI installed in WSL | Yes |
| As a Windows application or in PowerShell | No |
| As a Windows editor connected to WSL, such as the Grok Build desktop app | Project installs (`--local`); see below |

**Setup.** In a WSL terminal, not in PowerShell:

1. Install your agents inside WSL, even if you already have them on Windows.
2. Create the directory for the command with `mkdir -p ~/.local/bin`, and run the [install command](#install).
3. If `aitools` is not found afterwards, open a new WSL terminal. Ubuntu adds `~/.local/bin` to `PATH` at login, and only when the directory exists.

**Recommendations and limitations:**

- **Keep projects in the Linux file system** (`~/projects`, not `/mnt/c/...`). It is faster, and file permissions work as on Linux.
- **Windows agents can be mistaken for WSL agents.** WSL adds the Windows `PATH` to its own, so an agent installed only on Windows can look installed. `aitools` may then create configuration in WSL that nothing reads. Name the agents you use with `--platform`, or turn the behavior off with `appendWindowsPath=false` under `[interop]` in `/etc/wsl.conf`, followed by `wsl --shutdown` in PowerShell. Turning it off also removes commands such as `code` and `explorer.exe` from the WSL `PATH`.
- **The Grok Build desktop app is a Windows application** even when it has a WSL folder open, and depending on the window it may read its user-level configuration from Windows. Install tools for it in the project instead: `aitools install <tool> --local -p grok`.
- **Don't share one configuration between Windows and WSL**, for example by pointing `CODEX_HOME` at `/mnt/c/Users/<you>/.codex`. Skills would work in both, but MCP servers are written with Linux paths and Linux binaries, which Windows agents cannot run.
- **SSH settings are separate.** [Sync](#syncing-between-hosts) uses the keys and `~/.ssh/config` of WSL, not those of Windows.
- **Start syncs from WSL.** Other machines usually cannot reach WSL over SSH, because it runs no SSH server by default and is behind Windows' network. Start the sync in WSL instead, with `--send` or `--receive`.

## Reference

### Install locations

Skills:

| Platform | Global | Local (project) |
| --- | --- | --- |
| codex | `$CODEX_HOME/skills` | `.agents/skills` or `.codex/skills` |
| claude-code | `~/.claude/skills` | `.claude/skills` |
| devin | `~/.config/devin/skills` | `.devin/skills` |
| agy | `~/.gemini/config/skills` | `.agents/skills` |
| grok | `$GROK_HOME/skills` | `.grok/skills` |

MCP configurations:

| Platform | Global | Local (project) |
| --- | --- | --- |
| codex | `$CODEX_HOME/config.toml` | `.codex/config.toml` |
| claude-code | `~/.claude.json` | `.mcp.json` |
| devin | `~/.config/devin/mcp_config.json` | `.devin/mcp_config.json` |
| agy | `~/.gemini/config/mcp_config.json` | `.agents/mcp_config.json` |
| grok | `~/.cursor/mcp.json` or `$GROK_HOME/config.toml` | `.cursor/mcp.json` or `.grok/config.toml` |

Where there are two, [Supported agents](#supported-agents) explains which one is used. Codex and Antigravity can share a project's `.agents/skills`. Uninstalling such a skill for Antigravity moves Codex's copy to `.codex/skills`. Uninstalling it for Codex leaves it in place, because Antigravity reads no other project folder.

Antigravity accepts comments and trailing commas in its JSON configuration and may leave an empty file. `aitools` reads such files, but rewriting a file with comments would drop them, so it only does that with `--force`. Edits to agent configurations preserve the file's permissions and the configuration outside the edited entry.

### MCP server binaries

When a server runs a native binary, `aitools` installs the one for your operating system and CPU. It uses the repository's manifest if that lists the binaries, and otherwise recognizes the usual build directories and file names, such as `bin/<name>-linux-amd64` or `dist/<name>_darwin_arm64/<name>`. The executable's header is checked, so a binary for another system is never installed.

When the binary cannot be identified, `aitools` lists the executables in the repository and asks which one to use. The choice is saved for later installs and updates, and [sync](#syncing-between-hosts) copies it to the other machine. `aitools update <name> --choose-binary` changes it. The complete lookup order is specified in [ABOUT.md](ABOUT.md#binaries).

### Ownership and safety

- `aitools` records every install. A file or entry at a destination without a record is *foreign*: `install` stops instead of replacing it, and `uninstall` leaves it alone, unless `--force` is given.
- Destinations are validated: a skill's files can only land inside the agent directories and the project directory, never in the home directory itself or a skills directory root.
- A symbolic link at a destination is never followed for writing.

### Sync in detail

**Scope.** A sync covers the selected kinds and platforms, global scope only. Within that scope, `--overwrite` makes the target's managed items match the source's; items outside the scope, and foreign items anywhere, are left alone. A platform is in scope only when its agent is installed on both machines, so a machine without Codex never mirrors "no Codex skills" onto one that has them.

**Global rules files.** These files are synced when they exist on the source:

| Platform | Files | Folders |
| --- | --- | --- |
| agy | `~/.gemini/AGENTS.md`, `~/.gemini/GEMINI.md`, `~/.gemini/config/AGENTS.md`, `~/.gemini/config/GEMINI.md` | `~/.gemini/config/rules/` |
| codex | `$CODEX_HOME/AGENTS.md` | |
| claude-code | `~/.claude/CLAUDE.md`, `~/.claude/AGENTS.md` | `~/.claude/rules/` |
| devin | `~/.config/devin/AGENTS.md` | |
| grok | `AGENTS.md`, `Agents.md`, `AGENT.md`, `CLAUDE.md`, `Claude.md`, and `CLAUDE.local.md` in `$GROK_HOME` | `$GROK_HOME/rules/`, `~/.cursor/rules/` |

Global rules files are subject to the same ownership checks as tools: a file that already exists on the target and was not put there by a sync is foreign. A symbolic link on the source is copied as the file it points to. A symbolic link on the target is skipped, even with `--force`, so a setup that links several agents' `AGENTS.md` to one shared file stays intact. Grok Build also reads Claude Code's global rules by default, so syncing those affects Grok Build on the target as well.

**MCP servers.** The current entry in the source's agent configuration is copied, including changes made after installation. Paths of the server's binary and payload are rewritten for the target. Secrets stored literally in the entry are copied as they are; placeholders stay placeholders, and the target never prompts. Plans and logs never show configuration values. For an MCP server with a native binary, the target receives the binary for its own operating system and CPU: the installed one when both machines match, otherwise the variant kept from the same install (see [ABOUT.md](ABOUT.md#binaries)). The target keeps the other variants too, so it can sync the server onward. A binary shared by several agents travels once per sync. Binaries you chose by hand are remembered on the target as well. When the repository shipped no binary for the target's system, sync leaves that server out with a note, and `--overwrite` keeps any copy the target already has.

**Install records on the target.** Synced skills and MCP servers are recorded on the target as if installed there, so `installed`, `update`, and `uninstall` work on them. A source that is a local checkout on the source machine is recorded as its `origin` URL.

**Transport.** `aitools` runs the system `ssh` once per step (version check, optional bootstrap or update, plan, apply). With password or two-factor authentication, that means several prompts; a `ControlMaster` and `ControlPersist` entry in `~/.ssh/config` avoids them. Temporary bundles are private to the user and deleted after the run.

**Versions.** Both machines must run the same major and minor version of `aitools`; patch versions may differ. Without `--auto-update`, a mismatch stops the sync with the command to fix it. `--auto-update` only ever updates the remote copy to the local version, never downgrades it.

### State and trash

`~/.local/state/aitools/` (or `$XDG_STATE_HOME/aitools/`) holds:

- `installs.json`: the install records behind `installed`, `update`, `uninstall`, and `sync`
- `rules.json`: the global rules files that sync manages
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

`make release` tags `v$(cat VERSION)`, builds every platform, and publishes a GitHub release with the notes in `release-notes/v<version>.md`, the binaries, and the `checksums.txt` that `install.sh`, `self-update`, and `sync --bootstrap` download. It stops if the notes are missing, or if anything is uncommitted or not pushed. The only dependencies are [BurntSushi/toml](https://github.com/BurntSushi/toml) and [go.yaml.in/yaml](https://github.com/yaml/go-yaml), compiled into the binary. Implementation plans live in [plans/](plans/).

Issues and pull requests are welcome. Please run `make test` before submitting a change.

## License

Licensed under the [Apache License, Version 2.0](LICENSE).
