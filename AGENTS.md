# AGENTS.md — adsctl

## What this is

The command-line tool on go-ads, for ADS, the protocol of Beckhoff TwinCAT devices. Profile: **cli**.

## Organisation standards

This repository follows **otfabric/engineering policy 1.11**, profile **cli** (`.otfabric/policy.yaml`, mode `enforce`). Where this file and the organisation standards disagree, this file wins here — say so in your report.

## Where the truth lives

| Question | Source |
|---|---|
| Exit codes and error codes | docs/exitcodes.md, checked against `internal/errs` by docsync |
| Commands and flags | docs/commands.md, docs/serve.md, docs/troubleshooting.md |
| JSON documents | docs/json-output.md |
| What is missing | LIMITATIONS.md |
| How to test | TESTING.md |
| How a command is built | ARCHITECTURE.md |

## Hard rules

1. Never lower `COVER_MIN`, add `//nolint` or skip tests to make CI pass.
2. Protocol logic belongs in go-ads.
3. Exit codes follow the organisation's CLI table; never reuse a code for something else.
4. A command that changes a device needs `--yes`, and is never retried implicitly.
5. Every new command reaches README.md and docs/commands.md in the same change: its table of contents, a section with an example, and the table "Where each command is shown", which `TestCommandsShown` checks. A recipe is welcome and not required.
6. What comes from a device goes through `output.Safe` or a quoted string before it reaches a terminal.

## Commands

| When you change… | Run |
|---|---|
| anything | `make check` |
| build settings | `make build build-all` |
| what goes over the wire, or `serve` | `make interop` (Docker) |

## Git and releases

Work on a branch and open a PR. Do not push to `main`, create tags or run release workflows unless the maintainer asks for it in the session.
