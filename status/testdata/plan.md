---
ratchet: 1
plan: p-1234abcd
priority: P1
group: billing
repos: [api]
gates: [make check]
depends_on:
  - p-0000abcd # Another plan
---

# Export _invoices_

Intro with a [link](docs/a.md "Design") and\
`a  code` span, **bold** ~~old~~ <br> text \* &amp; caf&#x65;&#x301;.

## Step one

```ratchet
# The linter runs after the plan's command.
gates:
  - run: make lint
    timeout: 90s
acks: []
after_landing: false
```

- [x] Add the **query**
  1) first
- [ ] Second
- plain item

| A   |                 B |
| :-- | ----------------: |
| 1   | ![alt _x_](p.png) |

> quoted <http://e.com>

---

<div>
x
</div>

```sh
make   all
  indented
```

    indented code

## Step two

- [/] only

## Decisions

Anything at all.

## Record

```ratchet-record
```
