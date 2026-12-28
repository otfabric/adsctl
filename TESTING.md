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

`cmd/reconnect_test.go` injects failures: a relay between adsctl and the device cuts and refuses connections, a device behind a router gets another program with the same or other types, a program changes without notice, and the output stops until samples are lost. Each checks the exit code, the order of samples and gaps, and that the numbers of the summary add up. An overflow at the same moment as `--count`, `--duration` or a signal is forced by output that is blocked until the queue is full.

## Interoperability

`make interop` uses the images of [ads-interop](https://github.com/otfabric/ads-interop) v0.13.0, pinned by digest in `interop/interop_test.go`. `ADS_INTEROP_<ADAPTER>_IMAGE` names another image. The pull request gate runs it on amd64 and arm64.

| Implementation | adsctl as client | `adsctl serve` |
|---|---|---|
| Beckhoff.TwinCAT.Ads (.NET, Beckhoff) | `info`, `state`, `symbols`, `read` by name and by address, `write`, `watch` with `--compat dotnet-notification-length`; `read`, `write` and `watch` of a structure, `read` and `write` of an array and an enumeration, `read` of an alias; `methods`, `watch --reconnect` of an array and an enumeration through three cuts of the connection; and `call` of seven methods: mixed sizes, outputs between inputs, a string, a structure, arrays, a `VAR_IN_OUT`, nothing; `request` for a handle; it has no sum commands, and `sum read` and `sum write` say so, or do without them and `write --members` too, with `--single-requests` | yes, with `--compat dotnet-add-notification`; sum read and sum write |
| AdsLib (C++, Beckhoff) | it has no server | yes; discovery |
| ads (Rust) | `discover`, `route add-with-password`, `sum write` and `read` by address, `read` and `write` of `%MD40` | yes; sum write, discovery. Its sum read is 0xF083, which go-ads does not have |
| ads-client (Node.js) | it has no server | yes; sum read and sum write |
| ads-async (Python) | `sum read`, by name | discovery |

Every client except ads-async reads the state, reads and writes symbols, is refused a write to a read-only symbol, and gets a notification. Each also reads a structure of `adsctl serve`, and one member of it by name. All seven, ads-async included, read a symbol of the same name from a second device behind the same address, and get nothing from a port without a device.

Secure ADS: `info`, `state`, `read`, `write` and `watch` run against Beckhoff's .NET router, which has a CA, while adsctl uses the CA or the fingerprint; a wrong fingerprint and a wrong name send nothing. The .NET client and AdsLib read and write a symbol of `adsctl serve`, with a CA and with fingerprints, and are refused with the certificate of another client. No TwinCAT router was tested. The other references have no Secure ADS.

ADS over MQTT: with the broker Mosquitto, `state`, `read`, `write` and `watch` run against the MQTT server of Beckhoff's .NET packages. The .NET client and aioads read and write symbols of `adsctl serve --mqtt`, are refused a write to a read-only one, and get no answer without `--mqtt-peer`. The network has no TLS there: TLS and rights at the broker are tested in go-ads.

`forward`: the clients of .NET, AdsLib, ads-client and pyads read and write a symbol of the .NET server through `adsctl serve`, and one that may only observe is refused the write. The gate between them is always adsctl, so this shows nothing about a router of TwinCAT.

The server of ads keeps no route: the test of `route add-with-password` shows that the messages are right and that a wrong password is refused, not that a TwinCAT device installs a route.

`call` is tested against a server without a counter of online changes, so with `--allow-undetected-online-change`; online changes around a call only against a device made with go-ads.

The `file` commands, `system` and `route list` run against the .NET server of ads-interop, and AdsLib reads the files after each step. Target description and routes come from Beckhoff's package SystemServer; **the files and the state come from code of ads-interop**, so they show nothing about TwinCAT. Refusals and local files are tested against a device made with go-ads.

The commands for the services of the system, which are `registry`, `diagnosis`, `realtime`, `router`, `license`, `log`, `ethercat` and those of `system` from `system info` on, are tested against devices made with go-ads only: none of the references has a server for them. The servers of go-ads were tested with Beckhoff's adstool, for the services that it uses.

`memory`, the inputs and outputs, `VARIANT`, unions, `write --pointer` and the elements in use of an array are tested against devices made with go-ads only, and so is `control`; `route add` and `route remove` against a device made with go-ads; a search by broadcast on the loopback address only.
