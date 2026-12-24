# JSON output

`--format json`, or `ADSCTL_FORMAT=json`. Stdout has only JSON; warnings and the log go to stderr. `schemaVersion` is `1.0`. New keys can come without a new version, so ignore those you do not know.

- [Results](#results)
- [Values](#values)
- [Streams: watch and serve](#streams)
- [Errors](#errors)
- [version](#version)

## Results

A command that ends by itself writes one document:

```json
{
  "schemaVersion": "1.0",
  "command": "state",
  "result": {
    "adsState": 5,
    "adsStateName": "Run",
    "deviceState": 0
  }
}
```

| Command | `result` |
|---|---|
| `info` | `target`, `name`, `version`, and the keys of `state` |
| `state` | `adsState`, `adsStateName`, `deviceState` |
| `control` | The same: the state that was asked for |
| `symbols` | `symbols`: a list of `name`, `type`, `size`, `indexGroup`, `indexOffset`, `comment` |
| `read` | `symbols`: a list of [values](#values), in the order of the arguments. One that the device refused has `name` and `error` instead |
| `write` | The [value](#values) that was written |
| `raw read`, `raw write`, `raw readwrite` | `indexGroup`, `indexOffset`, `length`, `hex`: the bytes read, or written by `raw write` |

## Values

| Key | |
|---|---|
| `name`, `type` | As the device gives them |
| `value` | A boolean, a number or a string. Not present for a type adsctl does not decode |
| `hex` | The bytes, always |

`LINT` and `ULINT` go beyond the 53 bits that JavaScript and jq keep exactly: use `hex` where that matters. `NaN`, `+Inf` and `-Inf` are strings, because JSON has no number for them.

## Streams

`watch` and `serve` write one document on each line (JSON Lines), with a `type` and a `record`:

```json
{"schemaVersion":"1.0","type":"sample","record":{"time":"2026-12-24T17:20:52.393635Z","name":"Main.x","type":"INT","value":1,"hex":"0100"}}
```

### watch

`type` is `sample`; the record is a [value](#values) with `time`, the time of the device, and `lost`, the number of samples of this symbol dropped before this one, when there are any.

### serve

| `type` | `record` |
|---|---|
| `listening` | The first line: `address`, `target`, `symbols` (their number) |
| `event` | `time`, `event`, `connection`, `remote`, and `reason` when there is one |

An `event` is `ConnectionAccepted`, `ConnectionRefused`, `ConnectionClosed`, `ChangeDone` or `ChangeRefused`. The last two are about a request that writes, and also have `source` (the AMS address of the client), `command` (the ADS command), `indexGroup`, `indexOffset` and, when refused, `adsError`.

## Errors

A failure writes one document to stdout and nothing to stderr. In a stream it is the last line.

```json
{
  "schemaVersion": "1.0",
  "error": {
    "kind": "protocol",
    "code": "symbol_not_found",
    "message": "symbol \"Main.nope\": read-write 127.0.0.1.1.1:851: ads: symbol not found (0x710)",
    "outcome": "refused",
    "adsError": 1808
  }
}
```

`kind`, `code` and `outcome` are in [exitcodes.md](exitcodes.md). `outcome` is there when a request failed, `adsError` when the device answered with an error. The text of `message` can change.

## version

`adsctl version --format json` and `adsctl version --json` print one object on one line, without `schemaVersion`:

| Key | Value |
|---|---|
| `name` | `adsctl` |
| `version` | The version without the leading `v`, or `dev` |
| `tag` | The release tag, or empty |
| `commit` | The commit, or `unknown` |
| `built` | The build date, or `unknown` |
| `libraries` | The OT Fabric libraries in the binary, each with `name` and `version` |
| `go` | The Go version |
| `platform` | `<os>/<architecture>` |
