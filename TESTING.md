# Testing

| Command | What it does |
|---|---|
| `make check` | Everything the pull request gate runs, except the release platforms and the interoperability tests |
| `make test` | Tests with the race detector, `e2e` among them |
| `make e2e` | Builds the binary and tests processes, signals, blocked and closed pipes, and exit codes |
| `make fuzz` | Runs the fuzz targets for 10 s each (`FUZZTIME`) |
| `make interop` | Interoperability tests; needs Docker |
| `make coverage coverage-pkg-check` | The coverage gates: 85 % in total, 70 % per package |
| `make build-all` | Compiles for every release platform into `release/` |

The tests of `cmd` run whole commands in the process, against `adsctl serve` on a loopback port. No test needs hardware.

## Interoperability

`make interop` uses the images of [ads-interop](https://github.com/otfabric/ads-interop) v0.1.0, pinned by digest in `interop/interop_test.go`. The pull request gate runs it on amd64 and arm64.

| Implementation | adsctl as client | `adsctl serve` |
|---|---|---|
| Beckhoff.TwinCAT.Ads (.NET, Beckhoff) | `info`, `state`, `symbols`, `read` by name and by address, `write`, `watch` with `--compat dotnet-notification-length` | yes, with `--compat dotnet-add-notification` |
| AdsLib (C++, Beckhoff) | it has no server | yes |
| ads (Rust) | it has no server | yes |
| ads-client (Node.js) | it has no server | yes |

Every client reads the state, reads and writes symbols, is refused a write to a read-only symbol, and gets a notification.

`control` is tested against `adsctl serve` only.
