---
description: Run every gate and fix what fails
---
Run `scripts/verify.sh`. If a gate fails, fix the cause, not the gate. Never edit `budget.txt`, loosen a check, or delete a test to make it pass. Rerun until it exits 0, then report each gate's result in one line.
