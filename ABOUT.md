# Repository format

Any git repository (or local directory) that contains skills or MCP servers is an `aitools` source. Users point the tool at it (`aitools use <repo>`, or a per-command first argument) and get `list`, `install`, `update`, and `uninstall` for everything it publishes. There is no central registry: your repository is the package index.

The layout is free-form. No directory names are required, and no metadata is needed for the common case: a skill is found by its `SKILL.md`, an MCP server by the [standard formats](#standard-mcp-formats) that other clients read, and both are installed to every platform. An optional `aitools.json` adds what a tool can't express on its own: platform limits, files placed outside the skill directory, files left out, and MCP server settings.

## Skills

A skill is a directory containing `SKILL.md`. Discovery follows the rules of the [`skills`](https://github.com/vercel-labs/skills) CLI (`npx skills add`, version 1.11), so a repository offers the same skills through both tools:

1. A valid `SKILL.md` at the repository root makes the whole repository one skill.
2. Otherwise, all of these locations are searched:
   - The directories directly below the repository root.
   - `skills/`, `skills/.curated/`, `skills/.experimental/`, and `skills/.system/`, up to three levels deep. Both `skills/<name>/` and `skills/<group>/<name>/` work.
   - The project skill directories of coding agents, such as `.agents/skills/`, `.claude/skills/`, and `.codex/skills/`, up to three levels deep.
   - The directories listed under `paths` in `skills.sh.json`, up to three levels deep. Each path starts with `./`.
   - The skills of local Claude Code plugins, declared in `.claude-plugin/marketplace.json` and `.claude-plugin/plugin.json`: the `skills` paths and the `skills/` directory of each plugin.
3. If these hold no skills, the whole repository is searched, up to five levels deep, except `dist` and `build` directories.

`node_modules`, `.git`, and `__pycache__` are never searched. In step 2, a skill directory hides any `SKILL.md` nested inside it. These rules also apply:

- **File and directory names:** letter case does not matter in `SKILL.md` and in the standard directories. The file is always installed as `SKILL.md`.
- **Duplicate names:** the first skill found is used. `aitools` warns when the other one's `SKILL.md` is different.
- **Internal skills:** a skill with `metadata.internal: true` in its frontmatter is left out of `list` and `--all`, but can be installed by name. Set `INSTALL_INTERNAL_SKILLS=1` to treat internal skills like any other.
- **Skills used by the repository itself:** skills in agent directories that are listed in `aitools-lock.json` or `skills-lock.json` are skipped, because they come from another repository.
- **Symbolic links:** links to other files of the repository are installed as copies. Links that leave the repository are skipped.
- **Submodules:** submodules on the same host as the repository are included, if `git` is installed.

`SKILL.md` needs YAML frontmatter with `name` and `description`. A skill missing either is skipped with a warning. The installed directory is the name in lowercase, with a hyphen in place of spaces and other separators: `My Skill` becomes `my-skill`. Use the directory name directly to avoid surprises. Quote values that contain `: `. `aitools` can read them unquoted, but warns, because the frontmatter is then not valid YAML and `npx skills` skips the skill.

By default, the whole skill directory is installed — every file except dotfiles, `.DS_Store`, `__pycache__`, `.pyc` files, and `aitools.json` — to every platform. If the skill ships helper scripts or binaries, document in `SKILL.md` how the agent should invoke them; aitools preserves permissions.

### Skill metadata: aitools.json

Put an `aitools.json` next to `SKILL.md`, or describe the skill under `skills.<name>` in the repository's root `aitools.json` (one or the other, not both). Every key is optional:

```json
{
  "platforms": ["codex"],
  "exclude": ["tests", "token-economy-support"],
  "files": [
    { "from": "te-agents/*.toml", "to": "$CODEX_HOME/agents/" },
    { "from": "agents/openai.yaml", "platforms": ["codex"] }
  ],
  "remove": ["$SKILLS_DIR/token-economy", "$CODEX_HOME/agents/te_debug.toml"]
}
```

- `platforms`: the platforms this skill supports: `codex`, `claude-code`, `devin`, `agy`, `grok`. Omitted means all. `cursor` is accepted as another name for `grok`, because Cursor is now Grok Build. When a manifest has `files` entries for `grok`, entries that name only `cursor` do not apply to it.
- `exclude` — paths or globs, relative to the skill directory, left out of the default copy. A match on a directory excludes everything under it.
- `files` — placements beyond the default copy. Each entry is `{"from", "to", "platforms"}`; only `from` is required:
  - `from` is a file, a directory, or a glob such as `te-agents/*.toml`. It stays inside the skill directory and cannot contain `..` or `**`. Its files are taken out of the default copy and installed only as this entry says.
  - `to` is the destination. A glob copies each matched file into the `to` directory under its base name. A trailing slash on `to` does the same for one file. A directory `from` copies that directory's contents into `to`. Omitted, `to` is `from`'s own path inside the skill directory — useful together with `platforms`.
  - `platforms` limits the entry to some of the skill's platforms, e.g. a Codex-only metadata file in an otherwise cross-platform skill.
- `remove` — paths deleted on install and on uninstall when present. Use it for retired skill directories and obsolete files a previous version installed. A path another recorded install still uses is kept.

`SKILL.md` must end up in the destination skill directory.

Variables in `to` and `remove` (longer names expand first):

| Variable | Meaning |
| --- | --- |
| `$SKILL_DIR` | Destination skill directory |
| `$SKILLS_DIR` | Platform skills directory for this install |
| `$PLATFORM_HOME` | Config root for this platform and scope (e.g. global claude-code is `~/.claude`, local codex is `<project>/.codex`) |
| `$CODEX_HOME` | Codex user config directory, in both scopes |
| `$GROK_HOME` | Grok user config directory, in both scopes |
| `$HOME` | Home directory |

`to` and `remove` must expand to an absolute path inside the selected platform directories, `$CODEX_HOME`, `$GROK_HOME`, or the project directory — never the home directory, a platform config root, a skills directory, or `$CODEX_HOME/agents` itself.

Other installers ignore `aitools.json`: `npx skills add` copies the skill directory as-is and leaves `files` placements to the skill itself. A skill that needs a placed file can check for it on first use and place it from its own directory.

## MCP servers

An MCP server is a directory whose `aitools.json` has a `settings` key — any directory except the repository root or a skill directory. The directory name is the server name. Alternatively, describe it under `mcp.<name>` in the root `aitools.json`, with an optional `path` to its directory (default: the repository root).

```json
{
  "settings": {
    "command": "$BINARY",
    "env": { "OPENAI_API_KEY": "$OPENAI_API_KEY" }
  },
  "files": ["server.py", "lib"],
  "message": "Restart the client after installing."
}
```

- `settings` (required) — the object written into each platform's MCP config under `mcpServers.<name>` (JSON) or `mcp_servers.<name>` (Codex and Grok TOML).
- `platforms` (optional): a subset of `codex`, `claude-code`, `devin`, `agy`, `grok`. Omitted means all.
- `files` (optional) — payload paths relative to the server directory, copied to `~/.local/share/aitools/mcp/<name>/`. Entries are strings or `{"from", "to"}` objects, where `to` may use `$SERVER_DIR` and `$HOME`.
- `message` (optional) — shown after install.
- `binaries` (optional): which file is the server's binary on each operating system and CPU. Only needed when `aitools` cannot find the binaries by itself; see [Binaries](#binaries).

Three shapes, in order of how much they ship:

1. **Binary server**: ship a binary; use `$BINARY` in `settings.command`. The binary is copied to `~/bin` or `~/.local/bin`. See [Binaries](#binaries).
2. **Script server** — ship sources via `files`; use `$SERVER_DIR` in `settings` (e.g. `"command": "python3", "args": ["$SERVER_DIR/server.py"]`).
3. **External server:** no `bin/` and no `files`. `settings` alone describes the launcher (`npx`, `uvx`, …). These fit well in the root `aitools.json`.
4. **Remote server:** `settings` has `url`, optional `headers`, and optional `type`: `http` (Streamable HTTP, the default) or `sse` (the deprecated HTTP+SSE transport, which only Claude Code and Grok Build support, so the server is limited to them).

`settings` is written in the form that each platform expects. For a server started by a command, that is the object as it is, except that `"type": "stdio"` is only kept for Claude Code. A remote server's keys are renamed:

| Platform | Address | Headers | Type |
| --- | --- | --- | --- |
| claude-code | `url` | `headers` | `type`: `http` or `sse` |
| codex | `url` | `http_headers` | none |
| devin, agy | `serverUrl` | `headers` | none |
| grok | `url` | `headers` | none |

Placeholders in `settings` string values: `$BINARY` is the installed binary path, `$SERVER_DIR` the managed payload directory, and `$SERVER_DATA` a directory that the server can write to, which is kept across updates (`~/.local/share/aitools/mcp-data/<name>/`). Any other `$NAME` is filled from the environment at install time. On a terminal, the user is asked for missing values (an empty answer leaves the placeholder), and `--raw` writes placeholders as they are. `update` reuses the values that the current configuration entries have for the placeholders, wherever they are: in `env`, in a header such as `Bearer $API_KEY`, or in an argument.

### Standard MCP formats

Without an `aitools.json`, MCP servers are read from the formats that repositories publish for other clients:

| File | Where it is read | Format |
| --- | --- | --- |
| `mcp.json` | The searched directory, and plugin directories | [Agent Plugins](https://agent-plugins.org): `mcpServers` |
| `.mcp.json` | Claude Code plugin directories only; elsewhere it is usually the repository's own development configuration | Claude Code: `mcpServers` |
| `.claude-plugin/plugin.json` | Claude Code plugin directories | `mcpServers`: an object, the path of a file, or a list of these |
| `.claude-plugin/marketplace.json` | The searched directory | `mcpServers` of the plugins whose `source` is a local `./` path |
| `server.json` | The searched directory, and plugin directories | [MCP Registry](https://registry.modelcontextprotocol.io) |

Plugin directories are the local plugins of `marketplace.json`, and the directories up to three levels deep that have a `plugin.json` or a `.claude-plugin/plugin.json`. The searched directory is the repository root, or the directory given in the source (`owner/repo/dir`).

**Choosing among definitions.** `aitools.json` takes precedence over all of these. Among the others, the searched directory comes first, then plugin directories by depth, and within a directory, the files in the order of the table. When two definitions of a name run the same command with the same arguments, or connect to the same address, the `env` or `headers` keys that the first one lacks are added from the second. Otherwise the first one is used, and a definition elsewhere in the repository can be installed by giving its directory as the source: `owner/repo/dir`.

**Variables.** These are converted to `aitools` placeholders:

| In the definition | Becomes |
| --- | --- |
| `${VAR}`, `${env:VAR}`, `${user_config.VAR}` | `$VAR`, filled at install time |
| `${VAR:-default}` | `$VAR`, or `default` when it is not set |
| `${PLUGIN_ROOT}`, `${CLAUDE_PLUGIN_ROOT}`, and a command starting with `./` | `$SERVER_DIR`, with the plugin's directory copied there |
| `${PLUGIN_DATA}`, `${CLAUDE_PLUGIN_DATA}` | `$SERVER_DATA` |

**`server.json`.** The server's name is the part of the registry name after the slash, without a leading or trailing `mcp`, `server`, or `mcp-server`. When nothing else is left, it is the last label of the namespace. `io.github.microsoft/playwright-mcp` is `playwright`, and `ai.perplexity/mcp-server` is `perplexity`. The first package that runs over stdio is used, pinned to its version: `npx -y <package>@<version>` for npm, `uvx <package>==<version>` for PyPI, `docker run -i --rm` with an `-e` option for each environment variable for OCI images, and `dnx <package>@<version> --yes` for NuGet. `runtimeHint` replaces the command, except for OCI images. A version that is still a template, such as `${VERSION}` (which a release process fills in before publishing to the registry), installs the latest version. Without such a package, the first `streamable-http` or `sse` remote is used. Environment variables, arguments, and headers with a `value` keep it, with `{variable}` references as placeholders. Those without a `value` are placeholders when they are required or secret, with their `default` used when they are not set, and are otherwise left out. An optional input whose value uses a variable that is neither required nor has a default is also left out.

When another definition runs the package of a `server.json` (by any version), `server.json` adds the environment variables it declares to that definition instead of becoming a server of its own.

Files that cannot be read, entries without a `command` or `url`, and transports other than stdio, Streamable HTTP, and SSE are skipped with a warning. They never stop the other tools of the repository from being listed.

### Binaries

A binary server can ship one binary per operating system and CPU. `aitools` settles which file to install in this order:

1. The `binaries` key of the server's `aitools.json`.
2. A choice the user made earlier.
3. A file whose name or directory identifies the system, in one of the usual build directories.
4. A file named exactly like the server, in one of the same directories. Its header tells which system it is for; scripts are taken as portable.
5. Asking the user.

**Automatic recognition.** The directories `bin/`, `dist/`, `dist/bin/`, `build/`, `build/bin/`, `out/`, `release/`, and `target/` are searched, first in the server's directory and then at the repository root. Common layouts are recognized, for example for a server named `imagen`:

| Layout | Typical origin |
| --- | --- |
| `bin/imagen-linux-amd64`, `dist/imagen_Darwin_x86_64` | Makefiles, release scripts |
| `dist/imagen_linux_amd64_v1/imagen` | GoReleaser |
| `build/linux-arm64/imagen`, `out/linux/arm64/imagen` | One directory per system |
| `target/x86_64-unknown-linux-gnu/release/imagen` | Cargo |
| `bin/imagen` | A single build |

Common aliases are accepted: `macos`, `mac`, and `osx` for `darwin`; `x64` and `x86_64` for `amd64`; `aarch64` for `arm64`; `universal` and `all` for a macOS binary that runs on every CPU. Names with any other word, such as archives and checksums, are ignored. A binary whose header contradicts its name is ignored with a warning. Git must track the files: build directories are often listed in `.gitignore`. For a server whose `settings` do not use `$BINARY`, only `bin/` is searched.

**Other names and directories.** List the files under `binaries`:

```json
{
  "settings": { "command": "$BINARY" },
  "binaries": {
    "darwin/*": "../../artifacts/imagen-mac",
    "linux/amd64": "../../artifacts/imagen-server-x64",
    "linux/arm64": "../../artifacts/imagen-server-arm"
  }
}
```

A key is `<os>/<arch>`, `<os>/*` for every CPU, or `*` for every system (a script, for example); the most specific one applies. Paths are relative to the server's directory and must stay inside the repository. The list is authoritative: `aitools` reports a system that is not listed, or a listed file that is missing, instead of looking elsewhere.

**Asking.** When nothing above settles the binary, `install` and `update` show the executables found in the repository with the system each one is for, and ask which to use. The answer is saved in `~/.local/state/aitools/config.json` and used for later installs and updates, for as long as the file exists; sync copies it with the server. `--choose-binary` asks again, also when a binary was found automatically. Without a terminal, a server named on the command line is an error that lists the candidates, and `--all` skips it with a warning.

**What happens with the binaries:**

- **Install:** the binary for the running system is copied to the user's bin directory and made executable, even if the repository's file is not. All the binaries identified for the installed version are kept in `~/.local/share/aitools/binaries/<name>/`.
- **Sync:** a machine with another operating system or CPU receives the matching file from that copy, so it gets the same version as the source's install. The target also receives the other variants, so it can sync the server onward to a third system. When no file matches, sync leaves the server out with a note.

## The root aitools.json

Optional. It can hold these keys:

```json
{
  "exclude": ["README.md"],
  "skills": { "auto-routing": { "platforms": ["codex"] } },
  "mcp": { "fetch": { "settings": { "command": "uvx", "args": ["mcp-server-fetch"] } } }
}
```

- `exclude` — applied to every skill, before the skill's own `exclude`. Handy for leaving per-skill READMEs out of installs.
- `skills` — skill metadata by skill name, as an alternative to per-skill files.
- `mcp` — MCP servers by name, each with an optional `path`.

## Compatibility with other aitools versions

A key that `aitools` does not know, in any `aitools.json`, is ignored with a warning; so is an unknown platform name. A repository can therefore adopt new features while some of its users run older versions.

When a manifest does not work correctly without a newer version, set `aitoolsVersion` in it to the version it was written for:

```json
{ "aitoolsVersion": "0.3" }
```

An older `aitools` then refuses the repository and tells the user to update. The user can pass `--no-version-check` to use the repository anyway. The key is accepted in the root manifest and in those of skills and MCP servers.

aitools 0.2.0 and earlier reject unknown keys, `aitoolsVersion` and `binaries` included. To support users of those versions, leave both out and ship `bin/<name>`, the only binary they recognize.

## Example

```text
aitools.json                  {"exclude": ["README.md"]}
skills/
  lite-chrome-automation/     SKILL.md, cdp.mjs, README.md        → all platforms, no metadata
  auto-routing/               SKILL.md, aitools.json, te-agents/   → codex, roles placed in $CODEX_HOME/agents
mcp/
  imagen/                     aitools.json, bin/imagen
```

A working example lives at [claudio-silva/ai-toolbox](https://github.com/claudio-silva/ai-toolbox).

## Where tools land

Skills:

| Platform | Global | Local (project) |
| --- | --- | --- |
| codex | `$CODEX_HOME/skills` | `.agents/skills` or `.codex/skills` |
| claude-code | `~/.claude/skills` | `.claude/skills` |
| devin | `~/.config/devin/skills` | `.devin/skills` |
| agy | `~/.gemini/config/skills` | `.agents/skills` |
| grok | `$GROK_HOME/skills` | `.grok/skills` |

MCP configs:

| Platform | Global | Local (project) |
| --- | --- | --- |
| codex | `$CODEX_HOME/config.toml` | `.codex/config.toml` |
| claude-code | `~/.claude.json` | `.mcp.json` |
| devin | `~/.config/devin/mcp_config.json` | `.devin/mcp_config.json` |
| agy | `~/.gemini/config/mcp_config.json` | `.agents/mcp_config.json` |
| grok | `~/.cursor/mcp.json` or `$GROK_HOME/config.toml` | `.cursor/mcp.json` or `.grok/config.toml` |

`$CODEX_HOME` defaults to `~/.codex` and `$GROK_HOME` to `~/.grok`. Grok Build's MCP servers go to `.cursor/mcp.json` when its desktop app is installed. A project skill for `codex` goes to `.codex/skills` when fewer other installed agents read that folder. The README has [the map of which agents read each location](README.md#which-agents-read-each-location). Shipped binaries go to `~/bin` when it exists and is writable, else `~/.local/bin`. Multi-file MCP payloads (Python/JS trees, data files) go to the managed directory `~/.local/share/aitools/mcp/<name>/` — never into the user's bin directories — and `settings` reference it as `$SERVER_DIR`.

## Install semantics

- `install` copies the skill's files and records the install in `~/.local/state/aitools/installs.json` (including which source repository it came from).
- A destination that already exists and wasn't installed by aitools is left alone — the install fails for that destination rather than overwriting foreign files.
- Reinstalling replaces managed files and deletes files inside the skill directory that the repository no longer ships.
- `uninstall` deletes recorded paths and the skill's `remove` paths, keeping paths still used by another recorded install. Deleted files are kept in `~/.local/state/aitools/trash` until the next run that changes something. Paths outside the platform tool directories are never removed, and a symlinked install aborts the operation.
- With `--platform`, `uninstall` first copies the tool for every other installed agent that loads it from the location being cleared, and records the copy as that agent's install. If an agent cannot keep the tool, it asks before continuing, or stops when it has no terminal; `--yes` accepts.
- An MCP entry in a platform config that aitools didn't record is left in place. `uninstall` removes the recorded binary/payload copies when no other install needs them; for a foreign entry it only removes the config key — never files it didn't write. `install --force`/`uninstall --force` override the foreign-entry guards.
- `update` reinstalls the tools that changed in the repository since they were installed: their files, the places these are installed to, or an MCP server's settings or binary. Changes to other tools of the repository do not matter. Edits made to an installed copy are kept until the tool changes in the repository. For tools that arrived through `sync`, and those installed before version 0.3, there is no record to compare with: they are reinstalled when the repository's files are newer, and, for skills, also different.
- `update` also lists the installed tools that their repository no longer has, and asks whether to uninstall them; `--yes` accepts, and without a terminal they are only listed. A renamed tool is listed under its old name, and the new name has to be installed. Tools whose repository could not be read, or whose `SKILL.md` has become invalid, are not listed.

## The project lock file

`install`, `update`, and `uninstall` with `--local` maintain `aitools-lock.json` in the project's directory. `aitools install --local`, without a repository, tool names, or `--all`, installs what it lists.

```json
{
  "version": 1,
  "skills": {
    "code-review": {
      "source": "https://github.com/owner/repo",
      "commit": "0123456789abcdef0123456789abcdef01234567",
      "path": "skills/code-review",
      "platforms": ["codex", "claude-code"],
      "hash": "a87138a5214cd0383ae19785ee0795d8"
    }
  },
  "mcp": {
    "my-server": {
      "source": "./tools",
      "platforms": ["claude-code"],
      "hash": "fdcdf7341c718a19a1b02a531774270b"
    }
  }
}
```

- `source` (required): the repository's address, with `#ref` when the tool was installed from a branch or tag, or a directory of the project, starting with `./`. User names and tokens in web addresses are left out.
- `commit`: the version to install. Absent for a directory of the project. Without it, the latest version is installed.
- `path`: the skill's directory in the repository. It is needed for skills outside the locations that discovery searches.
- `platforms`: the platforms the tool is for. Absent means every platform whose agent is installed.
- `hash`: identifies the content of the tool in the repository. If the cached snapshot of the repository has that content, nothing is downloaded.

How `install --local` uses it:

- A platform whose agent is not installed is skipped with a note, unless it is named with `--platform`.
- A tool that is already installed at the recorded version is left alone. So is a skill that has no install record but is identical to the recorded version, for example because it was committed or installed with `npx skills`.
- If a tool cannot be installed, the others still are, and the command ends with an error that names it.
- Later updates follow the branch in `source`, not the recorded commit.
- Placeholders in an MCP server's settings are filled from the project's existing configurations, then from the environment, then by asking.

The binaries and payload of an MCP server are shared by all its installs on a machine. If the server is also installed globally or in another project, installing the recorded version changes the program files for those installs too, and `aitools` warns about it.

**Tools that are not recorded.** A tool installed from a directory outside the project is recorded as the `origin` remote of its Git clone, and only when the tool's files are committed, unmodified, and pushed. Otherwise `aitools` prints the reason and leaves the tool out of the file.

**`skills-lock.json`.** In a project without `aitools-lock.json`, the lock file of `npx skills` (versions 1 and 2) is read instead, and never written. The first change `aitools` makes to the project's tools creates `aitools-lock.json` with the skills of that file, which is then no longer read. Skills that `npx skills` installed under another name, or from sources other than Git repositories and local directories, cannot be installed by `aitools` and are left out with a warning.

## Versions

A tool's version is `v` plus the local modification time of its newest installed file, to the minute: `vYYMMDDHHmm`. There is no counter to bump: editing a file in the repository is enough for `update` to install it. `about` prints the repository version; `installed --version` prints the installed copy, and `▲` marks tools where the repository is newer:

```text
◉ auto-routing - v2608151725
▲ imagen - v2601010900 < v2609241803
```

## Commands and options

```text
aitools use [<repo>]
aitools install [<repo>] (<tool>...|--all) [opts]
aitools install --local [opts]
aitools update [<repo>] [<tool>...|--all] [opts]
aitools uninstall [<repo>] (<tool>...|--all) [opts]
aitools list [<repo>] [<tool>...]
aitools installed [<tool>...] [--version]
aitools about|info|show [<repo>] <tool>
aitools pull [<repo>]
aitools cache | cache clear [<repo>]
aitools setup [--remove]
```

| Option | Meaning |
| --- | --- |
| `-g`, `--global` | User-level directories (default for install/update/uninstall) |
| `-l`, `--local` | Project directories |
| `-C`, `--directory DIR` | Project directory for `--local` (default: cwd) |
| `-p`, `--platform NAME` | `codex`, `claude-code`, `devin`, `agy`, `grok`; repeat or comma-separate |
| `-a`, `--all` | Every matching tool (install), every outdated install (update), every recorded install (uninstall) |
| `-n`, `--dry-run` | Print planned changes without touching files |
| `--yes` | `update`: uninstall the tools their repository no longer has, without a prompt. `uninstall`: accept without a prompt that other agents lose a tool |
| `-f`, `--force` | `install`: replace a foreign tool occupying the destination. `uninstall`: also remove copies with no install record |
| `--version` | With `installed`, append each tool's version |
| `--choose-binary` | With `install`/`update`, choose again which repository file is an MCP server's binary |
| `--no-version-check` | Use a repository whose `aitoolsVersion` is newer than this `aitools` |
| `--raw` | With `install`/`update`, write `$NAME` placeholders instead of filling them |
| `-h`, `--help` | General help, or with a command, its options and examples |

A named tool is never installed to a platform it doesn't support. With `--all`, unsupported platforms are skipped.
