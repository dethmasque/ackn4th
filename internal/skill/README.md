# Skills

[← README](../../README.md)

A skill is a set of instructions an agent follows on top of its
[role](../../roles/README.md): a project's release steps, a framework's
conventions, how your team writes changelogs. A role says who an agent is
and what it may change. A skill is something it knows how to do.

Skills live in a **library**, `<config>/skills/`, one Markdown file each
(see [where files live](../config/README.md#where-files-live)). A skill
imported from a folder keeps the folder's other files (scripts,
references, assets) in `<config>/skills/<name>/`, beside its Markdown file.
A skill in the library does nothing until you attach it to a role or a
task.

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

## Attached to a task: for that task

```sh
ackn4th start-task --roles backend_dev,code_reviewer --skills owasp-audit "Audit the API"
ackn4th run-agent --role backend_dev --skills go-style,owasp-audit "Fix the flaky test"
```

Every agent in the task follows the skill, whatever its role, and no other
task does. For a task that already exists:

```sh
ackn4th skills attach owasp-audit --task "Audit the API"
ackn4th skills detach owasp-audit --task "Audit the API"
```

In the dashboard, the new-task form and the follow-up form (**`a`** on a
task that isn't running) have a Skills field. `⏎` on it lists your
library with the task's skills ticked: `space` attaches or detaches one,
and `⏎` keeps what's ticked.

- **It's written into the task**, under `skills` in its `task.json`, and
  `show-task` lists it.
- **It's linked, like a role's.** The skill's text is read from the
  library each time the task starts or resumes, so a change reaches it
  from its next resume or follow-up. A skill both the role and the task
  name is given once.
- **A running task keeps the skills it started with.** Attaching to or
  detaching from one is refused: stop it first, or wait for it to finish.
  A follow-up that changes the task's skills tells every agent so.
- **A missing skill doesn't stop a task.** If a task names a skill that
  isn't in your library, it's left out and the task's log says so.
  `ackn4th skills remove` doesn't detach a skill from tasks.

## The library

```sh
ackn4th skills                          # list them, and which roles use each
ackn4th skills release-notes            # show one

# import a file: a path or an https URL (GitHub file pages work as they are)
ackn4th skills import ./release-notes.md
ackn4th skills import https://github.com/acme/skills/blob/main/release-notes/SKILL.md
ackn4th skills import ./tidy.md --expect sha256:3f1a… --replace   # scripts: the fingerprint you reviewed

# import a folder, with its scripts, references and assets
ackn4th skills import ./skills/vuln-scan/
ackn4th skills import https://github.com/acme/skills/tree/main/skills/vuln-scan
ackn4th skills import https://example.com/vuln-scan.tar.gz
ackn4th skills import 'https://gitlab.com/acme/skills.git#skills/vuln-scan'

# write one: in your editor, from a template, or from flags
ackn4th skills add go-style
ackn4th skills add go-style --description "How we write Go" --prompt-file go.md

ackn4th skills edit go-style            # in your editor; checked when you close it
ackn4th skills remove go-style          # also detaches it from your roles
```

| Command | Flags |
| --- | --- |
| `skills [name]` | |
| `skills import <file\|folder\|url>…` | `--expect <fingerprint>`, `--replace` |
| `skills add <name>` | `--description`, `-p/--prompt` or `--prompt-file f` (`-` for stdin), `--edit`, `--force` |
| `skills edit <name>` | needs a terminal |
| `skills remove <name>` | `--yes` (needed without a terminal) |
| `skills attach <skill> <role>…` / `skills detach <skill> <role>…` | |
| `skills attach <skill> --task <task>` / `skills detach <skill> --task <task>` | |

`roles add --skills a,b` attaches skills to a new role, and the dashboard's
role editor (**`R`**, then **`a`** or **`e`**) has a Skills field.
`start-task --skills a,b` and `run-agent --skills a,b` attach skills to a
new task.

### Imports are copies

An imported skill is **your copy**. ackn4th never fetches it again, so a
skill imported from a URL doesn't change when its source does, and you can
edit it freely. A comment at the top of the copy records where it came
from and when, its **fingerprint** (a SHA-256 of its name, description,
instructions and files) and, when the source has one, the **git commit**
(a clone's, or the one a GitHub tarball records). `ackn4th skills <name>`
shows both, and says when you've edited the copy since.

To take a newer version, import it again. What changes is shown first:
see [the review](#the-review).

Re-importing a skill replaces its files too. So does `skills add --force`
under the same name, which leaves a skill of one file.

### Importing a folder

An [Agent Skills](https://agentskills.io/specification#optional-directories)
skill can be a folder: its `SKILL.md`, plus `scripts/`, `references/`,
`assets/` or anything else its instructions point to. Import the folder
and they all come:

| Source | Example |
| --- | --- |
| a local folder | `./skills/vuln-scan/` |
| a GitHub folder page | `https://github.com/acme/skills/tree/main/skills/vuln-scan` |
| a GitHub repository whose root is a skill | `https://github.com/acme/vuln-scan` |
| an archive, local or https | `vuln-scan.tar.gz`, `.tgz`, `.tar`, `.zip` |
| a git repository over https | `https://gitlab.com/acme/skills.git`, `git+https://…` |

- **GitHub** pages are read from the repository's tarball, so no token or
  `gh` is needed, but private repositories can't be: clone one and import
  the folder.
- **Git** URLs are cloned shallow, default branch only, with no submodules,
  hooks or credential prompts. They need `git` installed.
- **Which skill.** The skill is the `SKILL.md` at the top of what you
  import, or in the one folder that holds it (an archive's top folder).
  When there are several, the import is refused and lists them: name one
  with `#<folder>`, as in `https://example.com/skills.tar.gz#skills/vuln-scan`.
  An archive URL whose name doesn't end in `.tar.gz`, `.zip`, … works
  with a `#<folder>` too.
- **Limits.** At most 256 files and 8 MiB besides the `SKILL.md`: scripts
  and references, not datasets. Symlinks, `.git` and `__MACOSX` are left
  out, and paths that would leave the folder refuse the whole import.
  Nothing is unpacked to disk until it has been checked: archives are read
  into memory, at most 256 MiB downloaded and 1 GiB unpacked (files left
  out included, so a "zip bomb" stops), within 3 minutes, local archives
  too. Files come in as `0600`, or `0700` for executables: no setuid bits.
- **Nothing runs on import.** ackn4th never runs anything from a skill;
  a git clone has hooks, submodules, Git LFS downloads and credential
  prompts off.

Importing just a `SKILL.md` that has files beside it says so, and gives
the command that imports its folder instead.

### What agents get

Each time a task starts or resumes, every agent whose skills brought files
gets a fresh copy of them in the task's directory
(`tasks/<id>/skills/N/<skill>/`), so a run keeps the files it started
with, just as it keeps the skills' text. The copy is **read-only** to the
agent's commands, which the sandbox lets read it, and it sits beside
their scratch directory rather than in it: one script can't change what
the next one runs, nor swap the folder for a link that `read_skill_file`
would follow. Credential files (`.env`, keys) are never imported. Under each skill, the agent's prompt names that folder and lists its
files, so paths the instructions give relative to the skill
(`scripts/scan.py`) can be found:

- **Reading** goes through the `read_skill_file` tool (`vuln-scan/references/cvss.md`;
  `vuln-scan` alone lists the files). The workspace's file tools don't
  reach outside the workspace, so they can't.
- **Running** a script goes through `run_command`, by its full path, in the
  same [OS sandbox](../sandbox/README.md) as every command: it writes only
  the workspace and scratch, and gets no network unless `commands.network`
  allows it. Agent CLIs (Codex, Cursor, Copilot) run them with their own
  shell, inside the sandbox the CLI runs in.

### The review

A skill is instructions your agents follow, and its scripts are code they
may run, so every import is shown before it comes in, and asks:

- **A new skill**: where it's from, its fingerprint in full, its
  description and instructions, and every file it brings, with its size;
  every text file is shown in full, and the ones agents may run are
  flagged (executable, in a `scripts/` or `bin/` folder at any depth, a
  script or build file by its name, or starting with `#!`). References are
  text agents follow too, and assets such as fonts are read by the tools
  they run. When the front matter's `name:` differs from the file's, it
  says so: that name decides which skill is replaced.
- **A skill that replaces yours**: the fingerprints (yours, and whether
  you've edited it since its import, so replacing drops your edits), then a
  diff of the description and instructions, then every file added, changed
  or removed, executable bits included. Every text file that's added or
  changed is shown in full, as a diff; the rest are counted as unchanged.
- **The same content again** changes nothing, and says so.

Nothing is cut: long lines wrap, and control characters (escape codes
that could move the cursor or rewrite what's on screen) and invisible
ones (bidi overrides, zero-width) show as `\x1b` or `<U+202E>`. Names with
them are refused, as are two files whose names differ only in case, and
credential files (`.env`, keys) are left out.

What's saved is exactly what was shown: the source is downloaded once,
and the import is refused if the saved copy would differ from it.

In scripts or CI, where nothing can be asked:

1. Run the import once and read the review. It ends with a fingerprint
   (`sha256:…`).
2. Run it again with `--expect <that fingerprint>` (the first 16 hex
   digits are enough). If the source has changed since you read it, the
   import fails instead of taking the new content.
3. If you already have a skill with the same name, add `--replace` too.
   The name comes from the skill's own `name:` line, not the file name.

### Before you import

A skill is instructions your agents will follow, and a folder's scripts
are code they may run, so read it first, as you would any script. Like a role, it can't widen what agents may reach: the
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
skills** section with each skill's name, description and instructions
(its role's skills, then the task's), then what its role may change. The skill's text is part of the agent's own
prompt, so teammates with other roles don't see it. A skill that brought
files says where the agent's copy is and lists them (the first 40), and
the team's tools include `read_skill_file` (see [what agents
get](#what-agents-get)).

## Code

```
internal/skill/skill.go     parsing, naming, the library (import, save, remove, files)
internal/fetch/fetch.go     reading an import from a path or URL (shared with roles)
internal/fetch/tree.go      reading a folder: local, archive, GitHub tarball, git clone; Digest
internal/gitcmd/gitcmd.go   git, hardened: the clone, Head (the commit), shared with tasks and GitHub
internal/cli/review.go      showing a review and asking: skill imports, cloned repositories' guidance
internal/cli/skills.go      the skills commands, attach and detach (roles and tasks), --skills
internal/task/run.go        Runner.readSkills: a role's and the task's skills, read at each start;
                            copySkillFiles: their files, for each agent, beside scratch
internal/tools/tools.go     read_skill_file
internal/agent/agent.go     SystemPrompt: the Your skills section, with each skill's files
```
