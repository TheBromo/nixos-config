---
name: create-language-skill
description: Create a reusable language coding skill from the current codebase. Use when asked to derive language conventions, patterns, examples, or validation guidance from a project and package them as a custom coding skill.
---

# Create a language skill

Study the current codebase and turn its conventions into a skill in the custom
skills repository. Follow [edit-custom-skills](../edit-custom-skills/SKILL.md) to
find that repository, edit the skill, and validate it. The two repositories can
be in different places.

## Discover the conventions

Use the language the user named. Otherwise, infer it from the current task and
the project's manifests. Ask if several languages are equally likely and would
lead to different skills.

Read the repository's instructions, manifests, and the configuration for its
formatter, linter, and type checker. Then read representative code and tests.
Follow a few real code paths through public interfaces, core logic, I/O, and
error handling. Look for patterns that appear across several maintained files
instead of copying the first example you find. In a small codebase, a single clear
example can be enough, but tell the user which rules rest on one.

Sort what you find by how strongly the project supports it:

- documented standards and enforced checks
- conventions repeated across the codebase
- one-time choices and leftovers from older code

When these disagree, prefer documented standards and maintained code. Ask only
when a contradiction would significantly change the skill.

## Write the skill

Check whether a skill for the language already exists. If it does, add your
findings to it, keep its established guidance, and tell the user that you updated
an existing skill.

Also check the upstream skills listed under `remotes` in
`modules/home-manager/skills/default.nix`. You cannot edit those, and a local skill
cannot reuse their names. If one covers the language, create a local skill with a
different name that contains only what the upstream skill lacks.

Write short rules for the decisions that matter, such as types, module
boundaries, errors, side effects, dependencies, and tests. Each rule should say
what to do and when. Keep general language advice separate from choices that
belong to one framework or project. Do not present local directory layouts,
business names, or incidental details as language conventions.

Keep `SKILL.md` focused on the rules and the validation steps. Add an example
only when the user asks for one or when it explains a pattern that is not
obvious. Store it in the skill's directory and say when to read it. Remove
secrets and project data without changing the behavior the example teaches.

Take validation commands from the project's real tooling, and verify each claim
about a check against its configuration. Use placeholders for paths, and say
which lockfiles, dependencies, or tools a command needs. Keep checks as strict as
they are in the project, but do not assume that other projects use the same
tools.

## Finish the change

Validate the skill and its examples with the shared editing workflow. Compare
each rule with the code you read, and remove duplicates and anything the code
does not support. Leave the source project's code and tooling unchanged.

Report where the skill lives, which conventions it captures, the checks you ran,
and any remaining limitations.
