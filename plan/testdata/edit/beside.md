---
# above the version
ratchet: 1
# above the ID
plan: p-1234abcd
# above the priority
priority: P2
# below the priority

repos: [api]
gates:
  - make check
---

# Beside

Prose above the step.

## Step

<!-- above the open todo -->
Prose above the open todo.

- [ ] open
<!-- below the open todo -->

Prose between.
- [/] started

Prose below the started todo.

- [x] done

<!-- above the record -->

## Record

```ratchet-record
{"at":"2026-12-21T08:00:00Z","event":"park","by":"user","reason":"later"}
```
