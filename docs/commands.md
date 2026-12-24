# Commands

- [Flags of every command](#flags-of-every-command)
- [Flags of the commands that connect](#flags-of-the-commands-that-connect)
- [info](#info), [state](#state), [control](#control)
- [symbols](#symbols), [read](#read), [write](#write), [watch](#watch)
- [raw read, raw write, raw readwrite](#raw)
- [serve](#serve)
- [version](#version), [completion](#completion)
- [Recipes](#recipes)

## Flags of every command

| Flag | Default | Meaning |
|---|---|---|
| `--format` | `text`, or `ADSCTL_FORMAT` | `text` or `json` ([json-output.md](json-output.md)) |
| `--timeout` | `5s` | Time limit of connecting and of each request |
| `-v`, `--verbose` | off | Logs connections to stderr |
| `-q`, `--quiet` | off | No warnings and no log on stderr; an error is still printed |

## Flags of the commands that connect

| Flag | Default | Meaning |
|---|---|---|
| `-H`, `--host` | `ADSCTL_HOST` | TCP address of the AMS router, port 48898 when it has none |
| `-t`, `--target` | `ADSCTL_TARGET` | AMS address of the device, `NetID[:port]`, port 851 when it has none |
| `--source` | `ADSCTL_SOURCE`, else the local IPv4 address with `.1.1` | AMS address of adsctl, port 33000 when it has none. Needed on an IPv6 connection |
| `--compat` | none | `dotnet-notification-length`: accept the notifications of the .NET server of Beckhoff, whose length field is 4 too small. Only `watch` needs it |

Numbers are decimal, or hexadecimal with `0x`. A leading zero has no meaning: `010` is ten.

## info

`adsctl info` reads the name and version of the device, and its state.

## state

`adsctl state` reads the ADS state, such as `Run`, `Stop` or `Config`, and the device state, a number whose meaning the device defines.

## control

`adsctl control run|stop|reset|config|reconfig --yes` sends a WriteControl request. **It can stop a machine.** The answer says that the device accepted the request, not that it has reached the state: check with `adsctl state`.

`--device-state` sets the device state that goes with it, 0 by default. In TwinCAT, the PLC runtime (port 851) takes `run`, `stop` and `reset`, and the system service (port 10000) takes `reset` and `reconfig`.

## symbols

`adsctl symbols [text]` lists name, type, size, index group, index offset and comment. With a text, only the symbols that have it in their name; upper and lower case are the same.

## read

`adsctl read name...` reads symbols by name.

- Elementary types (`BOOL`, the integers, `REAL`, `LREAL`) and `STRING` are decoded. A string is shown in quotes, with control characters escaped.
- Of every other type, such as a structure, an array or a `TIME`, you get the bytes in hex.
- When the device refuses some of the symbols, the others are still printed and the exit code is 7. When it refuses all, the exit code is that of the first.
- The symbols are read one after the other, so the values are not from one PLC cycle.

## write

`adsctl write name value --yes` reads the type of the symbol, converts the value and writes it.

| Type | Value |
|---|---|
| `BOOL` | `true`, `1`, `on`, `false`, `0`, `off` |
| Integers | Decimal or `0x`; it has to fit the type |
| `REAL`, `LREAL` | Decimal, such as `21.5` or `1e-3`. `REAL` takes the nearest value it has |
| `STRING(n)` | The text itself, at most n characters of Windows-1252 |
| Any type | With `--hex`: the bytes of the symbol, all of them, little-endian |

A negative value looks like a flag. Put `--` in front of the arguments: `adsctl write --yes -- Main.offset -5`.

A value that does not fit is refused before anything is written.

## watch

`adsctl watch name...` subscribes to symbols and prints a line for each sample, until Ctrl-C.

| Flag | Default | Meaning |
|---|---|---|
| `--cycle` | `100ms` | How often the device looks at the value |
| `--max-delay` | `0` | How long the device may collect samples before it sends them |
| `--cyclic` | off | A sample every cycle, not only when the value changed |
| `--count` | no limit | End after this many samples, of all symbols together |
| `--duration` | no limit | End after this time |

- The time is that of the device. A change that comes and goes within a cycle is not seen.
- When adsctl cannot keep up, the oldest samples of a symbol are dropped and its next line ends with `[n lost]`.
- With `--count`, ending before that many samples is an error: 5 after `--duration`, 130 after Ctrl-C. Without it, both are a normal end.
- A lost connection ends the command with exit code 4. It does not reconnect.

## raw

For index groups and offsets, without symbols. `-g`, `--group` and `-o`, `--offset` are needed.

| Command | Flags |
|---|---|
| `adsctl raw read` | `-l`, `--length`: bytes to read at most |
| `adsctl raw write` | `-d`, `--data`: bytes in hex; `--yes` |
| `adsctl raw readwrite` | `--length`, `--data` and `--yes` |

`raw readwrite` always needs `--yes`: some index groups only look something up, others change the device, and adsctl cannot tell.

Each command has a connection of its own. A symbol handle from index group `0xf003` may end with it, so do not use it in the next command.

## serve

`adsctl serve` simulates a device. See [serve.md](serve.md).

## version

`adsctl version` prints the version. `--json` is the same as `--format json`.

## completion

`adsctl completion bash|zsh|fish|powershell` prints a completion script; the [README](../README.md#shell-completion) says where to put it.

## Recipes

### Try it without a device

```sh
adsctl serve --route 127.0.0.1.1.1=127.0.0.1 --symbol Main.counter:INT:rw=5 --symbol 'Main.name:STRING(20)=pump'
```

In another terminal:

```sh
export ADSCTL_HOST=127.0.0.1 ADSCTL_TARGET=127.0.0.1.1.1
adsctl symbols
adsctl write Main.counter 6 --yes
adsctl read Main.counter Main.name
```

### Is the PLC running?

```sh
[ "$(adsctl state --format json | jq -r .result.adsStateName)" = Run ] || echo "not running"
```

### Record a variable for a minute

```sh
adsctl watch Main.speed --cycle 10ms --duration 1m --format json | jq -r 'select(.type == "sample") | .record | [.time, .value] | @csv' > speed.csv
```

### Wait for the next change

The first sample is usually the current value, the second the change:

```sh
adsctl watch Main.done --count 2 --duration 10m
```

### Read a symbol by its address

`adsctl symbols` gives the index group and offset:

```sh
adsctl symbols Main.counter                    # GROUP 0x4020, OFFSET 0x0, SIZE 2
adsctl raw read -g 0x4020 -o 0x0 -l 2          # prints 0600
```

The address of a symbol can change when the PLC program does.

### Restart the PLC program

```sh
adsctl control stop --yes && adsctl state
adsctl control run --yes && adsctl state
```
