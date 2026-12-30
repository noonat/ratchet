---
ratchet: 1
plan: p-11111111
repos: [app, web]
gates:
  - {run: make check, repo: app}
---

# Export

## Stream

```ratchet
gates:
  - {run: make web, repo: web}
  - {run: make docs, repo: app, dir: docs}
```

- [x] Stream the rows

## Ship

- [x] Tag it
