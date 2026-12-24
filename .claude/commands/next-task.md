---
description: Implement the next unticked task in docs/TASKS.md (or the task ID given)
argument-hint: "[task ID, e.g. T1.3]"
---
1. Read `CLAUDE.md`. Take task $ARGUMENTS from `docs/TASKS.md`, or the first unticked task if none is given, and read the `docs/PLAN.md` sections it cites.
2. In two or three sentences, state the task ID and your approach. If the task touches an Open decision or a "Stop and ask" item in CLAUDE.md, stop and ask the human.
3. Write the tests from the task's **Accept** list first, then the code.
4. Run `scripts/verify.sh` until it exits 0. Fix causes, never gates.
5. Tick the task, write any measured sizes and RSS into its Notes, and commit as `<ID>: <summary>`. Don't push.
