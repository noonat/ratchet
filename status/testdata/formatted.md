---
ratchet: 1
plan: p-1234abcd
repos: [api]
gates:  [make check]
---

Export invoices
===============

This paragraph is long enough that a formatter which wraps prose has to break it
over several lines, with _emphasis_, **strong words**,
`a code span that has spaces in it`, a
[link with several words in its text](docs/design.md "The design"), an
![image with a description](p.png), <http://example.com/a> and a hard break  
before the end, then a \* and a second sentence that keeps the line going for a
while.

Step one
--------

```ratchet
gates:
  - make lint
```

- [x] A todo that is long enough to be wrapped by the formatter, with _emphasis_
      and `code` near the point where the line has to break.
- [ ] Second
  1. nested first
  2. nested second

* [/] Third, in another list

| A      |                             B |
| :----- | ----------------------------: |
| `x`    | a longer cell than the header |
| deploy |               run `make build | tee log` on staging |
| 1      |                             2 | more cells          | here\|too |
| 1      |                             2 |                     |

> A quoted paragraph that is also long enough that the formatter has to wrap it
> onto a second line inside the quote markers.

---

    indented code

```sh
make all
```

```sh

```

- [ ] a todo before an empty block

  ```

  ```

> ```
>
> ```

## Notes

```ratchet

```

## Record

```ratchet-record
{"at":"2026-12-21T09:00:00Z","event":"park","by":"user","reason":"later"}
```
