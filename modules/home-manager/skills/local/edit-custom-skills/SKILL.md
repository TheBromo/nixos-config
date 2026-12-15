---
name: edit-custom-skills
description: Edit repository-owned custom coding skills, even while working in another project. Use when asked to add a pattern, rule, example, or reference to a custom skill such as Python, or to create a new custom coding skill.
---

# Edit custom skills

## Find the source

The source repository is usually at `$HOME/Development/nixos-config`. Confirm
that the checkout contains `modules/home-manager/skills/default.nix` and that
this file exports `flake.lib.agentSkills`. If you cannot find the repository, ask
for its location.

Each skill lives in `modules/home-manager/skills/local/<skill-name>/`. Edit it
there, even when your working directory belongs to another project. Use absolute
file paths, and run Git commands with `git -C <repository>`.

Do not edit installed copies in `~/.codex/skills`, `~/.claude/skills`, or the
OpenCode configuration. The next Home Manager activation overwrites them. Files
under `/nix/store` are build outputs and cannot be changed.

## Make the change

1. **Read before editing.** Check the source repository's instructions and Git
   status, then read the target skill and its supporting files. Preserve
   unrelated work in both the source repository and the active project. Find the
   skill by its directory name and frontmatter. Create a new skill only when the
   user asks for one.
2. **Write a reusable rule.** Say when the rule applies and what limits it has.
   Use the active project's code for context, but leave out its names, secrets,
   and incidental details. Fit the rule into the existing guidance and resolve
   any duplication or contradiction it creates.
3. **Add supporting files where they help.** Keep examples and references in the
   skill's directory, and use the filename the user requested. Link to them from
   `SKILL.md` with relative paths and say when to read them. Keep the rule in
   `SKILL.md` and the detailed demonstration in the example. Make runnable
   examples self-contained where practical, and list their dependencies.
4. **Set up the frontmatter of a new skill.** Create `<skill-name>/SKILL.md`. Its
   `name` must match the directory and use lowercase words separated by hyphens.
   Its `description` should briefly say when to use the skill. The package
   includes everything under `local/`, so no Nix changes are needed.

For example, suppose the user asks you to "add this pattern to the Python skill,
add example.py, and mention it in the skill." Update these files:

```text
modules/home-manager/skills/local/python/SKILL.md
modules/home-manager/skills/local/python/example.py
```

Then add a link under the relevant rule, such as
`See [example.py](example.py) when implementing <pattern>.`

## Validate and report

Check the frontmatter, relative links, and diff, and run `git diff --check` in
the source repository. Check changed examples with the matching language skill and
its tools. Run an example only when its side effects are acceptable.

To check the packaging, build the skills with the nixpkgs version pinned by the
flake. `agentSkills` is a function, so pass it a package set:

```bash
nix build --impure --no-link --print-out-paths --expr '
  let flake = builtins.getFlake "git+file://<repository>";
  in flake.lib.agentSkills flake.inputs.nixpkgs.legacyPackages.${builtins.currentSystem}'
```

Nix flakes ignore untracked files, so stage new skill files first. Stage only those
files and leave the rest of the index alone. Confirm that the output contains the
changed skill and its supporting files. You do not need a full Home Manager build.

Report the changed files, the checks you ran, and any checks you could not run.
Mention that installed copies update on the next Home Manager activation. Commit,
push, or activate only when the user asks.
