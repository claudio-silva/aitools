# Implementation plan: remote synchronization in `aitools`

## Status

Milestones 1 to 5 are implemented in 0.3.0 (not yet released). Tested against a Linux server: skills and MCP servers (macOS to Linux binaries included) in both directions, overwrite removals with and without `--yes`, and rules in dry runs. Still open:

- publish the 0.3.0 release with Linux assets, then test `--bootstrap` and `--auto-update` against it (both depend on a published release);

Decisions made during implementation, which supersede the sections below where they differ:

- **Scope needs the agent on both hosts.** A platform is synced only when its agent is installed on the source and on the target (sections 3.2 and 4 said target only). Otherwise an inbound `--overwrite` from a host without Cursor removed every managed Cursor skill on the target, because "no Cursor items exported" looked like "Cursor items deleted".
- **Cursor is part of `grok`.** Cursor was renamed Grok Build on 30 November 2026, so the separate `cursor` platform described below was dropped before the release. `cursor` is accepted as another name for `grok`, and `~/.cursor/rules` is synced as one of Grok's global rules folders.
- **Default platforms for agy and grok.** Without `--platform`, `install` targets Codex, Claude Code, and Devin as before, plus agy and grok only when their agent is installed, so `aitools` does not create `~/.gemini` or `~/.grok` on machines that don't use them.
- **No separate `plan` peer command.** `sync-peer apply --plan-only` returns the plan as JSON; `sync-peer apply --expect=<digest>` applies it (section 5).
- **Portable sources.** An install record whose source is a local checkout on the source host is exported as the checkout's `origin` URL, or with no source when it has none. A record whose source differs on the target is refreshed without touching files.
- **Identical foreign rules files are adopted.** A rules file on the target with exactly the source's content is recorded in `rules.json` without `--force`, since no file changes.
- **MCP binaries across systems (replaces section 13's "same runtime only").** Install keeps every binary identified for the installed version in `~/.local/share/aitools/binaries/<name>/`. Sync sends the target's variant from there, so it matches the installed version without fetching the repository. Without a matching variant, the server is withheld: the manifest lists it under `withheld`, the target notes it, and `--overwrite` does not prune the target's copy. The other variants travel with the server (root `stash`), so the target can sync onward; identical files are stored once per bundle.
- **Binary names are not fixed (replaces section 13's "Normal installation").** A binary comes from the manifest's `binaries` key, a saved user choice, automatic recognition in the usual build directories, or a question to the user, in that order. Executable headers are checked, so a binary for another system is never installed. Choices are stored in `config.json` per repository and server, and sync copies them.
- **Unknown manifest keys warn instead of failing**, because manifests and installed versions drift apart. `aitoolsVersion` is the explicit way to require a newer version; `--no-version-check` overrides it.
- **Rules are a third kind of tool**, managed through sync only; installing rules from repositories is not designed yet.
- **Bundle version field.** The manifest's format field is `bundle` (section 7 example used `protocol`).

## 1. Objective

Add a peer-to-peer synchronization feature to `aitools`:

```sh
aitools sync dev@devbox.example.com --outbound --overwrite \
  --platform agy --platform codex --platform claude-code \
  --platform devin --platform cursor --platform grok \
  --sync-skills --sync-mcp --sync-rules
```

The feature must:

- synchronize only `aitools`-managed skills and MCP servers;
- synchronize global rules files as a third artifact kind, with the same ownership model as the other kinds;
- support outbound and inbound synchronization;
- require a peer `aitools` installation on the remote host, of a compatible version;
- bootstrap the peer only when `--bootstrap` is present, and update it only when `--auto-update` is present;
- run all remote operations as the SSH user, never through `sudo`;
- preserve foreign, unmanaged resources unless `--force` is present;
- never overwrite destination rules symlinks;
- skip agents that are not installed on the target;
- work between macOS and Linux hosts.

Relevant existing files are [main.go](../main.go), [paths.go](../paths.go), [skills.go](../skills.go), [mcp.go](../mcp.go), [state.go](../state.go), [discover.go](../discover.go), [source.go](../source.go), [plan.go](../plan.go), and [os_darwin.go](../os_darwin.go).

## 2. Command-line contract

Add:

```text
aitools sync [user@]host[:port]
  (--outbound | --inbound)
  (--overwrite | --merge | --update)
  [--bootstrap] [--auto-update]
  [--sync-skills] [--sync-mcp] [--sync-rules]
  [-p|--platform PLATFORM]...
  [-n|--dry-run]
  [-f|--force]
  [--yes]

aitools self-update [VERSION]
```

Validation rules:

1. Exactly one endpoint is required. Accepted forms: `host`, `user@host`, `host:port`, `user@host:port`, and for IPv6 literals `[addr]` or `[addr]:port` (with optional `user@` prefix), where the brackets are literal. `port` must be numeric, 1 to 65535. A host starting with `-` is rejected.
2. The endpoint is parsed by `sync` itself. It must bypass `looksLikeSource`, because `scpLike` (`^git@([^:]+):(.+)$` in [source.go:46](../source.go#L46)) would otherwise treat `git@host:2222` as a repository.
3. Exactly one direction is required: `--outbound` or `--inbound`.
4. Exactly one mode is required: `--overwrite`, `--merge`, or `--update`. There is no default mode.
5. Direction and mode flags have no short forms. In particular, `-o`/`-O` were rejected because they differ only by case on a destructive command.
6. If none of `--sync-skills`, `--sync-mcp`, or `--sync-rules` is present, synchronize all three kinds. If one or more are present, synchronize only those kinds.
7. Reuse the existing `--platform` option. It applies uniformly to skills, MCP servers, and rules. Without `--platform`, it keeps its current meaning: every platform (`selectedPlatforms(nil)` returns nil in [main.go:619](../main.go#L619)). Agent detection (section 3.2) then narrows that to the agents present on the target.
8. Reuse `--dry-run` and `--force`. Do not repurpose `--raw`, `--keys`, `--all`, `--remove`, or local-scope options for sync.
9. `--yes` accepts the removal confirmation (section 3.1). It is a new boolean option accepted only by `sync`.
10. Local/project scope is out of scope for version 1. Synchronization is global/user scope only.

### SSH session configuration

`aitools` exposes only user, host, and port. Everything else needed to establish the session (keys, agent forwarding, jump hosts, host aliases, control sockets, known-hosts policy) is configured outside `aitools`, normally in `~/.ssh/config`. User and port are optional on the command line: when omitted, OpenSSH resolves them as usual, so a host alias defined in `~/.ssh/config` works as the endpoint.

`aitools` invokes `ssh [-p PORT] [-l USER] -- HOST <remote command>` with each element as a separate exec argument.

`aitools` never uses `sudo`. If the session ends up running as `root` (because the user wrote `root@` or because their SSH configuration selects it), `hello` reports it and `aitools` prints `connected as root` before the plan so the user notices.

## 3. Mode semantics

All mode decisions are scoped to the selected platforms and kinds. For example, synchronizing only `claude-code` skills must never remove or modify `codex` resources, MCP servers, or rules.

"Managed" means "has an `aitools` record on that host": an `installs.json` entry for skills and MCP servers, a `rules.json` entry for rules (section 10). Anything else at a destination path is foreign. This applies to rules exactly as to the other kinds: pre-existing rules files on the target are foreign until a sync with `--force` replaces them and records them.

| Mode | Source artifact missing at target | Target artifact differs | Managed artifact exists only at target |
| --- | --- | --- | --- |
| `--overwrite` | install it | replace it | remove it (after confirmation) |
| `--merge` | install it | replace it | keep it |
| `--update` | do not install it | replace it only when a target record exists | keep it |

Additional rules:

- `--overwrite` is mirror semantics within the selected scope, not across the whole home directory.
- Foreign resources are never replaced or removed unless `--force` is also present.
- A foreign resource that blocks installation is a preflight error without `--force`.
- Foreign target-only resources are left untouched in every mode, with or without `--force`.
- Destination rules symlinks are never overwritten, even with `--force`. They are skipped with a clear warning.
- In update mode, "exists at the target" means "a target record exists", for every kind. A record counts even when part of its payload is missing, so update mode repairs incomplete managed installations. A foreign file at the path without a record does not count.
- Build the complete plan and perform all conflict checks before mutating anything. Sync is not transactional as a whole, but no action should begin when a known conflict will fail later.

### 3.1 Removal confirmation

Removals in `--overwrite` mode are implicit, so they are confirmed separately:

- the plan output always lists every removal, grouped by kind and platform;
- when removals exist and stdin is a terminal, `aitools` asks once for confirmation before applying anything;
- `--yes` skips the question;
- when stdin is not a terminal and `--yes` is absent, `aitools` stops before mutating anything and says to rerun with `--yes`;
- `--force` does not imply `--yes`: `--force` authorizes replacing foreign resources, `--yes` authorizes the removals the mode implies. Keeping them separate means accepting one never silently grants the other.

The confirmation always happens on the local machine, even for outbound sync, because the remote `apply` runs with the bundle on stdin and has no terminal. See section 5 for the two-phase flow.

### 3.2 Agents absent on the target

A platform whose agent is not installed on the target is skipped entirely: nothing is installed, updated, replaced, or removed for it, and the plan output lists it as `skipped: <platform> agent not found on <host>`. Detection runs on the target (`hello` reports it, section 5).

An agent counts as installed when one of its executables is found, searching `PATH` first and then the fixed directories below, because non-interactive SSH sessions often lack user directories in `PATH` (a typical Linux server gives `PATH=/usr/local/bin:/usr/bin:/bin` to non-interactive SSH sessions, while agent CLIs usually live in `~/.local/bin`).

| Platform | Executables | Extra locations |
| --- | --- | --- |
| `cursor` | `cursor-agent`, `cursor` | macOS: `/Applications/Cursor.app`, `~/Applications/Cursor.app` |
| `codex` | `codex` | |
| `claude-code` | `claude` | |
| `devin` | `devin` | |
| `agy` | `agy` | |
| `grok` | `grok` | `$GROK_HOME/bin` or `~/.grok/bin` |

Fixed directories searched on every platform: `~/.local/bin`, `~/bin`, `/usr/local/bin`, `/opt/homebrew/bin`.

Do not use the bare name `agent` for Cursor: grok installs its own `agent` executable in `~/.grok/bin` (verified with grok 1.0.97), so `agent` is ambiguous.

The source side does not apply agent detection: install records on the source are authoritative for what gets exported.

## 4. Source-of-truth model

For skills and MCP servers, synchronization is based on the source host's `aitools` install records, not on filesystem discovery alone.

The payload is the source host's current managed state:

- skills: the installed skill directory and recorded external files;
- MCP servers: the installed payload, binary, and current normalized config entry;
- rules: existing global rules artifacts, because rules are user-authored host configuration rather than repository-installed packages.

Unmanaged skills and MCP servers are never exported.

Rules are the deliberate exception to the "managed only" selection rule on the source: they have no repository install operation, so their presence on the source host is what selects them. On the target, ownership works as for the other kinds (section 3).

## 5. Peer architecture

Implement a versioned peer protocol rather than reimplementing remote mutation through ad hoc shell commands.

Add internal, undocumented peer subcommands:

```text
aitools sync-peer hello
aitools sync-peer export ...
aitools sync-peer plan ...
aitools sync-peer apply ...
```

These are implementation details, not stable user-facing commands.

### Trust model

Synchronizing in either direction means fully trusting the peer. An MCP server entry is a command that the agent will run, so a bundle from a compromised host can execute code on the target. `--inbound` makes the remote host the source. The README must state this plainly. The path checks in section 11 limit where files can be written; they do not make an untrusted peer safe.

### `hello`

Returns JSON on stdout:

```json
{
  "version": "0.3.0",
  "os": "linux",
  "arch": "amd64",
  "user": "dev",
  "uid": 1000,
  "agents": ["agy", "codex", "claude-code", "devin"]
}
```

### Version compatibility

The compatibility contract is the `aitools` semantic version:

- equal major and minor versions: compatible, patch differences are ignored;
- any major or minor difference: incompatible, because a newer minor version may add peer commands or manifest fields the older side does not know.

On incompatibility:

| Situation | Without `--auto-update` | With `--auto-update` |
| --- | --- | --- |
| Remote older than local | stop: "peer is aitools X, local is Y; rerun with --auto-update or run `aitools self-update Y` on the peer" | run `aitools self-update <local version>` remotely, then `hello` again and recheck |
| Remote newer than local | stop: "run `aitools self-update` locally" | same: never downgrade the remote |

Further rules:

- An old peer that does not know `sync-peer` prints `unknown command`. Detect that case and report it as "peer is aitools X without sync support", with the same remediation as "remote older".
- A local dev build (`versionString()` returns `dev` or `dev (<rev>)`, [main.go:20](../main.go#L20)) skips the version check with a warning. `--auto-update` with a dev build is an error, since there is no release to install.
- `--dry-run` never updates the peer. It reports that an update would be required and stops.
- Each `sync-peer` invocation also checks the version of the bundle it receives (manifest `createdBy.version`) with the same rule, so a mismatch is caught even if `hello` was bypassed.

### `self-update`

New user-facing command: `aitools self-update [VERSION]`.

- Downloads `aitools-<os>-<arch>` for the running OS and architecture from the latest release, or from `v<VERSION>` when given, plus `checksums.txt`, and verifies the SHA-256.
- Replaces the installed copy in place: the regular file at `~/bin/aitools` or `~/.local/bin/aitools` that `setup` manages. Write to a temporary file in the same directory and rename it over the old one.
- If the installed copy is a symlink into a source checkout, refuse and tell the user to rebuild from source.
- Without `VERSION`, refuse to downgrade. With an explicit `VERSION`, install exactly that version.
- Reuse the download and checksum logic for `--bootstrap`'s fallback and keep `install.sh` behaviour consistent with it.
- A positional `VERSION` is used because `--version` already means "show tool versions" for `installed`.

### `export`

Produces a compressed tar archive on stdout. Diagnostics go only to stderr, so stdout remains a clean binary stream.

The archive contains a versioned `manifest.json` first, followed by payload files. The manifest describes logical items and file hashes, never absolute source-home paths. `export` receives the target's OS, architecture, and detected agents (from `hello`) as arguments so it can mark incompatible items and skip absent platforms early.

### `plan` and `apply`

Both read the bundle from stdin and verify it. `plan` computes the target-side plan and preflight checks, then prints the plan as JSON (no secrets, section 12) plus a plan digest. `apply` recomputes the plan, refuses to run if its digest differs from the `--expect-plan` digest it was given, and then applies it.

### Directional flow

Outbound:

1. Local `aitools` runs `hello` on the remote, checks the version, and bootstraps or updates the peer when allowed.
2. Local side exports managed state into a bundle (in memory or a private temporary file).
3. The bundle streams through SSH to remote `aitools sync-peer plan`. The local side renders the plan.
4. In dry-run mode, stop here.
5. If the plan has removals, confirm locally (section 3.1).
6. The bundle streams again to remote `aitools sync-peer apply --expect-plan <digest>`. The remote peer applies it as the SSH user.

Sending the bundle twice avoids leaving a secrets-bearing temporary file on the remote host. Bundles are small; this is acceptable. If they grow, revisit with a remote private temporary directory.

Inbound:

1. Local `aitools` runs `hello` on the remote and checks the version.
2. Remote peer exports managed state through SSH. The local side stores it in a private temporary file.
3. Local apply logic computes the plan, renders it, stops on dry run, confirms removals, and applies.

Temporary bundles may contain secrets. Create them with mode `0600`, inside a `0700` directory created with `os.MkdirTemp`, and remove them reliably (including on error paths).

Each phase opens a new SSH connection (hello, optional bootstrap or update, plan, apply). With password or 2FA authentication that means several prompts. Document that a `ControlMaster`/`ControlPersist` entry in `~/.ssh/config` avoids this.

## 6. SSH transport, peer discovery, and bootstrap

Use the system `ssh` binary. Do not use shell interpolation locally; pass endpoint and options as separate exec arguments.

Remote command strings are executed by the remote user's login shell, which may be fish, csh, or another non-POSIX shell. Always send a single argument of the form `sh -c '<script>'`, with the script and every value inside it quoted for POSIX `sh` by one helper function, so there is exactly one quoting target. Unit-test the quoting helper with spaces, quotes, `$`, backticks, and newlines.

Peer discovery checks, in order:

1. `command -v aitools`;
2. `$HOME/.local/bin/aitools`;
3. `$HOME/bin/aitools`.

This is required: on typical Linux servers, the non-interactive SSH `PATH` does not include `~/.local/bin`.

### Bootstrap behavior

`--bootstrap` installs the peer only when it is missing. It never touches an existing peer; updating an existing peer is `--auto-update`'s job.

Bootstrap runs the remote installer script over HTTPS:

- `install.sh` gains Linux support first (section 14);
- pass the local version through `AITOOLS_VERSION` when it is a release version; for dev builds install the latest release and rely on the dev-build warning (section 5);
- prepend `$HOME/.local/bin` and `$HOME/bin` to `PATH` while running the installer, so `aitools setup` finds a user directory on `PATH` in a non-interactive SSH session (`cmdSetup` refuses when neither is on `PATH`, and creates the directory when it is missing);
- run `hello` again after installation and apply the version check.

Bootstrap requires HTTPS access and `curl` on the peer.

A dry run never bootstraps. If the peer is missing, dry-run output states that bootstrap would be required and stops.

## 7. Bundle format

Use `archive/tar` and `compress/gzip` from the standard library.

The manifest includes:

```json
{
  "bundle": 1,
  "createdBy": {
    "version": "0.3.0",
    "os": "darwin",
    "arch": "arm64"
  },
  "target": {
    "os": "linux",
    "arch": "amd64",
    "agents": ["agy", "codex", "claude-code", "devin"]
  },
  "items": []
}
```

`bundle` is the format version of the archive layout itself; compatibility between peers is decided by `createdBy.version` (section 5).

Each item has:

- kind: `skill`, `mcp`, or `rule`;
- name, or the stable rules artifact ID;
- platform;
- scope (always `global` in v1);
- original source URL for skill and MCP install records;
- file entries with archive path, logical destination (section 11), SHA-256 digest, and mode;
- MCP normalized settings when applicable;
- rules artifact type (`file` or `tree`) when applicable.

Security and integrity requirements:

- reject archive paths containing `..` or absolute paths;
- verify SHA-256 before applying;
- archive regular files only;
- preserve executable bits;
- do not preserve symlinks as symlinks;
- do not emit source-home absolute paths into the manifest;
- use logical destinations so the target recomputes paths under its own home directory and platform directories;
- validate every recomputed destination on the target (section 11).

For skill and MCP payload directories, a symlink is a preflight error rather than being followed silently. Rules are different: source rules symlinks are dereferenced and their contents transferred as regular files.

## 8. Platform additions

Extend `platformOrder`, `platformPaths`, `mcpConfigPath`, `allowedRoots`, `protectedPaths`, help output, validation, and tests.

Current implementation points are [paths.go](../paths.go), [mcp.go:39-65](../mcp.go#L39), and [skills.go:104-177](../skills.go#L104).

### Platform path table

| Platform | Global skills | Global MCP config | Local skills | Local MCP config |
| --- | --- | --- | --- | --- |
| `cursor` | `~/.cursor/skills` | `~/.cursor/mcp.json` | `.cursor/skills` | `.cursor/mcp.json` |
| `codex` | `$CODEX_HOME/skills` or `~/.codex/skills` | `$CODEX_HOME/config.toml` or `~/.codex/config.toml` | `.agents/skills` | `.codex/config.toml` |
| `claude-code` | `~/.claude/skills` | `~/.claude.json` | `.claude/skills` | `.mcp.json` |
| `devin` | `~/.config/devin/skills` | `~/.config/devin/mcp_config.json` | `.devin/skills` | `.devin/mcp_config.json` |
| `agy` | `~/.gemini/config/skills` | `~/.gemini/config/mcp_config.json` | `.agents/skills` | `.agents/mcp_config.json` |
| `grok` | `$GROK_HOME/skills` or `~/.grok/skills` | `$GROK_HOME/config.toml` or `~/.grok/config.toml` | `.grok/skills` | `.grok/config.toml` |

Verification status:

- `agy`: verified against the Antigravity docs and on a Linux install of agy 1.5.25. agy has no config-home override: it builds every path as `$HOME/.gemini/...` from Go's `os.UserHomeDir()`. Tested on Linux against a throwaway config placed in nine candidate layouts:
  - setting `HOME` changes where agy reads `mcp_config.json`;
  - none of the variables found in its binary changes it: `GEMINI_HOME`, `XDG_CONFIG_HOME`, `GOOGLE_HOME`, `CASCADE_GLOBAL_CONFIG_OVERRIDE`;
  - neither do the guessed names `ANTIGRAVITY_HOME`, `AGY_HOME`, `ANTIGRAVITY_CONFIG_DIR`;
  - the only `ANTIGRAVITY_*_DIR` variables in the binary are data folders for plugin sidecars;
  - no CLI flag sets the config directory (`agy install --dir` only configures `PATH`).

  So `aitools` needs no override variable for agy.

  Online sources agree: a Stack Overflow answer and open feature request [google-antigravity/antigravity-cli#155](https://github.com/google-antigravity/antigravity-cli/issues/155) (asking for `AGY_HOME` or `ANTIGRAVITY_CLI_HOME`) confirm there is no override yet. If one is added, support it the way `codexHome()` and `grokHome()` handle theirs.

  Out of scope for v1: a repository-root `.gemini/config.json` can set `"personal_customization_dir"`, which changes where agy looks for personal skills and rules inside that repository. It only matters for local scope.
- `grok`: verified against the Grok Build docs and grok 1.0.97 ( `~/.grok/config.toml`, `~/.grok/skills`).
- `codex`: codex-cli 0.172.0 scans both `$CODEX_HOME/skills` and `~/.agents/skills` for user skills (both roots appear in its skill-source list), and its bundled skill installer writes to `$CODEX_HOME/skills`. The current OpenAI docs document only `~/.agents/skills` for user skills and don't mention `$CODEX_HOME/skills`, but they don't call it deprecated either. v1 keeps `$CODEX_HOME/skills`: it still works, codex's own installer uses it, and only codex reads it. `~/.agents/skills` is also read by agy and grok, so installing a codex skill there would make it appear in those agents too. Revisit if codex drops `$CODEX_HOME/skills`.

Implement `grokHome()` in the same style as `codexHome()`, respecting `$GROK_HOME`. Add `$GROK_HOME` to the skill variables alongside `$CODEX_HOME`.

### MCP config formats

- `agy` uses JSON with top-level `mcpServers`. Stdio entries use `command`, `args`, `env`, `cwd`; remote entries use `serverUrl` (agy also accepts `url`) and `headers`. Preserve unknown fields.
- `grok` uses TOML with `[mcp_servers.<name>]` (`command`, `args`, `env`, `cwd`, `url`, `headers`, `enabled`, timeouts), broadly matching the existing codex writer.
- Preserve unrelated configuration and unrelated server entries.

### JSON config robustness (needed for agy, useful for all)

agy can leave `~/.gemini/config/mcp_config.json` as a 0-byte file (observed on a fresh install). agy also accepts `//` and `/* */` comments and trailing commas in it.

- `loadJSONObject` ([state.go:184](../state.go#L184)) must treat an empty or whitespace-only file as `{}`.
- Parse JSON with comments and trailing commas by stripping them before `encoding/json` (a small, string-aware stripper; unit-tested).
- Writing would lose those comments. If the file contained comments, refuse to modify it (preflight error naming the file) unless `--force` is given. With `--force`, rewrite it as plain JSON; the previous version is saved to the aitools trash first (section 15).

### TOML parsing

Section 12 needs to read a whole `[mcp_servers.<name>]` table back from codex and grok configs: arrays, nested tables, inline tables, escapes. The current code can only write TOML and regex-match a few keys ([mcp.go:305-430](../mcp.go#L305)).

Use an embedded, statically linked TOML library: `github.com/BurntSushi/toml` (MIT, no transitive dependencies). The binary stays a single static executable. Update the README claim from "no dependencies" to "one static binary, nothing to install alongside it".

- Reading: decode the file with the library and extract the server table.
- Writing: keep the existing text-level section replacement (`removeTomlServer` plus `settingsToToml`) so comments and formatting elsewhere in the user's file survive. Encode values with the library's encoder where the hand-written `tomlValue` is insufficient.
- Replace the regex readers (`tomlCommand`, `tomlEnv`) with the decoder.

### Shared skill directories

Codex and agy share `.agents/skills` in local scope. In addition, codex, agy, and grok all read user-global skills from `~/.agents/skills` (codex's binary, agy's changelog in the binary, Grok's skills docs), and other tools install skills there too. v1 does not install into `~/.agents/skills`, but the removal rule below must cover any directory shared by more than one platform.

A file or skill directory in a shared directory may be removed only when:

- no install record of another platform sharing that directory still needs it, or
- every other platform still needing it has no agent installed (section 3.2 detection). In that case also drop those platforms' stale records for the skill, and say so in the output.

Extend `stillNeeded` ([state.go:120](../state.go#L120)) with this agent-presence exception. Add tests for codex/agy local installs sharing `.agents/skills`.

## 9. Rules artifact map

Rules synchronization uses logical artifacts, not one hard-coded filename.

| Platform | File artifacts exported when present | Tree artifacts exported when present |
| --- | --- | --- |
| `agy` | `~/.gemini/AGENTS.md`, `~/.gemini/GEMINI.md`, `~/.gemini/config/AGENTS.md`, `~/.gemini/config/GEMINI.md` | `~/.gemini/config/rules/` |
| `codex` | `$CODEX_HOME/AGENTS.md` or `~/.codex/AGENTS.md` | |
| `claude-code` | `~/.claude/CLAUDE.md`, `~/.claude/AGENTS.md` | `~/.claude/rules/` |
| `devin` | `~/.config/devin/AGENTS.md` | |
| `cursor` | | `~/.cursor/rules/` |
| `grok` | `AGENTS.md`, `Agents.md`, `AGENT.md`, `CLAUDE.md`, `Claude.md`, `CLAUDE.local.md`, all directly in `$GROK_HOME` (default `~/.grok`) | `$GROK_HOME/rules/` (top-level `*.md` only) |

Rationale and status:

- agy: the Antigravity docs list `~/.gemini/AGENTS.md`, `~/.gemini/GEMINI.md`, and `~/.gemini/config/rules/*.md`; the agy binary's changelog also names the `~/.gemini/config/` counterparts of the two files.
- Claude: native user memory is `CLAUDE.md`; `AGENTS.md` keeps setups that share one AGENTS.md across agents working; `~/.claude/rules/` holds user-level rule files.
- Cursor: file-based global rules live under `~/.cursor/rules`. Formats differ across versions, so the tree is synchronized as is. Cursor cloud User Rules are out of scope.
- grok: verified with grok 1.0.97, using `grok inspect --json` against a throwaway `GROK_HOME`.
  - In `$GROK_HOME` it loads `Agents.md`, `Claude.md`, `CLAUDE.md`, `CLAUDE.local.md`, `AGENT.md`, and `AGENTS.md`, all with scope `global`. It does not load `GROK.md`.
  - It loads `*.md` directly inside `$GROK_HOME/rules/` and ignores subdirectories. The sync still copies the whole rules folder as is; grok just won't read the nested files.
  - With Claude compatibility on, which is the default, grok also loads `~/.claude`'s named files and `~/.claude/rules/`. With Cursor compatibility on, it also loads `~/.cursor/rules/`. So syncing `claude-code` or `cursor` rules also affects grok on the target. That needs no special handling, but document it.
- A common setup links several agents' rules files (for example `~/.claude/AGENTS.md` and `~/.codex/AGENTS.md`) to one shared file. With the symlink rule below, a sync skips them, which is the intended outcome.

Rules behavior:

- Export only artifacts that exist on the source.
- Do not create alternative aliases that were absent on the source.
- Dereference source symlinks and copy the content as regular files.
- Broken source symlinks are skipped with a warning.
- If the destination path is a symlink, skip it completely, in every mode and even with `--force`.
- If a file artifact's destination exists with a different type (for example a directory), treat it as a conflict.
- Artifact names are case-sensitive. On a case-insensitive target filesystem (the macOS default), two source artifacts that differ only by case (for example grok's `AGENTS.md` and `Agents.md` coming from Linux) resolve to one path. Identical content is deduplicated; different content is a preflight conflict. Detect case-insensitivity on the target by probing, not by OS name.
- Trees are tracked per file (section 10). Each file in a tree follows the same rules as a file artifact: foreign files are not replaced without `--force`, foreign target-only files are never removed, and recorded target-only files are removed in `--overwrite` mode after confirmation.
- A symlink at a tree root causes the whole tree artifact to be skipped. A symlink at a payload file's path causes that file to be skipped.

## 10. Ownership and state

Skill and MCP ownership reuses `installs.json` entries ([state.go](../state.go)).

When sync installs or replaces a skill or MCP server on the target, it writes an install record equivalent to a normal installation:

- same tool name, platform, scope, and source;
- target-local `SkillDir`, `ExternalFiles`, `ConfigPath`, `BinaryPath`, and `ServerDir`;
- never source-host absolute paths.

Rules get their own state file, because older `aitools` versions rewrite `installs.json` and drop unknown fields:

```text
~/.local/state/aitools/rules.json
```

```json
{
  "version": 1,
  "rules": [
    {
      "platform": "claude-code",
      "artifact": "claude-code/AGENTS.md",
      "path": "/home/user/.claude/AGENTS.md",
      "sha256": "…",
      "sourceHost": "optional diagnostic value"
    },
    {
      "platform": "cursor",
      "artifact": "cursor/rules",
      "path": "/home/user/.cursor/rules/style.mdc",
      "sha256": "…"
    }
  ]
}
```

One entry per file, including every file of a tree artifact. A path without an entry is foreign. The recorded `sha256` lets `aitools` warn when a managed rules file was edited locally since the last sync, before replacing it (the edit is preserved in the trash).

`aitools installed` may show a small rules section; that is not essential for v1.

## 11. Skill payload mapping and destination validation

For each managed global skill install on the source:

1. Read the recorded `SkillDir`.
2. Export all regular files under it.
3. Export every recorded external file.
4. Translate each destination into a logical destination, trying roots from most to least specific:
   - under source `SkillDir`: skill-relative;
   - under source `PlatformHome`: platform-home-relative;
   - under source `$CODEX_HOME`: codex-home-relative;
   - under source `$GROK_HOME`: grok-home-relative;
   - under source home: home-relative;
   - anything else: unsupported, preflight error.
5. On the target, recompute concrete paths from the target's `SkillDir`, `PlatformHome`, `codexHome()`, `grokHome()`, and home directory.

`CODEX_HOME` and `GROK_HOME` are separate roots because they may be set to directories outside the home directory, and because a non-codex skill can write under `$CODEX_HOME`.

### Destination validation on the target (security)

Every recomputed destination must pass the same checks a normal install applies: `resolveAllowed` with `allowedRoots` and `protectedPaths` ([skills.go:104-177](../skills.go#L104)), computed for the target platform. A destination outside the allowed roots, or equal to a protected directory, is a preflight error. Home-relative destinations therefore cannot reach `~/.ssh/authorized_keys`, `~/.bashrc`, or any other file outside the agent directories. The same applies to MCP payload and binary destinations (computed by the target, never taken from the bundle) and to rules destinations (taken only from the fixed artifact map in section 9, never from the bundle).

### Missing and conflicting files

If a recorded external file is missing on the source, fail preflight: the managed installation is incomplete and cannot be replicated faithfully.

If two selected artifacts write the same target path:

- identical content may be deduplicated;
- different content is a preflight error.

Replacement removes stale files of the previous managed installation, using the target's old install record and the `stillNeeded` protection (including the shared-directory rule in section 8).

## 12. MCP payload and configuration synchronization

For each managed global MCP install:

1. Export the payload under `ServerDir` when present.
2. Export the binary when present, subject to section 13.
3. Read the current server entry from the source platform config (TOML via the embedded parser, JSON with the tolerant reader). This preserves user modifications made after installation.
4. Before putting settings in the bundle, reverse-map the source's `$BINARY` and `$SERVER_DIR` paths back to those placeholders wherever they occur in strings. Match both the resolved path and the unresolved form recorded in the install entry, since `resolveSettings` writes `resolve(commandPath)`.
5. On the target, compute the target binary path (`binaryDir()`) and server payload directory (`serverDir()`), then expand `$BINARY` and `$SERVER_DIR` again.
6. Merge only the managed server entry into the target config. Never overwrite unrelated config keys or unrelated MCP servers.

Other placeholders and literal values remain unchanged:

- literal secrets already present in the source config are copied literally;
- unresolved placeholders remain unresolved;
- target apply never prompts for secrets;
- terminal output, plan JSON, and errors never include config values or secrets.

Document that sync replicates secrets already stored in managed MCP configuration. SSH protects them in transit; temporary bundles stay private.

Note for users: grok also reads `~/.claude.json`, so an MCP server installed for both `claude-code` and `grok` appears twice in grok. This is grok behaviour, not a sync issue; mention it in the README platform notes.

## 13. MCP binaries and runtimes

### Normal installation (Milestone 1)

Repositories can ship runtime-specific binaries as files, with no manifest change. `aitools.json` stays unchanged, because `checkKeys` ([discover.go:279](../discover.go#L279)) makes released `aitools` versions reject any unknown key, so a new manifest key would break every existing install of a repo that adopts it.

Resolution in `parseMcpManifest` ([discover.go:392](../discover.go#L392)), for the running OS and architecture:

1. `bin/<name>-<os>-<arch>` (for example `bin/imagen-linux-amd64`) wins;
2. otherwise the legacy `bin/<name>`.

`$BINARY` validation accepts either form. Older `aitools` versions only see `bin/<name>`, so repos that want to support them keep shipping it. Document the convention in `ABOUT.md`.

### Sync (v1): same runtime only

- If the source and target OS and architecture are equal, the installed binary is authoritative and is copied directly.
- If they differ and the MCP server has a binary, fail during preflight with an error naming each such server and the target command to run instead: `aitools install <name> --platform <platform>` on the target host. Do not fetch binaries from the source repository during sync: install records do not pin a commit, so a repository that moved on would yield a binary that does not match the installed payload and settings.
- Do not infer compatibility from Mach-O or ELF magic.

Practical consequence: a macOS to Linux sync that selects an MCP server with a binary fails until that server is excluded with `--platform`/kind filters or the item is handled on the target. Revisit after v1 (for example by skipping such items with a warning, or by recording the source commit at install time).

## 14. Linux support prerequisite

Remote development servers are typically Linux, so Linux support is a required part of this milestone.

Implement `os_linux.go` with the same interface as [os_darwin.go](../os_darwin.go):

- same `stateRoot`, `dataRoot`, `setupDirs`, and `selfExe` semantics;
- hidden prompt using Linux termios ioctls (`TCGETS`/`TCSETS`, `uint32` flag fields; the Darwin struct and constants do not apply);
- the trash implementation from section 15 (shared code, not OS-specific).

Update:

- `Makefile`: add `linux-amd64` and `linux-arm64`; generate `checksums.txt` with `shasum -a 256` or `sha256sum`, whichever exists;
- `install.sh`: recognize Linux and use `sha256sum` when `shasum` is unavailable;
- README install and platform sections.

Verification includes a Linux cross-compile:

```sh
GOOS=linux GOARCH=amd64 go build ./...
```

## 15. One-level trash for all commands

Currently `trashPath` moves deleted paths to `~/.Trash` on macOS ([os_darwin.go:44](../os_darwin.go#L44)). On a headless Linux server, a system trash would grow forever. Replace it with an `aitools`-owned trash that keeps exactly one invocation's worth of deletions, so the last run can be undone by hand.

- Location: `$XDG_STATE_HOME/aitools/trash/` (default `~/.local/state/aitools/trash/`), on both macOS and Linux.
- The first time an invocation needs the trash, it empties the trash left by the previous invocation, then stores its own items. Invocations that delete nothing leave the previous trash intact.
- Each trashed item keeps a record in `trash/manifest.json`: original absolute path, item path inside the trash, kind (file or directory), timestamp, and the command line.
- Besides deleted paths, save the previous version of every file `aitools` rewrites: agent MCP configs, rules files, `installs.json`, `rules.json`. Then the trash can undo replacements as well as removals.
- Move with `os.Rename`. When it fails across filesystems, copy then delete. Delete permanently only when the copy fails, with the existing note on stderr.
- At the end of a run that used the trash, print one line: `previous versions saved in <path>`.
- Exception: `offerRepoRemoval` ([main.go:934](../main.go#L934)) removes a whole source checkout at the user's request. Keep using the OS trash for it (macOS `~/.Trash`, XDG Trash on Linux), so the next `aitools` run cannot destroy it.
- Update the README sentence about `~/.Trash`.

An `aitools undo` command is out of scope for v1; the manifest makes it easy to add later.

## 16. Implementation sequence

### Milestone 1: foundation (one release)

1. Linux support and Linux release builds (section 14).
2. One-level trash (section 15).
3. `self-update` command (section 5).
4. Tolerant JSON reading and the embedded TOML parser (section 8).
5. Runtime-specific binary files for normal installation (section 13).
6. Update tests, README, ABOUT, and help output.
7. Publish a release with Linux assets. Bootstrap and `--auto-update` depend on it.

### Milestone 2: agy and grok

1. Add `agy` and `grok` paths, `grokHome()`, MCP writers, and agent-specific config handling.
2. Shared skill directory rule in `stillNeeded` (section 8).
3. Tests and documentation.

This milestone is independent of sync and can ship before or after Milestone 3.

### Milestone 3: sync core

Create focused files rather than growing `main.go`:

- `sync.go`: command orchestration, validation, confirmation;
- `sync_ssh.go`: endpoint parsing, SSH execution, remote `sh -c` quoting, peer discovery, bootstrap, auto-update;
- `sync_bundle.go`: manifest, tar creation and verification, hashes;
- `sync_export.go`: managed skill, MCP, and rules export;
- `sync_apply.go`: target planning, plan digest, ownership checks, destination validation, mutation;
- `sync_rules.go`: artifact map and `rules.json`;
- `agents.go`: agent detection (section 3.2).

Order:

1. endpoint and option validation;
2. bundle format and hash verification;
3. agent detection;
4. rules export and apply;
5. skill export and apply, with destination validation;
6. MCP export and apply;
7. overwrite pruning and confirmation;
8. foreign and symlink conflict handling.

### Milestone 4: peer transport

1. Hidden peer commands.
2. `hello` and version compatibility.
3. Outbound plan and apply.
4. Inbound export and import.
5. `--bootstrap` and `--auto-update`.
6. Clear SSH failure messages: missing peer, old peer without sync support, version mismatch, unreachable host, permission failure.

### Milestone 5: documentation and release

Update:

- `README.md` with examples, mode semantics, the trust model, secrets replication, the ControlMaster tip, and platform notes;
- `ABOUT.md` with the runtime-specific binary convention;
- CLI help;
- `VERSION` for the next release;
- `Makefile` release assets.

Personal wrapper scripts (for example one that copies a central instructions file and then runs a fixed `aitools sync` command) stay outside this repository.

## 17. Test plan

The existing test suite is concentrated in [aitools_test.go](../aitools_test.go). Add separate `sync_test.go`, `sync_bundle_test.go`, `agents_test.go`, `trash_test.go`, and platform tests rather than growing that file.

Use temporary `HOME`, `XDG_STATE_HOME`, `XDG_DATA_HOME`, `CODEX_HOME`, `GROK_HOME`, and `PATH` values. Do not use real SSH in unit tests: abstract SSH execution behind a small interface or put a fake `ssh` executable in `PATH`.

### CLI validation

- rejects missing direction or mode;
- rejects both directions or multiple modes;
- rejects short forms for direction and mode flags;
- parses `host`, `user@host`, `host:port`, `user@host:port`, `[::1]`, `user@[::1]:2222`;
- `git@host:2222` is an endpoint, not a repository;
- rejects invalid port, host starting with `-`, and extra positional arguments;
- kind filters combine correctly; no kind flags means all three kinds;
- no `--platform` means every platform.

### Selection and agents

- exports only managed skills and MCP servers;
- does not export unmanaged foreign directories;
- platform filtering applies to skills, MCP servers, and rules;
- local-scope records are not exported;
- a platform whose agent is absent on the target is skipped in every mode, including no pruning;
- agent detection finds executables in `~/.local/bin` when `PATH` lacks it;
- Cursor is not detected through grok's `agent` executable.

### Mode matrix

For each kind:

- overwrite installs missing artifacts;
- overwrite replaces differing managed artifacts;
- overwrite removes target-only managed artifacts in scope, after confirmation;
- overwrite with removals and no terminal stops without `--yes`, and proceeds with it;
- `--force` alone does not skip the confirmation;
- merge installs and replaces but does not prune;
- update replaces artifacts that have a target record, and ignores foreign files without a record;
- all modes leave unselected platforms and kinds untouched.

### Ownership, rules, and symlinks

- foreign skill directory blocks replacement without `--force`;
- `--force` replaces foreign conflicting resources;
- foreign target-only resources survive overwrite, with and without `--force`;
- pre-existing rules files are foreign: they block without `--force` and become managed after a forced replacement;
- tree rules are tracked per file; foreign files inside a managed tree survive overwrite;
- destination rules symlink is skipped even with `--force`;
- source rules symlink is dereferenced;
- broken source rules symlink is skipped with a warning;
- rules artifacts differing only by case collide on a case-insensitive target: identical content deduplicates, different content fails preflight;
- symlink inside a skill payload fails preflight.

### Destination security

- a bundle item whose home-relative destination is `~/.ssh/authorized_keys` or `~/.bashrc` fails preflight;
- a destination equal to a protected directory fails preflight;
- `$CODEX_HOME` and `$GROK_HOME` outside the home directory map correctly.

### MCP behavior

- unrelated config entries survive;
- unrelated MCP servers survive;
- `$BINARY` and `$SERVER_DIR` are rewritten to target paths;
- literal secret values are copied but never printed, including in plan JSON;
- unresolved placeholders are preserved;
- TOML round trip works for codex and grok, including arrays, nested and inline tables, and comments elsewhere in the file;
- JSON round trip works for cursor, claude-code, devin, and agy;
- an empty `mcp_config.json` is treated as `{}`;
- a JSON config with comments is read, and is not rewritten without `--force`.

### Runtime binaries

- normal install picks `bin/<name>-<os>-<arch>` over `bin/<name>`;
- a manifest is unchanged by the convention (older parsers still accept it);
- same-runtime sync copies the installed binary without repository access;
- different-runtime sync of an MCP server with a binary fails preflight with the remediation command.

### Bundle security

- rejects path traversal entries;
- rejects symlinks in archive payloads;
- detects SHA-256 corruption;
- preserves executable bits;
- temporary bundle and directory permissions are restrictive;
- temporary bundles are removed on error paths.

### Peer behavior

- missing peer without `--bootstrap` is a clear error;
- missing peer with `--bootstrap` invokes bootstrap once;
- existing peer is not reinstalled by `--bootstrap`;
- patch-version difference is accepted;
- minor or major difference stops without `--auto-update`;
- older remote with `--auto-update` runs remote `self-update <local version>` and rechecks;
- newer remote never triggers a remote downgrade;
- old peer printing `unknown command` gets the "no sync support" message;
- dev build skips the check with a warning and rejects `--auto-update`;
- `apply` refuses when the plan digest differs from the confirmed plan;
- dry run does not bootstrap, update, or mutate either side;
- remote stderr is surfaced when peer commands fail;
- remote command quoting survives spaces, quotes, `$`, backticks, and newlines;
- running as root prints `connected as root`.

### self-update

- downloads the asset for the running OS and architecture and verifies the checksum;
- refuses a downgrade without an explicit version;
- refuses when the installed copy is a symlink into a checkout;
- replacement is atomic (temporary file and rename).

### Trash

- the first trashing operation of a run empties the previous trash;
- a run that deletes nothing keeps the previous trash;
- rewritten config files are saved before being replaced;
- the manifest records original paths;
- cross-filesystem moves fall back to copy and delete;
- `offerRepoRemoval` still uses the OS trash.

### Platform paths

- agy global and local paths match the documented locations;
- grok respects `GROK_HOME`;
- codex still respects `CODEX_HOME`;
- shared `.agents/skills` removal follows the shared-directory rule;
- Linux cross-compile succeeds.

## 18. Acceptance test on a Linux server

After implementation, release, and installation, first run a dry run:

```sh
aitools sync dev@devbox.example.com --outbound --merge --dry-run --bootstrap \
  --platform agy --platform codex --platform claude-code \
  --platform devin --platform cursor --platform grok \
  --sync-skills --sync-mcp --sync-rules
```

Expected: platforms whose agent is not installed on the server are reported as skipped, and rules files that are symlinks on the server are reported as skipped.

Then run the desired mode, for example `--overwrite --yes`, after inspecting the dry run.

Verify on the server:

- synchronized files are owned by the SSH user, not `root`;
- `~/.local/bin/aitools` exists and runs as the SSH user;
- managed skills appear under the expected per-agent directories;
- skills installed by other tools (unrecorded directories in `~/.gemini/config/skills`, `~/.agents/skills`, and so on) were not removed;
- pre-existing destination rules symlinks were skipped rather than replaced;
- MCP config entries were merged without deleting unrelated entries, and an empty agy `mcp_config.json` is now valid JSON;
- MCP servers with macOS binaries produced a preflight error rather than a broken installation;
- `~/.local/state/aitools/trash/` holds the previous versions of every rewritten file.

## 19. Important implementation constraints

- Keep the binary a single static executable. Statically linked Go libraries are acceptable when they save substantial work (currently only the TOML parser); terminal handling stays on stdlib syscalls.
- Never print secret values in logs, dry-run output, plan JSON, errors, or manifests shown to the user.
- Never use `sudo` in sync, bootstrap, or self-update paths.
- Never modify SSH configuration or agent configuration outside the selected scope.
- Never update an existing peer unless `--auto-update` is given, and never downgrade it.
- Never write a file outside the allowed roots of its platform, whatever the bundle says.
- Do not implement recursive copying of unmanaged agent directories; that is explicitly rejected.
- Do not make overwrite semantics global outside the selected platform and kind scope.
- Do not treat Cursor cloud User Rules as file state; they are outside this feature.

## 20. Resolved research points

- grok global rules filenames: resolved in section 9.
- codex and `~/.agents/skills`: codex 0.172 reads it alongside `$CODEX_HOME/skills`. v1 keeps `$CODEX_HOME/skills` (section 8).
- agy config-home override: none exists; agy always uses `$HOME/.gemini` (section 8).
