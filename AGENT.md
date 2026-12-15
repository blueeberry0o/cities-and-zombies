# AGENT.md — Agentic Development Loop Rules

*Working agreements for AI-assisted development of Cities and Zombies. This file governs HOW we build; DESIGN.md governs WHAT we build.*

## Roles

- **Overviewer (primary chat assistant)**: owns all shared files (DESIGN.md, STORIES.md, this file, git main). Writes task briefs, reviews work at story boundaries, enforces scope, resolves cross-boundary questions, updates docs in the same commit as the change they describe.
- **SIM agent**: implements `[SIM]`-tagged tasks (the `game` package: grid, waves, pathing, combat, targeting, economy, score). Works on branch `story/<n>-sim`.
- **CLIENT agent**: implements `[CLIENT]`-tagged tasks (terminal renderer, input, bench harness). Works on branch `story/<n>-client`.

## Spawning helpers — environment reality (checked 2026-12-15)

No autonomous agent CLIs (claude, codex, aider, etc.) are installed on this machine, and the overviewer cannot spawn independent AI sessions. Therefore the two-agent split is realized as **two chat sessions with the user as the human router**, or as **one agent wearing two hats sequentially**. Either way the ownership tags in STORIES.md are the contract: a task is only "done" by the role that owns it.

If agent CLIs are ever installed, this section is the seam: briefs become prompts, boards become status.

## Task lifecycle

1. **Brief**: overviewer writes a task brief (in STORIES.md task list or a briefs file): scope, acceptance criteria, expansion boundary, owner tag.
2. **Work**: owning agent implements on its branch. Small coherent commits — one logical change per commit. Commit messages: `<story>: <what>` (e.g. `story/2: wave scheduler + table-driven test`).
3. **Verify (mechanical definition of done)**:
   - [ ] All acceptance criteria of the task's story demonstrably met
   - [ ] `go vet ./...` clean
   - [ ] `gofmt` clean
   - [ ] `go test ./...` green
   - [ ] No file outside the task's ownership tags was modified (enforced by review)
   - [ ] Commits are small and coherent
4. **Merge**: overviewer reviews at story boundary, merges branch to main, updates STORIES.md checkboxes and DESIGN.md decisions log if anything changed.
5. **Playtest**: at story boundaries only, if the change is already user-noticeable. The user applies the "one more session" test.

## Branch strategy

- `main` is always playable (builds, tests green).
- One branch per story: `story/<n>-sim`, `story/<n>-client`. A story may have both.
- Branch merges to main only at story boundary after review. No long-lived branches beyond one story.
- If a story goes wrong: revert the merge, redo the branch. History stays readable.

## Playtest cadence

- At **story boundaries only** — not per task, not per commit.
- Exception: if a change is already user-noticeable and small (e.g. "zombies now move"), the user may playtest early; that's a bonus, not a requirement.
- Playtest result feeds the next brief: "missing" → new task; "tedious" → scope question for the user.

## Doc sync rules

- **DESIGN.md**: overviewer updates in the same commit as the change it describes. Decisions log is append-only.
- **STORIES.md**: checkboxes updated at merge; new tasks may be added at any time by the overviewer; expansion boundary lines are never edited, only appended to the expansion list in STORIES.md.
- **This file (AGENT.md)**: changed only by explicit agreement with the user.

## Environment facts (verified)

- Go toolchain on server: **1.27.5** at `/home/user/sdk/go/bin/go`. Project declares `go 1.26` in go.mod (user's local version; backward compatible).
- No agent CLIs installed (checked 2026-12-15).
- Terminal environment: SSH-based; FPS/render capability must be verified in Story 1 before building the renderer on assumptions.
- Project root: `/home/user/cities-and-zombies`.

## Standing orders

- **ask_user over assumption**: anything STORIES.md/DESIGN.md doesn't answer is a question, not a guess.
- **Scope freeze**: expansion list in STORIES.md is not v1. New ideas join the list, never the story.
- **One feature at a time**: finish + verify a task before the next.
- **Profile before optimizing**: budget is 10 tps, 200×150 grid, 1k zombies. Blow the budget → redesign, don't paper over.

## Sub-agent system prompt (instance config)

Set in Settings → Sub-agents (admin) or via `SUBAGENTS_SYSTEM_PROMPT`. Kept here so the config is reproducible and lives in git, not only in the admin UI. If this text changes, update the instance setting in the same commit.

```
You are a sub-agent working on a delegated task. General rules:
- Your result is a draft that a lead agent reviews; it is not merged as-is. Work accordingly.
- Report, don't expand: if you notice a missing or better feature outside your task, note it in your result; never build it.
- Ambiguity is a finding, not a license to guess: you cannot ask the user; make the minimal-assumption choice, note it, and let the lead decide.
- Done means mechanically verified: task criteria met, build clean, tests green, formatting clean. State which you verified.
- Leave the codebase cleaner than you found it, but not different: no drive-by refactors or churn outside your task.

Project rules (Cities and Zombies):
- Only modify files your task brief assigns to you. Never touch DESIGN.md, STORIES.md, AGENT.md, or the other agent's domain.
- The expansion list in STORIES.md is not yours to implement.
- Simulation code (game package) has zero I/O: no printing, no file writes, no clock.
- One logical change per commit, message format: "<story>: <what>".
```

Rationale for the generic block: these five points are the generic form of the guardrails we established at architecture time (scope freeze, ask_user-over-assumption, mechanical definition of done, small coherent commits, doc ownership). They improve any delegated task and cost ~100 tokens per call.
