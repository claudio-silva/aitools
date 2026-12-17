# Plan: project-level tools and a lock file

## Status

Not started. 0.3.0, which it was waiting for, is published. The requirements below come from the project owner; section 1 is settled, and the open questions in section 2 still need answers before implementation.

## 1. Installing to a project

Requirement: install tools to a project, the current directory or another one.

Settled, with nothing to implement: `--local` already does this for `install`, `update`, `uninstall`, and `installed`, with `-C` / `--directory` for another project. A separate `--project` option was considered and dropped, because it would only be a second name for `-C` (the same letter and meaning as in `git -C` and `make -C`).

## 2. A lock file for project tools

Requirement: the equivalent of the `skills-lock.json` of `npx skills`, and compatible with it, that also covers MCP servers. Global rules are not included. When a project has no `aitools-lock.json` but has a `skills-lock.json`, `aitools` uses the latter.

Notes on `skills-lock.json`, from `npx skills` 1.11.0 (`src/lock/local.ts` and its README):

- It is in the project root, with `version: 2` and `skills`, an object keyed by skill name.
- An entry has `source`, `sourceUrl`, `ref`, `commit`, `sourceType`, `skillPath`, and `computedHash`, and optionally `skillName` (when renamed), `via`, `installMode`, and others.
- `computedHash` is a SHA-256 of the files installed in `.agents/skills/<name>`. Its README documents how to reproduce it. `npx skills` leaves `metadata.json` files out of installs, and `aitools` leaves out dotfiles, so the hashes can differ for the same skill.
- `skills install` restores the recorded commits, `skills install --frozen-lockfile` also fails when files do not match, and `skills update` advances `commit`.
- Version 1 files exist, without `commit`.

What `aitools` already has for this: sources pinned to a commit (`owner/repo#<commit>`), and a fingerprint of each installed tool (`fingerprint.go`).

Open questions:

- When only `skills-lock.json` exists, does `aitools` also write to it, or only read it? Writing keeps both tools in step, but MCP servers have no place in it.
- When both files exist and disagree, is a warning needed?
- Which command restores the locked tools: `install` without tool names, or a new one?
- Secrets of MCP servers must never be written to the lock file. A restore has to take them from the environment or ask for them.
- Which platforms does a restore install to: those recorded, or the agents installed on the machine?

## Related: more agents

Support for the other agents that `npx skills` knows is wanted later. Many of them read each other's directories. `overlap.go` now maps which agents read each location, for skills and MCP servers, and `install`, `uninstall`, `update`, and `installed` use it. Supporting another agent means adding its own locations and the ones it reads to that map, after testing them with the real agent.
