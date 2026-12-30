# adsctl

[![Go Version](https://img.shields.io/badge/Go-1.26%2B-00ADD8?style=flat&logo=go)](https://go.dev/)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![CI Status](https://github.com/otfabric/adsctl/actions/workflows/ci.yml/badge.svg)](https://github.com/otfabric/adsctl/actions/workflows/ci.yml)
[![Interop](https://github.com/otfabric/adsctl/actions/workflows/interop.yml/badge.svg)](https://github.com/otfabric/adsctl/actions/workflows/interop.yml)
[![Code Coverage](https://codecov.io/gh/otfabric/adsctl/graph/badge.svg)](https://codecov.io/gh/otfabric/adsctl)
[![Latest Release](https://img.shields.io/github/v/release/otfabric/adsctl?label=release)](https://github.com/otfabric/adsctl/releases)

A command-line tool for ADS, the protocol of Beckhoff TwinCAT devices: read the state and the symbols of a device, read, write and watch variables, call methods, find devices, manage their routes, and simulate a device. Built on [go-ads](https://github.com/otfabric/go-ads); pure Go, one static binary, no TwinCAT installation needed.

```sh
export ADSCTL_HOST=192.0.2.10 ADSCTL_TARGET=192.0.2.10.1.1:851
adsctl discover                                # the devices in this network
adsctl info                                    # name, version and state
adsctl symbols motor                           # the symbols with "motor" in their name
adsctl symbols 'Main.*.speed'                  # by a pattern, members and elements too
adsctl read Main.counter Main.speed            # values, by name
adsctl read 'Main.list[1..4]'                  # a part of an array
adsctl read %MW10 %IX2.7                       # what is at an address of the PLC
adsctl read Main.motor                         # a structure, as {"on": true, "speed": 21.5, "state": "Running"}
adsctl state --watch                           # each change between Run, Stop and Config
adsctl watch Main.counter                      # a line for every change
adsctl watch Main.counter --reconnect          # also after a lost connection, with each gap
adsctl write Main.setpoint 21.5 --yes          # change a variable
adsctl sum write Main.a=1 Main.b=2.5 --yes     # several, with one request
adsctl call 'Main.pump#Start' speed=21.5 --yes  # a method of a function block
adsctl route list                              # the clients the device answers
adsctl info --tls-cert me.pem --tls-fingerprint "$FP"  # with Secure ADS
adsctl file read 'C:\Recipes\7.xml' 7.xml      # a file of the device
adsctl snapshot save before.json              # the persistent variables, to compare and restore
adsctl project backup machine.zip             # the boot project, to compare and restore
adsctl info --mqtt broker.example --mqtt-network Line1 --mqtt-ca ca.pem --source 192.0.2.30.1.1 -t 192.0.2.10.1.1  # through an MQTT broker
adsctl state --serial /dev/ttyUSB0 --source 192.0.2.30.1.1 -t 192.0.2.10.1.1  # over a serial line
adsctl serve --route 127.0.0.1.1.1=127.0.0.1 --symbol Main.counter:INT:rw=5   # a simulated device
adsctl serve --route 127.0.0.1.1.1=127.0.0.1 --project Plc.tmc --scenario scenario.json   # one from a TwinCAT project, whose values change
adsctl generate go --project Plc.tmc --out plc/plc.go   # Go types and typed symbols of a project
```

## Install

```bash
curl -fsSL https://get.otfabric.io/adsctl | sh
```

```powershell
irm https://get.otfabric.io/adsctl.ps1 | iex
```

Linux (amd64, arm64, armv7), macOS (Intel, Apple silicon) and Windows (amd64, arm64). The installer verifies the release's SHA-256 checksum, installs per user without `sudo` (`~/.local/bin`, Windows `%LOCALAPPDATA%\OTFabric\bin`), and upgrades in place when run again. Pin a version with `OTF_VERSION=x.y.z`; for CI, containers and device images use `OTF_UNMANAGED_INSTALL=<dir>`; all options: [otfabric/install](https://github.com/otfabric/install#options). For offline machines, the archives and checksums are on [Releases](https://github.com/otfabric/adsctl/releases).

As a container, for Linux on amd64 and arm64: `ghcr.io/otfabric/adsctl:<version>`, see [docs/container.md](docs/container.md).

From source (Go 1.26+): `go install github.com/otfabric/adsctl@latest`

### Shell completion

```sh
# bash (needs the bash-completion package)
mkdir -p ~/.local/share/bash-completion/completions
adsctl completion bash > ~/.local/share/bash-completion/completions/adsctl

# zsh: a directory on your fpath, then restart the shell
mkdir -p ~/.zsh/completions && adsctl completion zsh > ~/.zsh/completions/_adsctl
# and once in ~/.zshrc:  fpath=(~/.zsh/completions $fpath); autoload -U compinit && compinit

# fish
mkdir -p ~/.config/fish/completions && adsctl completion fish > ~/.config/fish/completions/adsctl.fish
```

```powershell
# PowerShell: add this line to your profile ($PROFILE)
adsctl completion powershell | Out-String | Invoke-Expression
```

## Before you connect

- **Two addresses.** `--host` is the TCP address of the AMS router (port 48898 by default). `--target` is the AMS address of the device behind it: a NetID and a port, 851 for the first PLC runtime of TwinCAT 3. Without a port, adsctl uses 851.
- **A route.** A TwinCAT router answers only clients it has a route to. Add one on the device, for the AMS NetID and the IP address of your machine, or let [`adsctl route add-with-password`](docs/commands.md#route-add-with-password) do it: that sends a password in clear. adsctl uses the local IPv4 address followed by `.1.1` as its NetID; `--source` sets another one. Without a route you get a timeout or a closed connection.
- **One connection for each IP address.** A TwinCAT router keeps one connection for an IP address. Running adsctl on a machine that has a TwinCAT router of its own, or twice at the same time, can break the other connection.
- **No protection.** ADS has no encryption and no authentication. Use it on protected networks only ([SECURITY.md](SECURITY.md)). [Secure ADS](docs/commands.md#secure-ads) has both, with `--tls-cert`; it was not tested with a TwinCAT router.

## Commands

| Command | What it does | Changes the device? |
|---|---|:-:|
| `adsctl info` | Name, version and state of a device, and how it is reached | no |
| `adsctl state` | ADS state of a device; compare it or wait for it with `--is`, see each change with `--watch` | no |
| `adsctl control run\|stop\|reset\|config\|reconfig\|number` | Asks the device to change its state | **yes** |
| `adsctl symbols [text or pattern]` | Lists the symbols with type, size, address and flags; with a pattern also members and elements | no |
| `adsctl memory` | How large the memory areas of a PLC are: `%M`, inputs, outputs, retain and data | no |
| `adsctl read [name...]` | Reads symbols by name, also structures, arrays, enumerations and a `VARIANT`, addresses such as `%MW10`, or a value by index group and offset | no, but [vendor-specific index groups can have side effects](docs/commands.md#read) |
| `adsctl write [name] value` | Writes a typed value, a structure, some of its members or an array as JSON, or bytes, by name, by an address such as `%MW10`, or by index group and offset | **yes** |
| `adsctl watch name...` | Prints values as they change, counts lost samples, and goes on after a lost connection with `--reconnect` | no |
| `adsctl sum read item...` | Reads several values with one request | as `read` |
| `adsctl sum write item=value...` | Writes several values with one request, names by handle; an item can fail alone | **yes** |
| `adsctl methods instance` | Lists the methods of a function block instance, and which of them can be called | no |
| `adsctl call instance#method [input=value...]` | Calls a method once and prints what it returned | **yes**, it runs code in the PLC |
| `adsctl discover [address]` | Finds devices, or asks one who it is; with `--mqtt`, lists the stations at a broker | no |
| `adsctl fingerprint address` | Asks a device for the fingerprint of its certificate for Secure ADS | no |
| `adsctl doctor device` | Goes the way to a device step by step, and says what is wrong | no |
| `adsctl route list` | Lists the routes of a device | no |
| `adsctl route add name netid address` | Adds a route to a device that already has one for you | **yes** |
| `adsctl route remove name` | Removes a route | **yes** |
| `adsctl route enable broker` | Enables a route over MQTT that a device has | **yes** |
| `adsctl route disable broker` | Disables one | **yes** |
| `adsctl route add-with-password device` | Adds the first route, with a password **in clear** | **yes** |
| `adsctl route add-secure device` | Adds the first route with Secure ADS, with a password in TLS | **yes** |
| `adsctl file list pattern` | Lists files and directories of a device | no |
| `adsctl file find path` | Lists a directory with everything below it | no |
| `adsctl file read path [local-file]` | Reads a file to stdout or to a local file | no |
| `adsctl file write path local-file` | Writes a whole file and reads it back to compare | **yes** |
| `adsctl file append path local-file` | Adds to the end of a file | **yes** |
| `adsctl file rename path new-path` | Renames a file | **yes** |
| `adsctl file delete path` | Deletes one file | **yes** |
| `adsctl snapshot save file [pattern...]` | Saves the persistent variables of a PLC to a file | no |
| `adsctl snapshot inspect file [pattern...]` | Prints what is in a snapshot, without a device | no |
| `adsctl snapshot diff old new` | Compares two snapshots, without a device | no |
| `adsctl snapshot validate file` | Compares a snapshot with a PLC, and says what a restore would write and needs | no |
| `adsctl snapshot restore file` | Writes back what differs, after a backup, and verifies it | **yes** |
| `adsctl project backup file.zip` | Saves the boot project of a device to an archive | no |
| `adsctl project inspect file.zip` | Checks an archive and prints what is in it, without a device | no |
| `adsctl project diff old.zip new.zip` | Compares two archives, without a device | no |
| `adsctl project validate file.zip` | Compares an archive with a device, and says what a restore would write and needs | no |
| `adsctl project restore file.zip` | Writes back the files that differ, after a backup, and reads them again | **yes** |
| `adsctl system state` | State and version of the TwinCAT system | no |
| `adsctl system description` | What the device says about its hardware and system, as XML | no |
| `adsctl system restart` | Starts TwinCAT again and waits until it runs | **yes**, it stops every PLC program |
| `adsctl system info` | Name, platform, project, version and clock of the computer | no |
| `adsctl system set-time time\|now` | Sets the clock | **yes** |
| `adsctl system shared-cores count\|reset` | Sets how many processor cores the operating system uses | **yes** |
| `adsctl system start-program path` | Starts a program on the computer | **yes** |
| `adsctl system shutdown` | Shuts down or restarts the computer | **yes**, everything on it ends |
| `adsctl registry list key` | Lists the keys and values of the registry of Windows | no |
| `adsctl registry read key name` | Reads the bytes of a value | no |
| `adsctl registry write key name type value...` | Writes a value, and makes its key | **yes** |
| `adsctl registry delete key` | Deletes a key with everything below it | **yes** |
| `adsctl registry export key` | Prints a key with everything below it as a `.reg` file | no |
| `adsctl registry import file` | Writes the values of a `.reg` file | **yes** |
| `adsctl diagnosis list` | Lists the modules of the hardware diagnosis of an industrial PC | no |
| `adsctl diagnosis read index:subindex` | Reads an entry of it | no |
| `adsctl diagnosis write index:subindex value` | Writes an entry | **yes** |
| `adsctl realtime status` | Load, processor cores and latency of the real-time system | no |
| `adsctl realtime task port` | What a task counts, and its load | no |
| `adsctl realtime reset-latency core\|all` | Starts the maximum latency anew | **yes** |
| `adsctl realtime reset-exceeded port` | Sets the count of cycles that took too long to 0 | **yes** |
| `adsctl router status` | Memory of the AMS router | no |
| `adsctl router ports` | Ports that are registered at the router | no |
| `adsctl router pci vendor:device` | Finds PCI devices | no |
| `adsctl license list` | Licences with their products | no |
| `adsctl license system` | System ID, platform level and volume licence | no |
| `adsctl log watch` | Prints the messages of the logger as they come | no |
| `adsctl log write text` | Writes a message to the logger | **yes** |
| `adsctl ethercat masters` | I/O devices, such as EtherCAT masters, with their NetIDs | no |
| `adsctl ethercat slaves` | Slaves of a master with states and identity | no |
| `adsctl ethercat state [address]` | State of a master or a slave | no |
| `adsctl ethercat errors address` | CRC errors of the ports of a slave | no |
| `adsctl ethercat frames` | Frames that a master sent and lost | no |
| `adsctl ethercat clocks` | How far the distributed clocks are apart | no |
| `adsctl ethercat set-state state [address]` | Asks a master or a slave for another state | **yes**, outputs can go off |
| `adsctl ethercat frames reset`, `adsctl ethercat clocks start\|stop\|clear` | Resets counters, or runs statistics | **yes** |
| `adsctl ethercat datagram type position register [hex]` | Sends an EtherCAT datagram to the bus | **yes** |
| `adsctl ethercat coe list\|read\|write` | Objects of a slave | **yes** for `write` |
| `adsctl ethercat soe read\|write` | Parameters of a servo drive | **yes** for `write` |
| `adsctl capture summary file` | Explains a recording of ADS traffic: who asked what, how long it took, what failed | no |
| `adsctl capture list file` | Each request of a recording, or those that failed, were slow or had no answer | no |
| `adsctl axis list` | Axes of the NC with type, cycle time and unit | no |
| `adsctl axis status id` | Position, velocity, flags and error of an axis | no |
| `adsctl axis watch id` | Its state as it changes over time | no |
| `adsctl axis reset id` | Resets the error of an axis | **yes**, a machine can start again |
| `adsctl axis stop id` | Asks the NC to stop an axis; no emergency stop, no safety function | **yes** |
| `adsctl request` | One ADS ReadWrite request with your own bytes | **yes**, it depends on the index group |
| `adsctl serve` | Simulates a device, or several behind one address, on TCP or at an MQTT broker, and passes requests on to real ones by rules | its own symbols, or those of a TwinCAT project, with values that change and faults |
| `adsctl generate go` | Writes Go code for the types and symbols of a TwinCAT project | no device |
| `adsctl version` | Prints the version | |
| `adsctl completion` | Generates a shell completion script | |

A command that can change a device sends nothing without `--yes`, and no password in clear without `--insecure-send-password-in-clear`. adsctl never repeats a request: after a failed write, the error says whether the change was not sent, refused, accepted or possibly made. After a failed call it never says refused, because no answer proves that a method did not run ([docs/exitcodes.md](docs/exitcodes.md#did-the-write-happen)).

## When it does not work

`adsctl doctor` with the address of the device goes through the steps of a connection. Many errors come with a `hint:` line, which tells apart a router that cannot be reached, a missing route, a wrong NetID, a wrong port and a wrong symbol. [Troubleshooting](docs/troubleshooting.md) goes through them step by step.

## Documentation

| Document | Contents |
|---|---|
| [docs/commands.md](docs/commands.md) | Every command and flag, with recipes and a [table of where each command is shown](docs/commands.md#where-each-command-is-shown) |
| [docs/troubleshooting.md](docs/troubleshooting.md) | From "no answer" to a value, step by step |
| [docs/serve.md](docs/serve.md) | The simulator, its configuration file and its scenarios |
| [docs/container.md](docs/container.md) | The container image: a simulated PLC for the CI of any program |
| [docs/exitcodes.md](docs/exitcodes.md) | Exit codes and errors, and [what changed in v0.22.0](docs/exitcodes.md#changes-in-v0220) |
| [docs/json-output.md](docs/json-output.md) | JSON documents |
| [docs/adstool.md](docs/adstool.md) | Each command of Beckhoff's adstool, and the one of adsctl |
| [LIMITATIONS.md](LIMITATIONS.md) | What adsctl cannot do |
| [TESTING.md](TESTING.md) | Tests, what each kind shows, and the implementations adsctl is tested against |
| [ARCHITECTURE.md](ARCHITECTURE.md) | How a command is built, and how a change gets its outcome |
| [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md) | The modules in a binary, and their licences |
| [SECURITY.md](SECURITY.md) · [CONTRIBUTING.md](CONTRIBUTING.md) · [RELEASE.md](RELEASE.md) | |

## License

[MIT](LICENSE). This project is not affiliated with or endorsed by Beckhoff. Beckhoff and TwinCAT are trademarks of Beckhoff Automation.
