# Plan: project-level tools and a lock file

## Status

Implemented, and not released yet. The lock file's format and behavior are specified in [ABOUT.md](../ABOUT.md#the-project-lock-file), and its use is described in the [README](../README.md#the-lock-file). The requirements below come from the project owner. This document keeps the reasons for the decisions.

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

Decisions by the project owner:

- `aitools` only reads `skills-lock.json` and writes its own `aitools-lock.json`. MCP servers have no place in the former, and its hashes cannot always be reproduced from what `aitools` installs.
- When both files exist, `aitools-lock.json` wins, without a warning even if they disagree.
- `aitools install --local` without tool names restores the lock file. A separate command was not needed, because that form was an error before.
- A restore covers the recorded platforms whose agents are installed on the machine, and lists the ones it skips.
- Secrets are never written to the file. A restore takes them from the environment or asks for them.

Decisions made during the implementation:

- **Seeding:** the first change `aitools` makes to a project that has only a `skills-lock.json` copies its skills to `aitools-lock.json`. Otherwise, creating the new file would hide the skills that only the old one lists.
- **Own hash:** `hash` covers what the repository offers for the tool, not the installed files, so it is the same on every machine and for every platform. It lets a restore use the cached snapshot instead of downloading the pinned commit.
- **Unpinned source in the install record:** the pinned commit is only used to get the files. The record keeps the source of the lock file, so that `update` follows the branch.
- **Identical copies count as installed:** this covers projects that commit their skills, and those that were already restored with `npx skills`, which also copies files that `aitools.json` excludes.
- **Local clones are recorded as their remote,** only when the tool is committed and pushed, because another machine could not get it otherwise.

Not done: the equivalent of `npx skills install --frozen-lockfile`, and separate copies of an MCP server's program files for each project. Two projects that pin different versions of the same server therefore share the one restored last; `aitools` warns about it.

## Related: tools that left their repository

`update` used to ignore installed tools that had been renamed or removed in their repository. It now lists them and offers to uninstall them. It does not guess that a new tool is the old one renamed, because nothing in the repository says so.

## Related: more agents

Support for the other agents that `npx skills` knows is wanted later. Many of them read each other's directories. `overlap.go` now maps which agents read each location, for skills and MCP servers, and `install`, `uninstall`, `update`, and `installed` use it. Supporting another agent means adding its own locations and the ones it reads to that map, after testing them with the real agent.
