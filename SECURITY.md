# Security policy

## Reporting a vulnerability

Do not open a public issue. Report it in a [private advisory](https://github.com/otfabric/adsctl/security/advisories/new) or to **security@otfabric.io**, with a description, the steps to reproduce it and the affected version.

## Supported versions

| Version | Supported |
|---|---|
| Latest release | Yes |
| Older releases | No |

## Threat model

- **The network.** Without [Secure ADS](docs/commands.md#secure-ads), ADS has no encryption and no authentication. Whoever can reach a device, or the path to it, can read and change what adsctl reads and changes. Use protected networks only.
- **Secure ADS.** With `--tls-cert` the connection is encrypted, and both sides prove who they are, by a fingerprint or by a CA that you name. Nothing turns the check off, and nothing falls back to ADS without TLS: a TLS flag or variable that is empty or not enough is an error. Was not tested with a TwinCAT router: do not rely on it in production. Certificates are not checked for revocation. Whoever can read the file of `--tls-key` can be adsctl: keep it from others. The rest is in the [security policy of go-ads](https://github.com/otfabric/go-ads/blob/main/SECURITY.md#secure-ads).
- **ADS over MQTT.** TLS protects the way to the broker, and a login or certificate proves who you are to the broker only. The broker, and everyone who may publish to the topics of the network, can use any AMS NetID and read or change what passes. Give each station rights to its own topics. The password comes from a file and never appears in output. `--mqtt-insecure-plain` gives up the protection of the way, too.
- **Recordings.** `capture` reads files that others made: they are checked and limited, and control characters in names are escaped. A recording of a route request has a password in clear. adsctl warns and does not print it, but the file has it. `--values` prints data of the plant.
- **ADS over a serial line** has no login and no encryption. Whoever is on the line can do what adsctl can.
- **`axis reset` and `axis stop`** act on a machine. A reset can end the error that kept it still, and a stop from another computer is no emergency stop and no safety function.
- **`forward` in `serve`.** To the device, all clients are one: only the rules of `serve` tell them apart, by the route and, with `secureOnly`, by the certificate. `observe` is not a guarantee.
- **The device.** Its answers are not trusted: go-ads checks and limits them, and adsctl escapes control characters in names, types, comments and strings, so that a device cannot control your terminal. Bytes that are no UTF-8 are escaped too, such as `\x9b`, and so are characters that change the direction of a text or have no width. JSON strings are escaped by JSON, which has U+FFFD for a byte that is no UTF-8; escape them again before you print them.
- **Changes.** Every command that can change a device sends nothing without `--yes`. The table of the [README](README.md#commands) marks them. This protects against mistakes, not against somebody who can run adsctl.
- **Files.** A file in the boot directory of a device can become the program that runs after the next start, and only the routes of the device protect it. adsctl does not confine a path on the device. Names in a listing come from the device: `file read` writes only to the local file that you name.
- **Online changes.** `write` and `sum write` look for a change of the PLC program before they write to a name. That is best effort and no transaction ([docs/commands.md](docs/commands.md#online-changes)).
- **Addresses.** `sum write` writes names by handle. `--allow-unverified-addresses` lets it write to addresses on a device without handles, where nothing notices that an address belongs to another variable by now. The JSON output says which it was.
- **The password of a route.** `route add-with-password` sends a user name and password of the device without encryption, as the protocol wants it. Everyone on the path can read them. It sends nothing without `--insecure-send-password-in-clear`, sends them once, and never to a broadcast address. adsctl takes the password from the terminal, from stdin, or from the file in `--password-file` or `ADSCTL_PASSWORD_FILE`, and does not print, log or store it. Use an account that has no other purpose, and change its password when the network may have been watched.
- **Passwords and keys.** No flag and no environment variable takes a password: arguments are visible to other users of the machine, and variables to child processes. A password comes from the terminal, from stdin, or from a file that a flag or a variable names: `--password-file` and `ADSCTL_PASSWORD_FILE` for a route, `--mqtt-password-file` and `ADSCTL_MQTT_PASSWORD_FILE` for a broker. Keys come from PEM files, named by `--tls-key`, `--mqtt-key` or their variables. Give these files to your user only. adsctl does not check their permissions. An error names the flag or the variable and the file, and never the content. Passwords and keys are in no log line, no error and no JSON output.
- **Discovery.** Anyone in the network can answer `adsctl discover` with any name and NetID.
- **`adsctl serve`.** It listens on the loopback address unless told otherwise, warns at the start when it listens on another one, and lets in only clients with a route. A route is a filter, not authentication: without `--tls-cert`, an AMS NetID is what the client says it is. `--insecure-allow-any-client` removes the filter. The same holds for the [container image](docs/container.md#who-gets-in): it lets nobody in by itself, and a published port is reachable from other machines unless it is published on `127.0.0.1`. The number of connections and the memory are limited by go-ads. `--discovery` tells its name and NetID to everyone who can reach that address.

adsctl sends no usage data.
