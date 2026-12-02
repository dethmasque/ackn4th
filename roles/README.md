# Roles

[← README](../README.md)

Each agent plays a role: instructions (its system prompt), the paths it may
change, and any [skills](../internal/skill/README.md) you've attached. 18 built-in roles live here as Markdown files with
YAML front matter, embedded in the binary:

`product_manager` · `tech_lead` · `software_architect` · `backend_dev` ·
`frontend_dev` · `fullstack_dev` · `mobile_dev` · `devops_engineer` · `sre` ·
`qa_engineer` · `security_engineer` · `data_engineer` · `ml_engineer` ·
`database_admin` · `ux_designer` · `tech_writer` · `code_reviewer` ·
`release_manager`

`ackn4th roles` lists every role, built-in and yours; `ackn4th roles
backend_dev` shows one.

**One agent, several roles.** Join roles with `+` (or list several for
`run-agent --role`) and one agent plays them all: it gets every role's
guidance and may write wherever any of them may. That works in teams too:

```sh
ackn4th run-agent --role backend_dev,qa_engineer "Add pagination, with tests"
ackn4th start-task --roles backend_dev+qa_engineer,code_reviewer "Add pagination"
```

## Your own roles

Add, edit and import roles from the command line or the dashboard. Yours
live in `<config>/roles/`, one file each (see
[where files live](../internal/config/README.md#where-files-live)). A role
of yours with a built-in role's name **overrides** it; removing yours brings
the built-in back.

### From the command line

```sh
# add: give it as flags…
ackn4th roles add game_designer --title "Game Designer" \
  --expertise "level design,balancing" --writable 'design/**,*.md' \
  --prompt "You design the game's mechanics and levels. …"
# …from another role…
ackn4th roles add strict_reviewer --from code_reviewer --edit
# …or write it in your editor, from a template
ackn4th roles add data_scientist

# edit: in your editor ($VISUAL or $EDITOR; else nano or vi, Notepad on Windows)
ackn4th roles edit game_designer
ackn4th roles edit code_reviewer         # saves your copy, which overrides the built-in

# import: from files or https URLs (GitHub file pages work as they are)
ackn4th roles import ./game_designer.md
ackn4th roles import https://github.com/acme/agent-roles/blob/main/game_designer.md
ackn4th roles import team-roles/*.md --force    # replace yours with the same names

# remove one of yours (an edited built-in goes back to the original)
ackn4th roles remove strict_reviewer
```

| Command | Flags |
| --- | --- |
| `roles add <name>` | `--title`, `--summary`, `--expertise a,b`, `--skills a,b` (from your [skill library](../internal/skill/README.md)), `--writable 'glob,glob'` (default: everything), `--read-only`, `-p/--prompt` or `--prompt-file f` (`-` for stdin), `--from <role>`, `--edit`, `--force` |
| `roles edit <name>` | needs a terminal; a role that isn't valid when you close the editor can be edited again, or nothing changes |
| `roles import <file\|url>…` | `--force` |
| `roles remove <name>` | `--yes` (needed without a terminal) |

In scripts, `roles add` with `--prompt` or `--prompt-file`, and `roles
import`, never open an editor or ask anything.

### In the dashboard

**`R`** opens the roles screen: every role, marked built-in, yours, or
yours overriding a built-in.

- **`a`** adds a role and **`e`** (or `⏎`) edits one, in an editor inside
  the dashboard: name, title, summary, expertise, skills, writable paths and the
  instructions. `tab` moves between fields, `ctrl+s` saves, `esc` cancels.
  Editing a built-in saves your copy.
- **`i`** imports a role from a path or https URL.
- **`d`** removes one of yours (press it twice).

Saved roles appear in the new-task form's role lists at once. With the
[voice](../internal/voice/README.md) on, each field is read as you reach
it.

### Before you import

An imported role is instructions your agents will follow, so read it
first, as you would a script. What it can't do is widen what agents may
reach: `writable` only narrows writes within the workspace, and the
[workspace jail and OS sandbox](../internal/sandbox/README.md) apply to
every role the same way.

## The file format

A role file is plain text, saved as `<name>.md`, in two parts:

1. **Front matter:** a block of YAML settings between two lines that are
   exactly `---`. It must be at the very top of the file.
2. **Instructions:** everything after the closing `---`, written in
   Markdown. This is what the agent is told to do: its system prompt for
   the role.

```markdown
---
name: game_designer
title: Game Designer
summary: "Designs the game's mechanics and levels."
expertise: [level design, balancing]
skills: [game-balance-sheets]
writable: ["design/**", "*.md"]
---
You are the team's game designer. You own the game's mechanics and level
design: write them down in design/, keep them consistent, and check that
what the developers build matches them.

You're done when every mechanic the task touches is described in design/
and the implementation follows it.
```

| Field | Required | What it is |
| --- | --- | --- |
| `name` | yes | The role's ID, used in `--roles` and `@role`. lower_snake_case: lowercase letters, digits and `_`, starting with a letter (`game_designer`, not `Game-Designer`). A kebab-case name such as `game-designer` (the style Claude Code subagent files use) is converted to `game_designer` when you import the file, and the saved copy says so. Not a command word: `add`, `edit`, `import`, `remove`, `show`, `help`. A name that matches a built-in role overrides it. |
| `title` | no | The display name, e.g. `Game Designer`. Defaults to the name. |
| `summary` | no | One line shown in `ackn4th roles` and the dashboard. |
| `expertise` | no | Short labels describing what the role is good at, shown in `ackn4th roles`. A YAML list: `[level design, balancing]`. For information only, not seen by agents. |
| `skills` | no | [Skills](../internal/skill/README.md) from your library that every agent in this role follows, in every task: kebab-case names, `[game-balance-sheets]`. `ackn4th skills attach` and `detach` change this list for you. |
| `writable` | no | The paths this role may create, change or delete, as gitignore-style globs relative to the workspace: `["**"]` for everything, `["design/**", "*.md"]` for some. Leave it out and the role is **read-only**: it can read and search, and its output is its messages. |
| *(the instructions)* | yes | What the agent should do, what it cares about, how it works with the rest of the team, and what "done" means for it. |

Other fields are ignored.

**`skills:` used to be labels.** Before skills existed, `skills:` held
what `expertise:` holds now. Entries that aren't skill names (`level
design`, `Go`) are still read as expertise, and `ackn4th roles` suggests
moving them. In a file with no `expertise:`, one such entry means the
whole list was written as labels, so one-word lowercase ones (`testing`)
are read as expertise too, not as skills missing from your library. A
list of only one-word labels, with no `expertise:`, looks like skill
names: `ackn4th roles` reports them as skills that aren't in your
library, so move them to `expertise:`. Saving a role from the dashboard or with `skills
attach` writes the labels under `expertise:` for you, but rewrites the
file, so comments in it are lost.

**YAML tips.** Put quotes around a value that contains `: `, or starts
with `[`, `{`, `*`, `#` or a backtick: `summary: "Fix: the flaky tests"`.
Quote globs: `writable: ["**/*.md"]`, since a value starting with `*` means
something else in YAML.

**Common mistakes**, and what ackn4th says about them:

| Mistake | Message |
| --- | --- |
| Nothing before the instructions, or the first line isn't `---` | `no front matter at the top` |
| The second `---` line is missing | `the front matter has no closing "---" line` |
| A `name` like `Game-Designer` or `game designer` (`game-designer` is converted for you) | `isn't lower_snake_case … try name: game_designer` |
| No `name:` at all | `the front matter has no name` |
| Nothing after the closing `---` | `no instructions after the front matter` |
| An unquoted `: ` inside a value | `the front matter isn't valid YAML: line N: …` (N is the line in the file) |

The quickest way to a valid file is to have ackn4th write one: `ackn4th
roles add <name>` opens a template in your editor, and `ackn4th roles add
<name> --from code_reviewer --edit` starts from a copy of another role. The
built-in roles in this directory are examples of the format too.

Every role is checked before it is saved, imported or edited:

- the name is lower_snake_case and isn't a command word (`add`, `edit`,
  `import`, `remove`, `show`, `help`);
- the instructions aren't empty;
- writable paths are relative to the workspace, without `..`;
- the file is under 256 KiB.

A role file you edit by hand that doesn't pass is skipped, with a warning
in `ackn4th roles` and on the roles screen, rather than stopping every
command.

## Code

```
roles/*.md                  the built-in roles, embedded by roles/embed.go
internal/role/role.go       parsing, loading (built-ins, then yours), combining roles
internal/role/store.go      your roles: save, import (Fetch), remove, validate
internal/cli/roles.go       the roles commands
internal/dash/roles.go      the dashboard's roles screen
```
