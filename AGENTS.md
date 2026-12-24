# AGENTS.md — adsctl

## What this is

The command-line tool on go-ads, for ADS, the protocol of Beckhoff TwinCAT devices. Not released: only `version` exists, and go-ads is not a dependency yet. Profile: **cli**.

## Organisation standards

This repository follows **otfabric/engineering policy 1.11**, profile **cli** (`.otfabric/policy.yaml`, mode `enforce`). Where this file and the organisation standards disagree, this file wins here — say so in your report.

## Where the truth lives

| Question | Source |
|---|---|
| Exit codes | docs/exitcodes.md, checked against `cmd` by docsync |
| What is missing | LIMITATIONS.md |
| How to test | TESTING.md |

## Hard rules

1. Never lower `COVER_MIN`, add `//nolint` or skip tests to make CI pass.
2. Protocol logic belongs in go-ads.
3. Exit codes follow the organisation's CLI table; never reuse a code for something else.
4. A command that changes a device needs `--yes`, and is never retried implicitly.
5. Every new command reaches README.md and the documents in the same change.

## Commands

| When you change… | Run |
|---|---|
| anything | `make check` |
| build settings | `make build build-all` |

## Git and releases

Work on a branch and open a PR. Do not push to `main`, create tags or run release workflows unless the maintainer asks for it in the session.
