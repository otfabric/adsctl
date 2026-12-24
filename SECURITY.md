# Security policy

## Reporting a vulnerability

Do not open a public issue. Report it in a [private advisory](https://github.com/otfabric/adsctl/security/advisories/new) or to **security@otfabric.io**, with a description, the steps to reproduce it and the affected version.

## Supported versions

| Version | Supported |
|---|---|
| Latest release (none yet) | Yes |
| `main` before the first release | Fixes land here |

## Threat model

- **The network.** ADS has no encryption and no authentication. Whoever can reach a device, or the path to it, can read and change what adsctl reads and changes. Use protected networks only.
- **The device.** Its answers are not trusted: go-ads checks and limits them, and adsctl escapes control characters in names, types, comments and strings, so that a device cannot control your terminal. JSON strings are escaped by JSON; escape them again before you print them.
- **Changes.** `write`, `control`, `raw write` and `raw readwrite` send nothing without `--yes`. This protects against mistakes, not against somebody who can run adsctl.
- **`adsctl serve`.** It listens on the loopback address unless told otherwise, and lets in only clients with a route. A route is a filter, not authentication: an AMS NetID is what the client says it is. `--insecure-allow-any-client` removes the filter. The number of connections and the memory are limited by go-ads.

adsctl reads no credentials and sends no usage data.
