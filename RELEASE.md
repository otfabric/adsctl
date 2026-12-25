# Release notes

Each release gets a section here before it is made: a heading with the version, what changed for users, and a closing `---` line. The Release workflow publishes that section as the notes of the GitHub release, and stops when it is missing. The release carries the binaries for every supported platform and their checksums.

## v0.2.0

**Previous release:** v0.1.1

Finding devices, managing their routes, and sum commands, on go-ads v0.2.0. Nothing of v0.1.1 changed.

### Added

- `discover` finds the devices of a network, or asks one for its NetID, version and name.
- `route list`, `route add` and `route remove` for a device that already has a route to you. They send no password.
- `route add-with-password` for the first route.
- `sum read` and `sum write` for several values with one request. Every item is printed with its own result.
- `serve` answers sum commands, and `adsctl discover` with `--discovery`.

### Safety

- Every route change and `sum write` needs `--yes`.
- `route add-with-password` sends a user name and password **without encryption**. It needs `--insecure-send-password-in-clear` as well. The password comes from the terminal or, with `--password-stdin`, from stdin, never from an argument.
- `sum write` is not atomic. It says for each item whether it was accepted, refused or has an unknown outcome, and ends with exit code 7 when any was not accepted. An error of the whole request is about every item.

### Limitations

- Not tested against a real TwinCAT device. Try the route commands on a device that is not in production first.
- The tests of `route add-with-password` against another implementation show that the messages are right, not that a device installs the route. `route list`, `route add` and `route remove` ran only against a device made with go-ads. [LIMITATIONS.md](LIMITATIONS.md), [TESTING.md](TESTING.md).

---

## v0.1.1

**Previous release:** v0.1.0

### Fixed

- `watch --fail-on-overflow` ends with exit code 7 also when a sample was lost just as `--count`, `--duration` or Ctrl-C ended the watch. It could end with 0, or with the code for too few samples, while the summary had the overflow.

### Changed

- The text for the outcome `accepted` says that the device accepted the request, not that it made the change: a device that accepts `control` may not reach the state.

---

## v0.1.0

**Previous release:** none

The first release, on go-ads v0.1.0.

### Added

- `info`, `state` and `symbols` to look at a device and at how it is reached.
- `read` and `write` for variables, by name or by index group and offset, as typed values or bytes.
- `watch` for variables as they change, with a count of the samples lost, and `--fail-on-overflow`.
- Errors with a hint about the usual cause: no connection, a missing route, a wrong NetID, port or name.
- `control` to ask a device for another state.
- `serve`, a simulated device.
- Text and JSON output, and the exit codes of the OT Fabric command-line tools.

Commands that can change a device need `--yes`. Every error of a change says whether it was not sent, refused, accepted or possibly made.

### Limitations

No discovery, no route management, and structures and arrays only as bytes. Not tested against a real TwinCAT device: [LIMITATIONS.md](LIMITATIONS.md), [TESTING.md](TESTING.md).

---
