# Contributing to adsctl

You need Go 1.26 or later, [golangci-lint](https://golangci-lint.run/) and [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck).

1. Create a branch and make the change, with tests.
2. Run `make check`.
3. Open a pull request against `main` that says what changed, why, and how it was tested.

## Rules

- Start every Go file with `// SPDX-License-Identifier: MIT`.
- Protocol code belongs in [go-ads](https://github.com/otfabric/go-ads), not here.
- Results go to stdout, everything else to stderr.
- Document every command and exit code in the change that adds it; `make docs-check` compares them.

Contributions are licensed under the [MIT License](LICENSE).
