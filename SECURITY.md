# Security policy

## Reporting a vulnerability

Do not open a public issue. Report it in a [private advisory](https://github.com/otfabric/adsctl/security/advisories/new) or to **security@otfabric.io**, with a description, the steps to reproduce it and the affected version.

## Supported versions

| Version | Supported |
|---|---|
| Latest release (none yet) | Yes |
| `main` before the first release | Fixes land here |

## Threat model

`adsctl` opens no connection yet. Plain ADS, which it will speak, has no encryption and no authentication of a peer: use it on protected networks only.
