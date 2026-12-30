# Release notes

Each release gets a section here before it is made: a heading with the version, what changed for users, and a closing `---` line. The Release workflow publishes that section as the notes of the GitHub release, and stops when it is missing. The release carries the binaries for every supported platform and their checksums.

## v0.24.1

**Date:** 2026-12-30

**Previous release:** v0.24.0

### Changed

- On go-ads v1.0.0. No command, option or output changed.

---

## v0.24.0

**Date:** 2026-12-30

**Previous release:** v0.23.1

On go-ads v0.30.0. A simulated PLC from a TwinCAT project whose values change and that fails on demand, as a command and as a container image. Nothing here was validated on a TwinCAT device.

### Breaking

- **`serve --project` begins with the start values of the project**, where every value was zero. A start value in a form that adsctl does not know is zero, and a warning says how many there are.
- A function block of a project with a method that clients may call cannot be written as a whole. Write its members one by one.

### Added

- `serve --scenario`: values that change over time, results of methods, requests that are refused, late or not answered, connections that end, and restarts, from a JSON file. [docs/serve.md](docs/serve.md#a-scenario) has the form, and [docs/example](docs/example/README.md) a project and a scenario to begin with.
- `serve --check` waits until a simulator accepts connections.
- **The container image `ghcr.io/otfabric/adsctl`**, for Linux on amd64 and arm64: [docs/container.md](docs/container.md). It runs without root, needs no file that it can write, and lets nobody in unless you say who. A version is never replaced, and its digest is at the end of the notes of the release.
- `generate go` writes Go types and typed symbols from a `.tmc` file, for programs that use go-ads.

---

## v0.23.1

**Date:** 2026-12-30

**Previous release:** v0.23.0

On go-ads v0.29.0, adsmqtt v0.2.1 and adsserial v0.2.1. No command, option, exit code or JSON changes.

### Changed

- `serve`, when it forwards to other devices, refuses requests about files whose form is not published, with the ADS error 0x723.
- A snapshot file whose types have more members than the limit, inherited ones included, is refused.
- `github.com/spf13/pflag` v1.1.0 and `golang.org/x/sync` v0.25.0.

---

## v0.23.0

**Date:** 2026-12-29
**Previous release:** v0.22.0

On go-ads v0.28.0, adsmqtt v0.2.0 and adsserial v0.2.0, the releases of their hardening round. adsctl is no longer marked as experimental. No new command. Nothing here was validated on a TwinCAT device.

### Breaking

- **A snapshot of more than 8 MiB, 20,000 variables or 10,000 types and members needs `--large`** in `snapshot inspect`, `diff`, `validate` and `restore`. Without it the exit code is 8, `limit`, with a hint. It was read before, with much more memory. `snapshot save` and `snapshot restore` warn when they wrote such a file. On a 32-bit system a file has 32 MiB at most.
- **`file list` of a directory that does not exist is an error** with exit code 6. It was an empty list. The root of a drive is as before: a device gives the same answer for an empty one.
- **`project` refuses paths with a device name of Windows**, such as `CON` or `LPT1.txt`, or with the form of a short name, such as `PROGRA~1`. `project save` names such a file as left out, and an archive with one is refused.
- **A snapshot file or an archive with a member that the format does not have, or that is there twice or in other letters, is refused.** Files that adsctl wrote are read as before.

### Added

- **`capture summary` counts `droppedFrames`** in `quality`: frames that the recorder of a program had no room for.

### Changed

- `serve` answers as the independent references of go-ads and the recorded traffic of TwinCAT 3 expect in more places: failed items of a sum read, elementary types by name, and arrays of elementary types. [The notes of go-ads v0.28.0](https://github.com/otfabric/go-ads/blob/main/RELEASE.md) have each.
- Large arrays are saved in a snapshot without their value as text: the bytes are there, and decide in a comparison and a restore.

---

## v0.22.0

**Date:** 2026-12-29
**Previous release:** v0.21.0

On go-ads v0.26.0. Exit codes as the other tools of OT Fabric have them, passwords from files, and tests that look at what a device has afterwards. No new command.

### Breaking

Scripts that look at exit codes, or at `kind` and `code` of a JSON error, need a look. The table of [docs/exitcodes.md](docs/exitcodes.md) is now the one of the organisation, and [Changes in v0.22.0](docs/exitcodes.md#changes-in-v0220) says what a script has to change, with examples.

| Case | Before | Now |
|---|---|---|
| The answer is no: `state --is` with another state, `snapshot diff` and `project diff` with a difference, `snapshot validate` and `project validate` when a restore is not possible | exit 11 | exit 1, kind `findings` |
| An ADS answer, from the device or from a router on the way, says that a request of its own had no answer in time: ADS errors 0x719 and 0x745, socket error 10060 | exit 6, `protocol`, `ads_error` | exit 5, `timeout`, `ads_timeout` |
| A router says that it has no connection to the device, or lost it: ADS error 0x1B, socket errors 10053 and 10054 | exit 6, `protocol`, `ads_error` | exit 4, `transport`, `device_unreachable` |
| The device has no such way to send notifications: ADS error 0x713 | exit 6, `protocol`, `ads_error` | exit 8, `unsupported`, `unsupported` |
| `route add-with-password`: the device refuses the login with ADS error 0x704 | exit 6, `protocol`, `ads_error` | exit 9, `permission`, `login_refused` |

- Exit code 11 is not used any more.
- **The `outcome` of a change is what it was** for each of these answers: `not_sent`, `unknown`, `refused` or `accepted`, and the report about a file. The exit code says why a command failed, and the outcome what happened to the change. A test compares every command that changes a device, for every answer of the table, with v0.21.0.
- Exit code 5 is now also an ADS answer, from the device or from a router on the way, that says that a request of its own had no answer in time. `code` tells it from a request without any answer: `ads_timeout` with `adsError`, or `timeout`. Such an answer does not show that the target received the request or carried it out, so both are `unknown` for a change.
- `adsError` still has the number in each of these cases.
- `call` is as before: an ADS error after a method call is exit 6, `ads_error`, whichever number it is, because it can come from the method.

### Added

- **`--password-file`** for `route add-with-password` and `route add-secure`: a file with the password in its first line, or `-` for stdin. `ADSCTL_PASSWORD_FILE` names the file when the flag is not given. `--password-stdin` still works, as another way to write `--password-file -`, and is deprecated.
- **Variables for a broker**: `ADSCTL_MQTT_CA`, `ADSCTL_MQTT_CERT`, `ADSCTL_MQTT_KEY`, `ADSCTL_MQTT_USER` and `ADSCTL_MQTT_PASSWORD_FILE`, for the commands that reach a device. A flag wins over its variable. `discover` and `serve` do not read them.
- No flag and no variable takes a password itself. An error about such a file names the flag or the variable and the file, and never what is in it.
- **[THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)** lists the modules in a binary with their licences.

### Changed

- `serve` prints a warning on stderr at the start when `--listen` or `listen` is not a loopback address, also with `--format json`.
- The recipe that reads the symbols of a pattern gives the names to `sum read` behind `--`, with `xargs -0`: a name of a device is then never taken for a flag.

### Fixed

- `request --length` takes at most 31 bits on every platform. A larger length is an input error, exit code 3, as for `read --length`. On a 32-bit platform it was refused later, with another message.
- `serve --discovery` warns when its answers on UDP stop while it still runs. It said nothing before.
- A password file whose first line has 1024 bytes, the most there can be, is read also when the line has an end. [docs/commands.md](docs/commands.md#route-add-with-password) said 255 bytes.
- Text output escapes every byte of a name or text that is no UTF-8, such as `\x9b`, as it does for control characters. Names of registry keys, files and router ports are printed as the device sends them, and such bytes were written unchanged. JSON output is as before: it has U+FFFD for such a byte.
- `registry import` reads a file in a time that grows with its size. A value on very many lines, a key of very many parts, or very many values of one long key took a time that grew with the square of the size. The file is still checked before adsctl asks for `--yes`, as [docs/commands.md](docs/commands.md#registry-import) says.
- `serve` with a project or a configuration counts the `VARIANT`s in structures and arrays from the types before it gives any of them a value: more than 100000, or more than 1000000 members and elements in the structures and arrays that have one, is refused with exit code 3. Arrays in arrays and types that are arrays count with all their elements. An array whose elements have no `VARIANT` with bytes of its own, such as a static one or a property, is not gone through at all. The start took a time that grew with the number of such elements, and did not end with the context.
- `serve` gives a `VARIANT` that a structure has from the type that it extends its empty value, as the other ones: a client could not read such a structure.
- `registry export` counts the names of the keys that it has still to read against its limit of 16 MiB, and ends with exit code 8 when they take more. Only the text of the file was counted. It warns about the first ten keys and values that it leaves out, with the end of a long key, and then says how many others there are: there was a warning with the whole key for each. The exit code is 7 as before.

### Tests

- The tests of the binary run with the race detector, with several processes against one `adsctl serve`, with Secure ADS through a forwarding router, and with a signal in the middle of a request. They compare the values at the device and the exact events of `serve`.
- `read`, `write`, `state` and `watch` run with `--serial` over a pseudo-terminal on Linux and macOS.
- `watch --reconnect` is cut once with Secure ADS, at an MQTT broker and at the router of the machine: one gap, and no lost sample.
- No goroutine of adsctl or go-ads is left when a command returns. [ARCHITECTURE.md](ARCHITECTURE.md#goroutines) names the two that end only with the process.
- A workflow fuzzes every night, `make vet` also runs for 32-bit Linux and for Windows, and Codecov wants 90 % of the lines of a change.

All of this was tested with simulated devices, and **nothing with a TwinCAT device**. The interop suite ran against ads-interop v0.13.0 references and passed.

---

## v0.21.0

**Date:** 2026-12-28
**Previous release:** v0.20.0

On go-ads v0.26.0. Recordings of ADS traffic explained, the axes of the NC, and ADS over a serial line.

### Added

- **`capture summary` and `capture list`** (experimental) explain a recording of ADS traffic from Wireshark, tcpdump or Network Monitor: who asked what, how long the answers took, what failed or had no answer, and which variable a handle stands for. They need no device, say what is missing in the recording, and never print the login of a route request.
- **`axis list`, `status` and `watch`** (experimental) show the axes of the NC: where they are, whether they are ready, and what is wrong with them. **`axis reset` and `axis stop`** need `--yes`, are sent once, and say what is known about the outcome. No command moves an axis.
- **`--serial`** (experimental) takes every command that connects over a serial line, with the frames that Beckhoff publishes. No other implementation of them is known.

The tests of `capture` here use recordings that they make themselves. The library under it, go-ads, was compared with Wireshark for recordings of TwinCAT 2 and TwinCAT 3 devices. Everything else was tested with simulated devices, and **nothing with a TwinCAT device**.

---

## v0.20.0

**Date:** 2026-12-28
**Previous release:** v0.19.0

On go-ads v0.24.0. The boot project of a machine in an archive, and routes over MQTT that can be switched.

### Added

- **`project backup`, `inspect`, `diff`, `validate` and `restore`** (experimental) keep the boot directory of a TwinCAT device in a ZIP with checksums, compare it, and put it back. A restore checks every file first, saves what it replaces, reads each file back, and says what happened to each. It deletes nothing, cannot make a directory, and never starts or stops TwinCAT.
- **`route enable` and `route disable`** (experimental) switch a route over MQTT that a device has in its configuration, for good or until TwinCAT starts again.

This was tested with simulated devices, and **not with a TwinCAT device**.

---

## v0.19.0

**Date:** 2026-12-28
**Previous release:** v0.18.0

On go-ads v0.23.0. ADS over MQTT, and a gate in front of a real device. Commands, exit codes and JSON that existed are the same, but for two things in `read` and `serve` below.

### Added

- **`--mqtt` and `--mqtt-network`** (experimental) take every command that connects through an MQTT broker, with TLS, a login or a certificate. `discover --mqtt` lists the stations of a network, and `serve --mqtt` puts a simulated device there. See [ADS over MQTT](https://github.com/otfabric/adsctl/blob/v0.19.0/docs/commands.md#ads-over-mqtt).
- **`forward`** in the configuration file of `serve` (experimental) passes requests on to a device on another machine, by rules for each client: everything, or only what is known to read. Nothing is repeated. See [Devices on other machines](https://github.com/otfabric/adsctl/blob/v0.19.0/docs/serve.md#devices-on-other-machines).
- `serve` has pointers and references: `pointsTo` names the symbol, and clients read it as `Main.p^`.
- `serve` has `VARIANT`s in structures and arrays, each with a value of its own.

These were tested with other implementations and simulated devices, and **not with a TwinCAT device**.

### Changed

- **`read` shows a structure with a `VARIANT` in it** as JSON, with the value and type of each. Before, it was bytes in hex.
- `serve` prints new events, when `--mqtt` or `forward` is used.

---

## v0.18.0

**Date:** 2026-12-28
**Previous release:** v0.17.0

On go-ads v0.22.1. Save the persistent variables of a PLC, see what changed, and write them back. Commands, exit codes and JSON that existed are the same.

### Added

- **`snapshot save`**, `inspect`, `diff` and `validate` keep persistent variables in a file and compare them. `inspect` and `diff` need no device.
- **`snapshot restore`** writes back what differs. It checks everything first, saves the values that it replaces, writes by handle, and reads them again. Another device, a PLC that runs and a device that does not tell about online changes or has no handles need a flag each; with the last one, handles still come first. Exit code 0 only when everything that had to be written is written and verified, and what `--exclude` left out is named.
- `snapshot validate` tells apart whether the variables fit, whether the PLC is in a state for a restore, which flags a restore needs, and what only the restore can find out.

These commands are experimental. They were tested with a simulated PLC and with Beckhoff's .NET server, and **not with a TwinCAT device**.

---

## v0.17.0

**Date:** 2026-12-28
**Previous release:** v0.16.1

On go-ads v0.21.0. What adstool could do and adsctl could not, except a key in a TPM or on a token. Commands, exit codes and JSON that existed are the same, but for `serve` with a structure and its member as two symbols.

### Added

- **`state --is run`** ends with the new exit code 11 when the device has another state. With **`--wait 2m`** adsctl asks until the device has it, also while the device restarts.
- **`fingerprint`** asks a device for the fingerprint of its certificate for Secure ADS. Nothing proves who sent it: compare it with the device.
- **`control <number>`** asks for any ADS state, with `--yes` and an outcome as before.
- **`realtime reset-latency all`** resets every core of the real-time system, and tells what happened to each.
- **`serve --project Plc.tmc`** plays the program of a TwinCAT project: all its types and symbols, from the file that TwinCAT writes when it builds. `--project-writable` lets clients write them. In the configuration file it is `project`, and an entry in `symbols` without a type gives a value to a symbol of the project.
- `serve --discovery` with `--tls-cert` says the fingerprint of its certificate, for `adsctl fingerprint`.

### Changed

- **`serve` gives a symbol that is a part of another one its bytes there**: with `Main.motor` and `Main.motor.speed`, a write to one changes both, as in a PLC. Before, each had a value of its own. `serve` refuses a member with another type than the structure says, and one that comes before its structure.

---

## v0.16.1

**Date:** 2026-12-28
**Previous release:** v0.16.0

**The first release with the commands of [v0.16.0](#v0160)**: services of the TwinCAT system, `file find` and `request`. v0.16.0 has a tag and no files, because its release was stopped for these two faults.

### Fixed

- **`file find` with a separator at the end of the path** did not notice that the directory does not exist, and gave exit code 0 with an empty and complete result. It has exit code 6 now, and 3 for a file. A device does not tell an empty root of a drive from a missing one, so `file find` fails for both.
- `file find --max-bytes` counts the answers of a directory whose list failed later.

---

## v0.16.0

**Date:** 2026-12-28
**Previous release:** v0.15.0

On go-ads v0.20.0. Commands for the services of the TwinCAT system besides the PLC. They are experimental: they were tested with simulated devices, and with no TwinCAT device. Commands, exit codes and JSON keys of before stay as they are.

### Added

- **`system info`**, `system set-time`, `system shared-cores`, `system start-program` and `system shutdown`: the computer of a device.
- **`registry list`**, `read`, `write`, `delete`, `export` and `import`: the registry of Windows, also as `.reg` files. An import checks the whole file first, stops at the first value that is not accepted, and says for each what became of it.
- **`file find`**: a directory of a device with everything below it, with limits for entries, bytes and depth. What could not be listed is named, with exit code 7.
- [docs/adstool.md](docs/adstool.md) compares each command of Beckhoff's adstool with adsctl.
- **`realtime status`** and `realtime task`: load, processor cores, latency, and what a task counts, with its load. `realtime reset-latency` and `reset-exceeded` start two of them anew.
- **`router status`**, `router ports` and `router pci`; **`license list`** and `license system`.
- **`log watch`** prints the messages of the logger as they come, and `log write` writes one. The logger does not answer, so the outcome of that is `unknown`.
- **`ethercat`**: masters, slaves with their states and errors, frames, clocks, datagrams, and the objects (`coe`) and drive parameters (`soe`) of a slave.
- **`diagnosis list`**, `read` and `write`: the hardware diagnosis of an industrial PC.
- **`request`**: one ADS ReadWrite request with your own bytes.
- Each command that changes something needs `--yes`, is sent once and has an outcome.

---

## v0.15.0

**Date:** 2026-12-28
**Previous release:** v0.14.0

On go-ads v0.19.1. Addresses such as `%MW10`, some members of a structure, `VARIANT`, unions, and devices without sum commands. Commands, exit codes and JSON keys stay as they are, and there are new ones, except for what is under Changed. The new functions were tested with simulators, most of them made with go-ads itself, and with no TwinCAT device.

### Added

- **Addresses**: `read`, `write`, `watch`, `sum read` and `sum write` take `%MW10`, `%IX2.7` or `%MD4:REAL` in place of a name.
- **`adsctl memory`** shows how large the memory areas of a PLC are.
- **`adsctl write Main.motor '{"speed": 30}' --members --yes`** writes the members that the JSON names, and leaves the others alone. Each has an outcome of its own.
- **`VARIANT`**: `read` shows the value and its type, as `variantType` in JSON, and `write --type LREAL` or `--type 'INT[]'` gives it one.
- **`write --pointer`** writes an address into a pointer. Its JSON has no `hex`.
- **`'Main.list.items[]'`** reads the elements in use of an array whose length another variable has.
- **`--single-requests`** sends a request for each item to a device without sum commands. adsctl never does so by itself, and stops at the first item without an answer: the others are `not_sent`.
- `call` takes arrays, `VAR_IN_OUT`, and bytes whose length another input has.
- `adsctl serve` has unions, `VARIANT` and the areas of inputs, outputs, retain and data, in its configuration file.

### Changed

- `write` takes a union, as JSON with one of its members that is as long as the union. It refused every union.
- `read` shows the value of a `VARIANT`, when the device gives it. It showed the bytes of the symbol, and `hex` in JSON has those of the value now, as the device sent them. `sum read` still shows those of the symbol.
- `adsctl serve` keeps the value of a symbol of the type `VARIANT` with its type. A file that gives its bytes in `hex`, or declares a type with that name, works as before.
- When a device tells where a symbol is and not its type, the error of a write says so. Such a symbol is still not written, except with `--hex`.
- A name that begins with `%` is an address now, and one that is not valid is an error of the command line.

---

## v0.14.0

**Date:** 2026-12-27
**Previous release:** v0.13.0

On go-ads v0.18.0. Finding out why a device does not answer, working on the controller itself, the first route without a password in clear, and restarting TwinCAT. Commands, exit codes and JSON keys stay as they are, and there are new ones. The new commands were tested with simulators and the reference implementations of ads-interop, and with no TwinCAT device.

### Added

- **`adsctl doctor 192.0.2.10`** goes the way to a device step by step, with its address only, and says which step fails and what to look at. It asks the system service and the PLC runtimes each on their own, so it finds a PLC on a device without a system service.
- **`--local-router`** for every command that connects: adsctl becomes a program at the AMS router of the same machine, over TCP or a Unix socket, and needs no route. Experimental.
- **`adsctl route add-secure`** adds the first route with Secure ADS: the user name and the password go through TLS, to a router whose certificate has the fingerprint you gave. Experimental, and tested with devices made with go-ads only.
- **`adsctl system restart`** starts TwinCAT again, once, and waits until the device runs. Experimental.
- `discover` shows the full host name and the description of a device, and `route list` and `system state` name the flags that are known, as `flagNames` in JSON.

---

## v0.13.0

**Date:** 2026-12-27
**Previous release:** v0.12.0

On go-ads v0.17.1. Search by pattern, parts of arrays, changes of the state, and the right text for PLC projects with UTF-8 strings. Commands, exit codes and JSON keys stay as they are, and there are new ones. Tested against simulators and the reference implementations of ads-interop, and with no TwinCAT device.

### Added

- **`adsctl symbols 'Main.*.speed'`**: a pattern with `*`, `?` and `**` finds members of structures and elements of arrays too.
- **`'Main.list[1..4]'`** for a part of an array, in `read`, `sum read` and `watch`.
- **`adsctl state --watch`** prints each change of the ADS state, with `--count` and `--duration`.
- `info` shows how the PLC program stores a `STRING` and the code page of names, as `stringEncoding` and `codePage` in JSON, when the device tells.
- `--utf8-strings` takes every `STRING` for UTF-8, for a device that does not say so.

### Fixed

- **Text of a PLC project with the setting for UTF-8 strings.** adsctl took such a `STRING` for Latin-1 unless its declaration had the attribute `TcEncoding`, so what is not ASCII came out wrong, and was written wrong. It now asks the device, and only when a value depends on the answer: a `WSTRING` or the name of an enumeration does not. When the device refuses to tell, such text is shown as bytes and not written. When it answers that the PLC program changed, or no longer answers, `read`, `sum read` and `watch` end with that error and print no value. A write that the device accepted stays accepted.

---

## v0.12.0

**Date:** 2026-12-27
**Previous release:** v0.11.1

On go-ads v0.15.0: Secure ADS, which is ADS in TLS with certificates on both sides. It is **experimental**. It was tested with Beckhoff's .NET router and AdsLib, and with no TwinCAT router, and is not ready for production. Without the new flags, commands, exit codes and JSON keys stay as they are.

**A TwinCAT 3.1.4026 router with its default settings cannot be reached.** Set it to TLS 1.3 first ([docs/commands.md](docs/commands.md#secure-ads)).

### Added

- **`--tls-cert`, `--tls-key`, `--tls-fingerprint`, `--tls-ca`, `--tls-name`, `--tls-allow-legacy-common-name` and `--tls13-only`** for every command that connects over TCP, with the variables `ADSCTL_TLS_CERT`, `ADSCTL_TLS_KEY`, `ADSCTL_TLS_FINGERPRINT` and `ADSCTL_TLS_CA`. The router is known by its fingerprint or by a CA. Nothing turns the check off, and nothing falls back to ADS without TLS: the other flags without `--tls-cert`, and flags or variables that are empty, are an error.
- **`adsctl serve --tls-cert` with `--tls-peer`**: the simulator with Secure ADS. It ties each AMS NetID to a certificate.
- `info` shows how the connection is protected, as `tls` in JSON. New error codes: `tls_untrusted`, `tls_no_common_version` and `tls_refused`.

### Fixed

- `--host` takes an IPv6 address in brackets without a port, such as `[2001:db8::1]`.

---

## v0.11.1

**Date:** 2026-12-27
**Previous release:** v0.11.0

On go-ads v0.14.0. Commands, exit codes and JSON keys stay as they are. The name `INT16` comes from recorded traffic of a TwinCAT 2.11 controller; adsctl itself was not verified with a TwinCAT device.

### Fixed

- `INT` variables of TwinCAT 2.11 have a value in `read`, `watch` and `sum read`, and can be written with `write` and `sum write`. That version names their type `INT16`, so they were shown as bytes and refused. The output has the type `INT` now. adsctl reads the type table of the device for them, since a program can have a type `INT16` of its own: then that one counts. `watch` ends with `stale_types` when the program changes, as for every type that needs the table. Without a usable table nothing changes: they are shown as bytes, and nothing is written without `--hex`.

---

## v0.11.0

**Date:** 2026-12-27
**Previous release:** v0.10.1

On go-ads v0.13.0. Files of a device, and what the TwinCAT system says about itself. The commands that existed stay as they are. Tested against the reference implementations of ads-interop v0.7.0; not verified with a TwinCAT device.

### Added

- **`file list`, `file read`, `file write`, `file append`, `file rename` and `file delete`**, experimental. What changes a device needs `--yes`, and nothing is replaced without `--overwrite`, on the device or here.
  - `file write` uploads under a temporary name, reads it back, compares the SHA-256 and then renames it. It is no promise of an atomic replacement.
  - The JSON keeps apart what was sent, acknowledged and verified. After an error, `file.target` says whether the file is unchanged, changed or unknown. New error codes: `file_not_found`, `file_exists`, `is_directory`, `file_content`, `file_changed`, `local_file` and `local_file_exists`.
  - `file read` gives a local file its name only when all of the content has arrived.
- **`system state` and `system description`**: state, version and restart index of the TwinCAT system, and its description as XML.

---

## v0.10.1

**Date:** 2026-12-26
**Previous release:** v0.10.0

On go-ads v0.12.0. Commands, exit codes and JSON keys stay as they are. Not verified with a TwinCAT device.

### Fixed

- `watch --reconnect` and `--fail-on-gap` say of which symbol samples were lost, also right before a gap or the end. With several symbols these losses were in `unattributed`.
- A very short connection cannot be missed any more in the sums of the summary.
- `watch --reconnect` gives up a connection on which only invalid answers come, and tries another one.

---

## v0.10.0

**Date:** 2026-12-26
**Previous release:** v0.9.0

On go-ads v0.11.1. `watch` can go on after a lost connection, and `serve` can be several devices. Without the new flags, commands, exit codes and JSON documents stay as they are, apart from the added keys below. Tested against the reference implementations of ads-interop v0.6.0; not verified with a TwinCAT device.

### Added

- **`watch --reconnect`** connects and subscribes again, with waits that grow from `--reconnect-min-wait` (1 s) to `--reconnect-max-wait` (30 s). Each symbol has a gap before its next sample, as a line or as a record of the type `gap`: samples may be missing there. A structure, an array or an enumeration comes back only when the device describes it as before; otherwise the command ends with `stale_types`.
- **`watch --fail-on-gap`** ends with exit code 7 and the code `gap` at the first gap, also when the device ends a subscription while the connection stays.
- With either, the summary of `watch` has sums over all connections, and the keys `connections`, `gaps`, `unverified`, `unattributed` and `interrupted`. No loss is left out: what cannot be assigned to a symbol is counted apart.
- **`serve` with several devices** behind one address: `devices` in the file of `--config`, each with its own address, name, version, types and symbols. `listen` is a key of the file too.
- The JSON output of `serve` has `devices` in `listening`, and `target` in the events about a change. The text of such an event names the device as well.

---

## v0.9.0

**Date:** 2026-12-26
**Previous release:** v0.8.0

On go-ads v0.10.0. Dates and times are shown and written as in a PLC program. Not tested with a TwinCAT device.

### Breaking

- **Dates and times are text, no numbers**, in what is printed and in `value` of the JSON output: `T#1h30m`, `TOD#15:36:55`, `D#2026-12-31`, `DT#2026-12-31-15:36:55`, and the long types with `LTIME#`, `LTOD#`, `LDATE#` and `LDT#`. This holds for every command, also inside structures and arrays. Migrate a script that expects the number: `hex` still has the bytes. A value that does not fit is still the number the device keeps, such as a `DATE` that is not at midnight.

### Added

- `write`, `sum write`, `call` and `serve` take these texts, with or without the prefix, next to the number they took before.

---

## v0.8.0

**Date:** 2026-12-26
**Previous release:** v0.7.0

On go-ads v0.9.0, which converts values as their declarations say. Tested against the seven reference implementations of ads-interop v0.6.0, and not with a TwinCAT device.

### Changed

- **A `STRING` declared with the attribute `TcEncoding := 'UTF-8'` is shown and written as UTF-8**, by every command that takes names. Until now `é` was written as one byte that is no valid UTF-8, and read as `Ã©`. When the device does not say clearly how a text is encoded, one that is not ASCII is shown as bytes in hex and is not written.
- **A number outside the bounds of a subrange is refused**, before anything is sent: 6 for an `INT (1..5)`, with exit code 3. `--hex` still writes the bytes you give.
- **A structure or function block that extends another type is shown with the inherited members**, also when the device lists only its own. They were left out. To write such a structure, give them too.
- For a member of a structure and an element of an array, adsctl sends up to two requests more. For a `STRING` in a structure, `read`, `sum read` and `watch` read the type table.

### Fixed

- `write` and `sum write` refuse a member that only the structure around it says is an address, when adsctl has the type table.

---

## v0.7.0

**Previous release:** v0.6.2

There is nothing to migrate.

### Added

- **`adsctl methods` lists the methods of a function block instance**, with their inputs, return value and outputs, and whether adsctl can call them. It calls nothing.
- **`adsctl call 'Main.pump#Start' speed=21.5 --yes` calls a method once** and prints its return value and outputs. It runs code in the PLC.
  - An error says what is known: `not_sent`, `unknown`, or `accepted` when the device acknowledged the call and only the result cannot be shown. That last one has the new code `result_unavailable` and exit code 7. It is never `refused`: no ADS error proves that a method did not run.
  - A call is never repeated.
  - A device without a counter of online changes is refused. `--allow-undetected-online-change` calls all the same.
  - A result of more than 16 MiB, all values together and as it is printed, is not shown. The outcome stays `accepted`.
  - A return value such as `FALSE` is a result: the exit code is 0.

Both are **experimental**. They were tested with the ADS server of Beckhoff's .NET packages, and not with a TwinCAT device.

### Changed

- The text of the outcome `accepted` in an error is now "the device accepted the request, so do not repeat it". The JSON output is the same.
- A table, such as that of `symbols`, aligns a column up to 60 characters. A longer text is still complete, and moves only its own row. One long name of a device added as many spaces to every other row before.

---

## v0.6.2

**Previous release:** v0.6.1

On go-ads v0.8.0. There is nothing to migrate.

### Fixed

- **`write` and `sum write` could overwrite an address.** A device can give a symbol the type `ULINT` and flag it as a reference or an interface pointer. adsctl looked at the type only and wrote the number. Now it refuses such a symbol before anything is sent: `unsupported_type`, exit code 8. This also holds for `sum write --allow-unverified-addresses`. `--hex` still writes the bytes you give.
- A type table that describes an elementary type as something else, such as a `ULINT` that is a pointer, is not used to convert a value for a write.

---

## v0.6.1

**Previous release:** v0.6.0

### Fixed

- **`read` and `watch` could show a value with the types of another program after the device had said that the program changed.** For a structure, an array or an enumeration, adsctl opens the symbol, reads the type table, releases the handle and opens the symbol again. When the device refused that release, for example with 0x711, symbol version invalid, adsctl only logged it. The command now ends with that error and shows no value, also when the change came before the type table was read and the value would have been right: run it again. A device with a counter of online changes was checked once more afterwards; one without it was not.
- **`read` and `sum read` went on after the device had said that the program changed.** Both show their values at the end. When the device answered 0x711 to any request before that, also when `read` released the handle of a value it had, the next symbols were still read with the same type table. The command now stops at once with that error and shows none of the values. The same for elementary types. `watch` keeps what it has shown when a handle is released at its end.

---

## v0.6.0

**Previous release:** v0.5.0

On go-ads v0.7.0. There is nothing to migrate.

### Changed

- **`write` opens a structure, an array or an enumeration together with its types** (`OpenTyped` of go-ads), and converts the value for the symbol it opened that way. adsctl compares the revision of the PLC program before and after opening, and right before the write. This is still best effort, and no transaction.
- `write` sends up to 49 small requests to look for a change when it reads the type table. Before, it was up to 33.

### Fixed

- **`write` and `sum write` could write after the device had said that the program changed.** For a structure, an array or an enumeration, adsctl opens the symbols, reads the type table, releases the handles and opens the symbols again. When the device refused that release, for example with 0x711, symbol version invalid, adsctl only logged it, also with `--require-online-change-detection`. It now writes nothing after any error of that release: the outcome is `not_sent`, with the ADS error. An error when a handle is released after the write still does not change the outcome.

---

## v0.5.0

**Previous release:** v0.4.0

`write` and `sum write` look for an online change of the PLC program before they write to a name, and write nothing when they find one. On go-ads v0.6.0. **This is best effort. It is no transaction, and no protection against every online change.**

### Added

- **Every write to a name compares the revision of the PLC program** before adsctl opens the symbols with the one right before it writes: the symbol version, and the count of online changes and the compile time that TwinCAT 3 keeps. When it changed, the error is `stale_types` (exit code 6), and nothing is written. Earlier versions compared only the symbol version, only for structures, arrays and enumerations, and an online change does not change it.
- `--require-online-change-detection` for `write` and `sum write`: write nothing when the device does not tell about online changes (`no_online_change_detection`, exit code 8).
- `onlineChangeDetection` in the JSON output of `write` and `sum write`: whether the device has the counter.

### Changed

- **`write` and `sum write` warn on stderr when the device does not tell about online changes**, and write all the same. TwinCAT 2 and `adsctl serve` without the counter are such devices.
- **When the revision cannot be read, nothing is written**: after a timeout, an invalid answer, or an error at any point, also when the device does not permit access to it (ADS error 0x704). Only a device that answers that it does not have a symbol version (0x701 or 0x702) or the counter is written to with a warning.
- `read`, `sum read` and `watch` end with `stale_types` after an online change too, when they use the type table and the device has the counter.
- Writes to names send more requests: the looks take up to 17 for each command, and up to 33 when it reads the type table.

### What this does not do

- A change after the last look and before the device carries out the write is not noticed.
- By index group and offset nothing is checked.
- A sum write is still not atomic.
- It was tested with simulated devices, and not on a TwinCAT device.

---

## v0.4.0

**Previous release:** v0.3.2

`sum write` writes symbols by handle, no longer to their addresses. On go-ads v0.5.0. **Two changes can break a script that uses `sum write`: see below.**

### Breaking

- **On a device without handles for symbols, `sum write` by name is an error** (`no_handles`, exit code 8), and nothing is written. `--allow-unverified-addresses` allows what earlier versions did, with a warning.
- **One `sum write` takes names or `<group>:<offset>` items, not both.** Use two commands.

### Fixed

- **`write` could use the type a symbol had before an online change.** adsctl read the type first and got the handle after that. When the program changed in between and the variable kept its size, a value could be written as the old type, for example a `DINT` into what had become a `REAL`. `read` and `watch` could show a value as the old type. Now adsctl gets the handle first. This was found with a simulated device.

### Why

Earlier versions looked up the address of each symbol and wrote there. After an online change of the PLC program, that address can belong to another variable, and nothing notices it. A device can refuse a handle that became invalid, with ADS error 0x711.

### Added

- `sum write --allow-unverified-addresses`. adsctl decides before it writes anything, and only when the device refuses every handle as unsupported (ADS errors 0x701 and 0x702). Access that is not permitted, an invalid handle, a timeout or a failed write never lead to addresses, and nothing is written twice.
- `access` in the JSON output of `sum write`, also of its errors: `handle` or `address`.

### What this does not do

- A sum write is still not atomic.
- A handle does not protect the layout of a structure, which an online change can alter without notice: do not write structures while someone changes the PLC program.
- It was not tested on a TwinCAT device. Writing by handle was tested against devices made with go-ads; no other server in the tests has all that it needs ([TESTING.md](https://github.com/otfabric/adsctl/blob/v0.4.0/TESTING.md)).

---

## v0.3.2

**Previous release:** v0.3.1

A correction of the documentation and of two messages. What adsctl does is the same.

### If you write structures, or use `sum write`

The documentation of v0.3.0 and v0.3.1 said that adsctl writes nothing with the type table of an older PLC program. **That is wrong for an online change.** adsctl compares the symbol version of the device, and according to [Beckhoff](https://infosys.beckhoff.com/content/1033/tc3_adsnetref/7312917643.html) an online change does not change that version.

- `write` and `sum write` of a structure that kept its size can then change other members than you meant.
- `sum write` uses addresses, which can belong to another variable after an online change, whatever the type.
- `read` and `watch` can show values under the names of other members.

Do not write structures and do not use `sum write` while someone changes the PLC program. [LIMITATIONS.md](https://github.com/otfabric/adsctl/blob/v0.3.2/LIMITATIONS.md) has the details. This comes from published pages, and was not tested on a TwinCAT device.

### Changed

- The hints of `stale_types` and of the return code 0x711 say what the device reported, not that the PLC program changed.

---

## v0.3.1

**Previous release:** v0.3.0

A security fix, on go-ads v0.3.1. Update if you use v0.3.0. Nothing else changed.

### Security

- **A device could keep adsctl busy for minutes.** v0.3.0 worked through the names of types and enumerations again for every value it converted, and a device chooses how long and how many they are. `read`, `sum read` and `watch` of an array then went on after `--timeout`, and after the first Ctrl-C. Now the names are examined once. The advisory is [GHSA-p2qr-66gp-386x](https://github.com/otfabric/go-ads/security/advisories/GHSA-p2qr-66gp-386x).

Versions before v0.3.0 are not affected: they do not read the types of a device.

---

## v0.3.0

**Previous release:** v0.2.0

Structures, arrays and enumerations, on go-ads v0.3.0.

### Added

- `read`, `watch` and `sum read` show structures and arrays as JSON, with the names of enumerations, and aliases as what they stand for.
- `write` and `sum write` take JSON for a structure or an array, and the name of a value for an enumeration.
- `serve` has types in its configuration file, and arrays without a declaration. Clients can read its type table and reach the parts of a symbol by name.
- In JSON output, `enumName` has the name of an enumeration's value.
- Error code `stale_types`: the PLC program changed while adsctl used its type table.

### Changed

- **For structures, arrays, enumerations and aliases, text output has the value in place of the bytes in hex**, and JSON output has `value` as well. `hex` is still there: a script that took the hex from the text needs `--format json` now.
- `write` of such a type without `--hex` was refused, and is a typed write now.
- Reading them takes more requests, for the type table. Elementary types and strings do not.

### Safety

- All of a structure is written, so `write` wants every member. To change one, write that: `Main.motor.speed`.
- Pointers, references, unions, function blocks and structures with unexplained bytes are refused.
- A value of more than 16 MiB as JSON is shown as bytes in hex, with a warning. The outcome of a write stays what it was.
- Nothing is written with the type table of an older PLC program: adsctl asks the device just before the write. `sum write` then also looks up its addresses again. A change in the moment after that is not seen, and `sum write` with elementary types only has no such check ([LIMITATIONS.md](LIMITATIONS.md)).

### Limitations

- Not tested against a real TwinCAT device. Against another implementation, Beckhoff's .NET server, adsctl was tested with one structure, one array, one enumeration and one alias; not with nested structures, several dimensions, unions or bits.

---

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
