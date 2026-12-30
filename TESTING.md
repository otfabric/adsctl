# Testing

| Command | What it does |
|---|---|
| `make check` | Everything the pull request gate runs, except the release platforms and the interoperability tests |
| `make test` | Tests with the race detector, `e2e` among them |
| `make test-slow` | The tests on a quarter of a processor (`SLOW_CPUS`), in Docker. A test does not depend on how fast the machine is: it waits for a signal and not for a time, a step that has to succeed has 30 s or more or is tried again with more time, and work is measured in time of the processor and not by the clock. |
| `make vet` | `go vet` for this machine, for 32-bit Linux (`GOARCH=arm`) and for Windows |
| `make e2e` | Builds the binary with the race detector and tests processes, signals, blocked and closed pipes, and exit codes |
| `make fuzz` | Runs the fuzz targets for 10 s each (`FUZZTIME`) |
| `make interop` | Interoperability tests; needs Docker |
| `make coverage coverage-pkg-check` | The coverage gates: 85 % in total, 70 % per package |
| `make build-all` | Compiles for every release platform into `release/` |

No test needs hardware, and none was run against a TwinCAT device.

## Prerequisites

Go 1.26 or later, a C compiler for the race detector, [golangci-lint](https://golangci-lint.run/) and [govulncheck](https://pkg.go.dev/golang.org/x/vuln/cmd/govulncheck) for `make check`. `make interop` needs Docker, and pulls the images. `make interop` sets `INTEROP_REQUIRED=1`: an image that cannot be pulled fails the tests then. Without the variable, `go test -tags interop ./interop` skips them.

## What each kind of test shows

There are four kinds. They do not show the same thing.

| Kind | Where | The other side | What it shows |
|---|---|---|---|
| Unit tests | `cmd`, `internal/errs`, `internal/output`, `internal/buildinfo` | none | That values, types, texts, times, patterns and `.reg` files are parsed and printed as documented, and that an error gets its kind, code and exit code |
| End-to-end tests with simulated devices | `cmd`, `e2e` | `adsctl serve`, or a server of go-ads that the test makes | That a whole command does what the documents say: output, JSON, exit code, outcome. **It is not independent**: both ends are go-ads, so a mistake in how go-ads reads the protocol is on both sides and stays unseen |
| Interoperability tests | `interop` (build tag `interop`) | implementations of other projects, in containers | That adsctl and another implementation understand each other, for the commands in [Interoperability](#interoperability) |
| Recordings and files of other programs | `cmd/capture_test.go`, `cmd/testdata/regedit` | none | See [Recordings](#recordings) |

The end-to-end tests of `cmd` run whole commands in the process, on a loopback port. `e2e` builds the binary and runs it as a process.

- **The binary has the race detector in it.** A data race in a process of `e2e` ends that process with a report, and the test fails. `e2e` runs several processes against one `adsctl serve`, a device with Secure ADS behind a forwarding router, and a signal in the middle of a request. `TestNotices` compares [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) with the modules in the binary: a dependency that changes needs its line there.
- **A test checks what the device has afterwards**, and not only the exit code: after a write, the value at the server or a read through another way, and the events of `adsctl serve`. A refused command is checked for its text or its JSON error, and for the value that stayed.
- **No goroutine stays after a command.** `cmd/goroutines_test.go` compares the goroutines of adsctl, go-ads, go-serial and the MQTT library before and after `serve` and `watch`, and the tests of `cmd` fail as a whole when one is left at their end. [ARCHITECTURE.md](ARCHITECTURE.md#goroutines) names the two that end only with the process.
- **A serial port of the system.** On Linux and macOS, `cmd/serialline_test.go` runs `read`, `write`, `state` and `watch` with `--serial` over a pseudo-terminal, so the port is opened and set up by go-serial as a real one is. Other platforms have the tests with a pipe only. A pseudo-terminal has no baud rate and no parity: no test shows that these settings reach a device.
- **A wait is for a condition**, not for a time: a test that needs another process or goroutine to have done something asks until it has, with a limit.

`cmd/reconnect_test.go` injects failures: a relay between adsctl and the device cuts and refuses connections, a device behind a router gets another program with the same or other types, a program changes without notice, and the output stops until samples are lost. Each checks the exit code, the order of samples and gaps, and that the numbers of the summary add up. An overflow at the same moment as `--count`, `--duration` or a signal is forced by output that is blocked until the queue is full.

## Interoperability

These are the only tests against implementations that the project did not write. They cover `info`, `state`, `control`, `symbols`, `read`, `write`, `watch`, `sum read`, `sum write`, `methods`, `call`, `request`, `discover`, `route list`, `route add-with-password`, the `file` commands, `system state`, `system description`, `snapshot save`, `snapshot validate`, `snapshot restore` and `serve`, with Secure ADS, ADS over MQTT and `--local-router`, as far as the paragraphs below say. Every other command is tested with simulated devices only.

`make interop` uses the images of [ads-interop](https://github.com/otfabric/ads-interop) v0.14.0, pinned by digest in `interop/interop_test.go`. `ADS_INTEROP_<ADAPTER>_IMAGE` names another image. The pull request gate runs it on amd64 and arm64.

| Implementation | adsctl as client | `adsctl serve` |
|---|---|---|
| Beckhoff.TwinCAT.Ads (.NET, Beckhoff) | `info`, `state`, `symbols`, `read` by name and by address, `write`, `watch` with `--compat dotnet-notification-length`; `read`, `write` and `watch` of a structure, `read` and `write` of an array and an enumeration, `read` of an alias; `methods`, `watch --reconnect` of an array and an enumeration through three cuts of the connection; and `call` of seven methods: mixed sizes, outputs between inputs, a string, a structure, arrays, a `VAR_IN_OUT`, nothing; `request` for a handle; it has no sum commands, and `sum read` and `sum write` say so, or do without them and `write --members` too, with `--single-requests` | yes, with `--compat dotnet-add-notification`; sum read and sum write |
| AdsLib (C++, Beckhoff) | it has no server | yes; discovery |
| ads (Rust) | `discover`, `route add-with-password`, `sum write` and `read` by address, `read` and `write` of `%MD40` | yes; sum write, discovery. Its sum read is 0xF083, which go-ads does not have |
| ads-client (Node.js) | it has no server | yes; sum read and sum write |
| ads-async (Python) | `sum read`, by name | discovery |
| PLC4X (Java) | it has no server | yes, without a notification; discovery |
| pyads (Python, on AdsLib) | `sum write` and `sum read` by address, `read` by index group and offset. Its symbol entries are malformed, and `read` by name says so | yes; sum read and sum write, discovery |

Every client reads and writes symbols and is refused a write to a read-only symbol. Every client except ads-async reads the state, and every client except PLC4X gets a notification. Each also reads a structure of `adsctl serve`, and one member of it by name. All seven, ads-async included, read a symbol of the same name from a second device behind the same address, and get nothing from a port without a device.

Secure ADS: `info`, `state`, `read`, `write` and `watch` run against Beckhoff's .NET router, which has a CA, while adsctl uses the CA or the fingerprint; a wrong fingerprint and a wrong name send nothing. The .NET client and AdsLib read and write a symbol of `adsctl serve`, with a CA and with fingerprints, and are refused with the certificate of another client. No TwinCAT router was tested. The other references have no Secure ADS.

ADS over MQTT: with the broker Mosquitto, `state`, `read`, `write` and `watch` run against the MQTT server of Beckhoff's .NET packages. The .NET client and aioads read and write symbols of `adsctl serve --mqtt`, are refused a write to a read-only one, and get no answer without `--mqtt-peer`. The network has no TLS there: TLS and rights at the broker are tested in go-ads.

`serve --project --scenario`: the seven clients read start values of [docs/example](docs/example/README.md) and a value that a scenario sets, get samples of one that changes by itself, and see a refused request, a connection that ends and a write without an answer. The .NET client and ads-client call the method. After a restart they read a persistent value and one that is not. They decode what `adsctl serve` sends. That a PLC behaves so is not shown.

`forward`: the clients of .NET, AdsLib, ads-client and pyads read and write a symbol of the .NET server through `adsctl serve`, and one that may only observe is refused the write. The gate between them is always adsctl, so this shows nothing about a router of TwinCAT.

The server of ads keeps no route: the test of `route add-with-password` shows that the messages are right and that a wrong password is refused, not that a TwinCAT device installs a route.

`call` is tested against a server without a counter of online changes, so with `--allow-undetected-online-change`; online changes around a call only against a device made with go-ads.

The `file` commands, `system` and `route list` run against the .NET server of ads-interop, and AdsLib reads the files after each step. Target description and routes come from Beckhoff's package SystemServer; **the files and the state come from code of ads-interop**, so they show nothing about TwinCAT. Refusals and local files are tested against a device made with go-ads.

The commands for the services of the system, which are `registry`, `diagnosis`, `realtime`, `router`, `license`, `log`, `ethercat` and those of `system` from `system info` on, are tested against devices made with go-ads only: none of the references has a server for them. The servers of go-ads were tested with Beckhoff's adstool, for the services that it uses.

`snapshot save`, `snapshot validate` and `snapshot restore` run against the .NET server with `--single-requests`, for two variables. That server has no sum commands and no counter of online changes, so this shows the reads and writes one by one, and nothing about a restore on TwinCAT.

These commands and flags are tested with devices made with go-ads only, and with no reference: `snapshot inspect` and `snapshot diff`, which need no device; all of `project`; all of `axis`; `--serial`, with go-ads at both ends of a pipe or a pseudo-terminal; `route enable` and `route disable`; and `capture`, as [Recordings](#recordings) says.

`memory`, the inputs and outputs, `VARIANT`, unions, `write --pointer` and the elements in use of an array are tested against devices made with go-ads only, and so is `control`, except `control stop`, which the .NET server takes; `route add` and `route remove` against a device made with go-ads; a search by broadcast on the loopback address only.

## Recordings

- **`capture`**: the tests build their recordings themselves (`cmd/capture_test.go`), with the encoder of go-ads. They show that the commands count, filter and print what go-ads reads from a file. Whether go-ads reads the traffic of a device right is tested in go-ads, not here.
- **`registry export` and `registry import`**: `cmd/testdata/regedit` has files that the registry editor of Windows Server 2025 wrote, and its [README](cmd/testdata/regedit/README.md) says how. They show the form of a `.reg` file, and nothing about how a device gives a value over ADS.

There is no recording of a TwinCAT device in this repository.

## Coverage

`make coverage` counts every package of the module in one profile, and fails below 85 %. `make coverage-pkg-check` fails when a package is below 70 %. `codecov.yml` has the same 85 % for the project, with 1 % of tolerance, and 90 % for the lines of a change. It excludes no file, and neither does the Makefile. The interoperability tests have a build tag and add nothing to the number.

## A finding of the fuzzer

The fuzz targets are `FuzzValue`, `FuzzStructure` and `FuzzParseJSON` in `cmd`. `make fuzz` finds them by itself, and CI runs each for 10 s. The workflow `Nightly` runs each for 5 minutes every night, and keeps an input that fails as an artifact.

1. Go writes the input that failed to `cmd/testdata/fuzz/<target>/<name>`, and prints the command that runs it again: `go test -run '<target>/<name>' ./cmd`.
2. Correct the code, not the target, and run that command until it passes.
3. Commit the file with the correction. `go test` then runs it every time, as a regression test.
4. When the input shows a weakness that someone could use against a user, follow [SECURITY.md](SECURITY.md) and do not open a public issue.
