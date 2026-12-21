# <Project name> — Agent Guide

Every agent MUST read this file first. Edit each section for your project and delete the hints.

## Purpose
<One or two sentences: what this project does and who uses it.>

## Guardrails
Replace each line with a rule that your project needs. Keep each rule short and testable.
- <Never commit secrets, tokens, or private keys.>
- <Stage files by name. Never stage a whole directory blindly.>
- <Never push to the main branch by hand. Use the review flow of the team.>
- <Name each path that agents must never edit.>
- <Name each command that agents must never run.>

## Commands
- Build: `<command>`
- Test: `<command>`
- Lint and type check: `<command>`

Run the test command after each change. Do not report "done" before a command has exited with code 0.

## When to stop and ask
Stop and ask the user ONLY when:
- a command fails and you cannot find the cause,
- a file path in the instruction does not exist,
- the instruction contradicts itself, or
- the next step is irreversible or outward-facing (deploy, publish, delete data) and the user did not ask for it.

Otherwise proceed. Do not ask for permission for a step that is reversible and inside the task.

## Structure
<Name the top-level directories and what each one owns. One line each.>
For a full map, add a `STRUCTURE.md` and link it here.

## Memory
Project memory is the index file `MEMORY.md` in the Claude project memory directory.
Each line has the form `- [Title](file.md) — hook`. Read the index at the start of a session.
Add a memory file when you learn a fact that a later session needs and cannot get from the code.
Do not store secrets, tokens, or personal data in memory.

## The /mono skill
For a change that touches more than one file, use `/mono <goal>`. It runs a gated pipeline:
scope, design, implement, test, land, and a follow-up closure loop. Each gate must pass before the next
phase starts. The skill file is `.claude/skills/mono/SKILL.md`. Change it to fit your project.
