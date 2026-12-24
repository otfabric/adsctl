# Release notes

Each release gets a section here before it is made: a heading with the version, what changed for users, and a closing `---` line. The Release workflow publishes that section as the notes of the GitHub release, and stops when it is missing. The release carries the binaries for every supported platform and their checksums.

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
