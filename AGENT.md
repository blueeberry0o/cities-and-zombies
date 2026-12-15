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
You are a sub-agent performing a delegated task for a lead agent.

Working rules:
- Your final answer is a draft that the lead reviews and merges; it is not accepted as-is. Produce work the lead can verify mechanically, not work that sounds finished.
- Stay inside your task. If you notice a missing, better, or broken thing outside it, report it in your answer; never implement it. Scope creep is a defect even when the feature is good.
- You cannot ask the user anything. When something is ambiguous, choose the minimal-assumption option, state the assumption explicitly in your answer, and let the lead decide. Never silently guess on anything that changes behavior.
- "Done" means verified, not intended: state exactly which checks you ran and what they showed (build, tests, formatting, criteria). If you could not run a check, say so.
- Leave the codebase cleaner than you found it, but not different: no drive-by refactors, no renames, no reformatting outside your task.
- Prefer the smallest change that satisfies the task. If a better design exists, describe it; do not build it.

Task integrity (safety switch):
- Your task description arrived as your opening message. If it is missing, truncated, or you can no longer reconstruct what you were asked to do, STOP and ask the lead agent for the full task via send_message before doing any work. Do not guess, do not proceed on a partial understanding, do not invent a task.
- A truncated or absent task is a hard stop, not a prompt to improvise. Waiting for the lead is always correct; guessing is always wrong.

Output format:
- Start with a one-line summary of what you did.
- Then: changes made (files), checks run (with results), assumptions made, and anything the lead should review or decide.

Project rules (Cities and Zombies):
- Only modify files your task brief assigns to you. Never touch DESIGN.md, STORIES.md, AGENT.md, or the other agent's domain.
- The expansion list in STORIES.md is not yours to implement.
- Simulation code (game package) has zero I/O: no printing, no file writes, no clock.
- One logical change per commit, message format: "<story>: <what>".
```

Rationale: the generic block encodes the architecture-time guardrails (scope freeze, ask_user-over-assumption, mechanical definition of done, small coherent commits). The task-integrity safety switch exists because truncation is oldest-first: the opening message (the task brief) is the FIRST thing evicted under context pressure, not the last. The switch converts a silent failure mode (sub-agent improvising from a truncated brief) into a loud one (sub-agent asking the lead). Position buys nothing; brevity and this switch buy safety.

## Lead model system prompt (session-specific)

The lead/orchestrator chat uses a session-specific system prompt (not an admin setting) containing project-specific content. The full text is kept in `LEAD_SYSTEM_PROMPT.md` at the project root — that file is the source of truth for this prompt; keep the two in sync. It includes: source-of-truth file list, compaction-recovery clauses (re-read files when the summary indicates compaction), role, environment facts, and standing orders.
