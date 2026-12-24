# adsctl

[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

A command-line tool for ADS, the protocol of Beckhoff TwinCAT devices, to be built on [go-ads](https://github.com/otfabric/go-ads).

**Status: at the start, not released.** `adsctl` prints its version and cannot talk to a device yet. Planned commands: discover devices, read their state and symbols, read, write and watch variables, manage routes, and simulate a device.

## Build

```bash
make build
./bin/adsctl version
```

## Commands

| Command | What it does |
|---|---|
| `adsctl version` | Prints the version; `--json` prints it as one JSON object |
| `adsctl completion` | Generates a shell completion script |

Exit codes: [docs/exitcodes.md](docs/exitcodes.md). JSON output: [docs/json-output.md](docs/json-output.md).

## Documentation

[CONTRIBUTING.md](CONTRIBUTING.md) · [LIMITATIONS.md](LIMITATIONS.md) · [TESTING.md](TESTING.md) · [SECURITY.md](SECURITY.md) · [RELEASE.md](RELEASE.md)

## License

[MIT](LICENSE). This project is not affiliated with or endorsed by Beckhoff. Beckhoff and TwinCAT are trademarks of Beckhoff Automation.
