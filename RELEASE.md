# Release notes

Each release gets a section here before it is made: a heading with the version, what changed for users, and a closing `---` line. The Release workflow publishes that section as the notes of the GitHub release, and stops when it is missing. The release carries the binaries for every supported platform and their checksums.

## v0.1.0

**Previous release:** none

The first release, on go-ads v0.1.0.

### Added

- `info`, `state` and `symbols` to look at a device.
- `read`, `write` and `watch` for variables, by name.
- `raw read`, `raw write` and `raw readwrite` for index groups and offsets.
- `control` to ask a device for another state.
- `serve`, a simulated device.
- Text and JSON output, and the exit codes of the OT Fabric command-line tools.

Commands that can change a device need `--yes`. An error says whether a failed request may have been carried out.

### Limitations

No discovery, no route management, and structures and arrays only as bytes. Not tested against a real TwinCAT device: [LIMITATIONS.md](LIMITATIONS.md), [TESTING.md](TESTING.md).

---
