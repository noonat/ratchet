---
ratchet: 1
plan: p-00000001
repos: [app, web]
gates:
  - run: echo A >>ran
    repo: app
---

# Gates

## Step 1: Its own gates

```ratchet
gates:
  - {run: echo B >>ran, repo: app}
  - {run: echo A >>ran, repo: app, dir: ./}
  - {run: echo A >>ran, repo: web}
  - {run: echo A >>ran, repo: app, dir: sub}
```

- [ ] a

## Step 2: No block

- [ ] b
