# Contributing to adsctl

You need Go 1.26 or later, [golangci-lint](https://golangci-lint.run/) and [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck).

1. Create a branch and make the change, with tests.
2. Run `make check`.
3. Open a pull request against `main` that says what changed, why, and how it was tested.

## Features

The feature set is frozen since v0.24.0. A new command begins with somebody who needs it: open an issue that says what you want to do, with which device or software, and what you do today without it. Repairs, security fixes and corrections of the documentation go on, and need no such issue. What waits for demand in the library is in the [backlog of go-ads](https://github.com/otfabric/go-ads/blob/main/docs/ROADMAP.md#backlog).

## Rules

- Start every Go file with `// SPDX-License-Identifier: MIT`.
- Protocol code belongs in [go-ads](https://github.com/otfabric/go-ads), not here.
- Results go to stdout, everything else to stderr.
- Document every command and exit code in the change that adds it; `make docs-check` compares them.

Contributions are licensed under the [MIT License](LICENSE).
