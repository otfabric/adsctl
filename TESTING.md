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

`make interop` uses the `:dev` images that the Makefile of [ads-interop](https://github.com/otfabric/ads-interop) builds (target `images`). The workflow builds them from a pinned commit: v0.6.0 is not published yet. `ADS_INTEROP_<ADAPTER>_IMAGE` names another image. The pull request gate runs it on amd64 and arm64.

| Implementation | adsctl as client | `adsctl serve` |
|---|---|---|
| Beckhoff.TwinCAT.Ads (.NET, Beckhoff) | `info`, `state`, `symbols`, `read` by name and by address, `write`, `watch` with `--compat dotnet-notification-length`; `read`, `write` and `watch` of a structure, `read` and `write` of an array and an enumeration, `read` of an alias; `methods`, and `call` of five methods: mixed sizes, outputs between inputs, a string, a structure, nothing; it has no sum commands, and `sum read` and `sum write` say so | yes, with `--compat dotnet-add-notification`; sum read and sum write |
| AdsLib (C++, Beckhoff) | it has no server | yes; discovery |
| ads (Rust) | `discover`, `route add-with-password`, `sum write` and `read` by address | yes; sum write, discovery. Its sum read is 0xF083, which go-ads does not have |
| ads-client (Node.js) | it has no server | yes; sum read and sum write |
| ads-async (Python) | `sum read`, by name | discovery |

Every client except ads-async reads the state, reads and writes symbols, is refused a write to a read-only symbol, and gets a notification. Each also reads a structure of `adsctl serve`, and one member of it by name.

The server of ads keeps no route: the test of `route add-with-password` shows that the messages are right and that a wrong password is refused, not that a TwinCAT device installs a route.

`call` is tested against a server without a counter of online changes, so with `--allow-undetected-online-change`; online changes around a call only against a device made with go-ads.

`control` is tested against `adsctl serve` only; `route list`, `route add` and `route remove` against a device made with go-ads; a search by broadcast on the loopback address only.
