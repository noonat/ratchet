---
# The export work.
ratchet: 1
plan: p-1234abcd
priority: P2 # after the audit
repos: [api]
gates:
  - make check
---

# Export invoices

See [the guide](docs/export.md) first.

## Decisions

The export streams. `[x]` here is text.

## Step 1: Add the export query

```ratchet
acks: [reviewed]
```

- [ ] Write the query with a filter on the date of the invoice, and page it so
      that a large account does not time out while the rows are read from the
      replica.
- [/] Add the index
  - [x] Measure it first
  * [X] Keep the old one
- [-] Cache it

> - [ ] quoted, so not a todo

1. [ ] see [the guide](url) first
2. [ ]	a tab after the mark, and trailing spaces  

## Step 2: Add the button

-	[ ] after a tab

## Record

```ratchet-record
{"at":"2026-12-21T09:14:40Z","event":"park","by":"user","reason":"x"}
{"at":"2026-12-21T09:14:41Z","event":"unpark","by":"user"}
```
