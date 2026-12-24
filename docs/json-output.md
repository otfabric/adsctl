# JSON output

`adsctl version --json` prints one object on one line:

| Key | Value |
|---|---|
| `name` | `adsctl` |
| `version` | The version without the leading `v`, or `dev` |
| `tag` | The release tag, or empty |
| `commit` | The commit, or `unknown` |
| `built` | The build date, or `unknown` |
| `libraries` | The OT Fabric libraries in the binary, each with `name` and `version` |
| `go` | The Go version |
| `platform` | `<os>/<architecture>` |

Errors are text on stderr, also with `--json`.
