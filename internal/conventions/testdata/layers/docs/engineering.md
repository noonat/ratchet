# Engineering

### ENG-18. Layers

| Package | Holds |
| --- | --- |
| `top` | `not/a/package` |
| `left`, `right` | x |
| `internal/git` | x |
| `internal/errors` | x |
| `internal/git/gitfake` | x |
| `internal/testutil`, `internal/conventions`, `internal/conventions/cmd/report` | x |
| `unplaced` | x |

From the top, the layers are:

1. `main`, `internal/conventions` and
   `internal/conventions/cmd/report`
2. `top`
3. `left`, `right` and `internal/git/gitfake`
4. `internal/git`
5. `internal/errors`
6. `ghost` and `left`

7. `not/a/layer`, after the list.
