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
```

- [/] Stream the rows
- [/] Count them

## Ship

```ratchet
acks:
  - {name: tearout-matched, claim: the tearout matches}
```

- [/] Tag it

## Later

- [ ] Announce it
