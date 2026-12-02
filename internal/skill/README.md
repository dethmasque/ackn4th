# Skills

[← README](../../README.md)

A skill is a set of instructions an agent follows on top of its
[role](../../roles/README.md): a project's release steps, a framework's
conventions, how your team writes changelogs. A role says who an agent is
and what it may change. A skill is something it knows how to do.

Skills live in a **library**, `<config>/skills/`, one Markdown file each
(see [where files live](../config/README.md#where-files-live)). A skill in
the library does nothing until you attach it to a role.

## Attached to a role: for good

```sh
ackn4th skills attach release-notes release_manager
```

Every agent playing that role follows the skill, in every task, until you
detach it:

```sh
ackn4th skills detach release-notes release_manager
```

- **It's written into the role.** The role file lists it under `skills:`
  (see [the role file format](../../roles/README.md#the-file-format)).
  Attaching to a built-in role saves your copy of it, which overrides the
  built-in. Detaching from that copy, when it leaves the copy the same as
  the built-in, removes the copy, so you're back to the built-in role.
- **It's linked, not copied.** The role names the skill, and the skill's
  text is read from the library each time a task starts or resumes. Edit a
  skill once, and every role using it gets the change from the next start
  or resume. A run that's already going keeps the version it started with.
- **A missing skill doesn't stop a task.** If a role names a skill that
  isn't in your library, tasks leave it out and say so in the task's log.
  `ackn4th roles` points it out too. Removing a skill with `ackn4th skills
  remove` detaches it from your roles first.

## The library

```sh
ackn4th skills                          # list them, and which roles use each
ackn4th skills release-notes            # show one

# import: from files or https URLs (GitHub file pages work as they are)
ackn4th skills import ./release-notes.md
ackn4th skills import https://github.com/acme/skills/blob/main/release-notes/SKILL.md
ackn4th skills import skills/*.md --force   # replace ones with the same names

# write one: in your editor, from a template, or from flags
ackn4th skills add go-style
ackn4th skills add go-style --description "How we write Go" --prompt-file go.md

ackn4th skills edit go-style            # in your editor; checked when you close it
ackn4th skills remove go-style          # also detaches it from your roles
```

| Command | Flags |
| --- | --- |
| `skills [name]` | |
| `skills import <file\|url>…` | `--force` |
| `skills add <name>` | `--description`, `-p/--prompt` or `--prompt-file f` (`-` for stdin), `--edit`, `--force` |
| `skills edit <name>` | needs a terminal |
| `skills remove <name>` | `--yes` (needed without a terminal) |
| `skills attach <skill> <role>…` / `skills detach <skill> <role>…` | |

`roles add --skills a,b` attaches skills to a new role, and the dashboard's
role editor (**`R`**, then **`a`** or **`e`**) has a Skills field.

### Imports are copies

An imported skill is **your copy**. ackn4th never fetches it again, so a
skill imported from a URL doesn't change when its source does, and you can
edit it freely. To take a newer version, import it again with `--force`,
which replaces your edits. A comment at the top of the copy records where
it came from and when.

Only the one file is imported. An Agent Skills folder can bundle scripts
or reference files beside its `SKILL.md`. Those aren't imported, and
instructions that point to them won't find them.

### Before you import

A skill is instructions your agents will follow, so read it first, as you
would a script. Like a role, it can't widen what agents may reach: the
role's writable paths, the [workspace jail and OS
sandbox](../sandbox/README.md) apply the same with or without it.

## The file format

Skill files have the shape of an [Agent Skills](https://agentskills.io)
`SKILL.md`, so existing skills import as they are:

```markdown
---
name: release-notes
description: Writes release notes from merged pull requests. Use it when preparing a release.
---
# Release notes

Group the changes by type: features, fixes, breaking changes first…
```

| Field | Required | What it is |
| --- | --- | --- |
| `name` | no | The skill's ID, used in `skills:` and the commands. kebab-case: lowercase letters and digits joined by single hyphens, at most 64 characters (`release-notes`). Without it, the skill is named for its file, or for its folder when the file is `SKILL.md` (`skills/release-notes/SKILL.md` is `release-notes`). |
| `description` | no | One or two lines on what the skill does and when to use it, at most 1024 characters. Shown in lists, and to the agent above the instructions. |
| *(the instructions)* | yes | Markdown: what the agent should do. |

The front matter is optional: a plain Markdown file is a skill. Other
fields (`license`, `allowed-tools`, `metadata`, …) are kept in your copy
but not used.

**Why kebab-case.** It's what the [Agent Skills spec](https://agentskills.io/specification) uses, so skills from
elsewhere import unchanged. Roles are snake_case (`release_manager`), so a
skill and a role can never be mixed up: `release-notes` is a skill,
`release_manager` is a role. A skill name written snake_case
(`release_notes`) is converted on import, and the saved copy says so.

**Keep skills short.** Every request an agent makes carries its skills.
They're cached, so a long one costs little after the first request, but it
still takes up the model's attention. A skill file can be at most 64 KiB,
and the Agent Skills guidance of under 500 lines is a good target.

## What agents see

An agent's system prompt has its role's instructions, then a **Your
skills** section with each skill's name, description and instructions,
then what its role may change. The skill's text is part of the agent's own
prompt, so teammates with other roles don't see it.

## Code

```
internal/skill/skill.go     parsing, naming, the library (import, save, remove)
internal/fetch/fetch.go     reading an import from a path or URL (shared with roles)
internal/cli/skills.go      the skills commands, attach and detach
internal/task/run.go        Runner.skillsFor: a role's skills, read at each start
internal/agent/agent.go     SystemPrompt: the Your skills section
```
