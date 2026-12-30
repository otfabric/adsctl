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
| `info` | `target`, `name`, `version`, the keys of `state`, `router`, `source` (the AMS address of adsctl) and `responseTimeMs`. When the device tells: `stringEncoding` (`Latin-1` or `UTF-8`, of a `STRING` whose declaration does not say it) and `codePage` (of names, such as 1252). With [Secure ADS](commands.md#secure-ads) also `tls`: `version`, `cipherSuite`, `fingerprint` (of the certificate of the router), `routerNetId` and `hostname`, which nothing verifies |
| `state` | `adsState`, `adsStateName`, `deviceState`. With `--is` too: the exit code says whether it is that state |
| `control` | `requestedAdsState`, `requestedAdsStateName`, `requestedDeviceState`, `outcome`: what was asked for, not what `state` would read |
| `symbols` | `symbols`: a list of `name`, `type`, `size`, `indexGroup`, `indexOffset`, `readOnly`, `persistent`, `flags` (all of them, as a number), `comment` |
| `memory` | `areas`: a list of `name` (`memory`, `input`, `output`, `retain` or `data`), `address` (how its [addresses](commands.md#addresses) begin, not present for the last two), `indexGroup`, and `size` in bytes or `error` |
| `read` | `symbols`: a list of [values](#values), in the order of the arguments. One that the device refused has `name` and `error` instead. Read by index group and offset, it is one value with `indexGroup` and `indexOffset` |
| `write` | The [value](#values) that was written, `outcome`, and `onlineChangeDetection`: whether the device has a counter of [online changes](commands.md#online-changes); by index group and offset, or by an address such as `%MW10`, with `indexGroup` and `indexOffset`. With `--members`: `name`, `type`, `onlineChangeDetection`, `members`, a list of `name`, `outcome` and, when it was not accepted, `error`, and `accepted`, `refused` and `unknown`, which count them, with `notSent` when `--single-requests` stopped before the last |
| `sum read` | `items`: a list of [values](#values) with `indexGroup` and `indexOffset`, in the order of the arguments, and `failed`, their number that failed. One that failed has `error` in place of the value, and no index group when the device does not have the symbol |
| `sum write` | `access`: `handle` when the symbols were written by handle, `address` when by index group and offset, as given or because of `--allow-unverified-addresses`. `onlineChangeDetection`, for names, as for `write`. `items`: the [values](#values) that were to be written, each with `indexGroup`, `indexOffset`, `outcome` and, when it was not accepted, `error`. `accepted`, `refused` and `unknown` count them, and `notSent`, with `--single-requests` only, those after the item at which adsctl stopped. With `access` `handle`, the index group and offset are those the device gave when the symbol was opened |
| `methods` | `instance`, `type`, and `methods`: a list of `name`, `inputs`, `returnType` (not present without a return value), `outputs`, `callable`, `reason` (when it is not callable, or [was not checked](commands.md#methods)) and `comment`. `inputs` and `outputs` are lists of `name`, `type`, `size` and `comment` |
| `call` | `instance`, `method`, `return` (not present for a method without a return value), `outputs`, `outcome` and `onlineChangeDetection`, as for `write`. `return` has `type`, `value` and `enumName`; `outputs` is a list of the same with `name`. They are [values](#values) without `hex` |
| `discover` | `devices`: a list of `address`, `netId`, `name` and, when the device gives them, `fqdn`, `description`, `version`, `osVersion` and `fingerprint`. `error` when a part of the search failed. With `--mqtt`: `stations`, a list of `netId`, `online`, `name` and, when the station gives them, `osVersion`, `osPlatform` and `tcVersion` |
| `fingerprint` | `address`, `netId`, `fingerprint` |
| `doctor` | `device`, as in `discover`; `target`, `router`, `source`, and `runtimes`: a list of `port`, `name`, [`status`](commands.md#doctor) and either the keys of `state` or `error` |
| `route list` | `routes`: a list of `name`, `netId`, `address`, `temporary`, `transport` (1 is TCP), `flags` and `timeout`, these three as the device sends them, and `flagNames`, of the flags that are known |
| `route add`, `route add-with-password` | `device`, `name`, `netId`, `address`, `temporary`, `outcome`: what was asked for |
| `route add-secure` | `device`, `tls` as in `info`, `outcome` |
| `route remove` | `device`, `name`, `outcome` |
| `route enable`, `route disable` | `device`, `route`: as it was sent, such as `MQTT:broker.example:Line1`, `temporary`, `outcome` |
| `file list` | `files`: a list of `name`, `directory`, `size`, `modified` (UTC, not present when the device gives none) and `attributes` (a number, as in Windows). A name that is not printable ASCII also has `nameHex`, its bytes |
| `file find` | `files`: a list of `path` and the keys of a file in `file list`. `complete`: whether nothing is missing. `incomplete`: a list of `path` and `error`, for each directory that was not listed, or only in part |
| `file read` | `path`, `localFile`, `bytes` |
| `file write`, `file append` | `path`, `outcome`, and the [report](#files) |
| `file rename`, `file delete` | `path`, `outcome`, and for a rename `to` |
| `snapshot save` | `file`, the keys of `snapshot inspect` but for `list`, and `missing`: a list of `name` and `reason` |
| `snapshot inspect` | `netId`, `port`, `deviceName`, `deviceVersion`, `begin`, `end`, `by`, `commands`, `changing` (names that changed while they were saved), `variables` (their number), `complete`, `list`: the keys of a value in `read`, or `name`, `type` and `missing`, and `valuesLeftOut`: how many values were too long for the output, so that `list` has only the name and type of these |
| `snapshot diff` | `counts`: how many variables have each [status](commands.md#snapshot-diff). `differences`: a list of `name`, `status`, `detail`, `old` and `new`, without those that are the same. `valuesLeftOut`: how many of `old` and `new` were too long for the output |
| `snapshot validate` | The keys of `snapshot diff`, `adsStateName`, `sameAddress`, `onlineChangeDetection`, and what stands between the snapshot and a restore: [`compatible`, `stateSupported`, `needsFlags` and `notChecked`](commands.md#snapshot-validate) |
| `snapshot restore` | `complete`: whether everything that had to be written of the selected variables is written and verified. `selected`: how many these are. `excluded`: the names of the others, which can still differ. `access`: `handle` or `address`, when there was something to write. `backupFile`. `writes`: a list of `name`, `outcome`, `verification` (`verified`, `differs_now` or `not_verified`), `error`, `old` and `new`. `covered`: names whose bytes a larger one in `writes` has. `valuesLeftOut` as in `snapshot diff`. `error` when it stopped |
| `project backup` | `file`, the keys of `project inspect` but for `list`, and `missing`: the files without content, as in `list` |
| `project inspect` | `netId`, `deviceName`, `deviceVersion`, `begin`, `end`, `by`, `changed` (what was new, gone or different at the end), `files` and `bytes` (how many), `complete`, and `list`: `path`, `size`, `modified`, `sha256`, or `missing` with the reason |
| `project diff` | `counts`: how many files have each [status](commands.md#project-diff). `differences`: a list of `path`, `status`, `detail`, `old` and `new`, each with `size` and `modified`, without those that are the same |
| `project validate` | The keys of `project diff`, `adsStateName`, `sameDevice`, `compatible` and `needsFlags` |
| `project restore` | `complete`: whether everything that had to be written is written and was read back. `excluded`, `onlyOnDevice`: paths. `backupFile`. `writes`: a list of `path`, `outcome`, `verified`, `temporaryFile` and `error`. `error`, when it stopped |
| `system state` | The keys of `state`, `version` (of TwinCAT), `restartIndex`, `platform`, `os`, `flags`, and `flagNames`, of the flags that are known |
| `system restart` | `device`, the keys of `state` and `restartIndex` after the restart, `seconds`, `outcome` |
| `system description` | `description`: the XML text |
| `generate go` | `file`, `package`, `symbols` (how many have a name in the code), and `omitted`: a list of `name` and `reason` |
| `system info` | `hostName`, `platform`, `project`, `version`, `time` (UTC) and `localTime` (without a time zone); `errors`, by these names, for those that the device refused |
| `system set-time` | `time`, `local`, `outcome` |
| `system shared-cores` | `cores` or `reset`, `outcome` |
| `system start-program` | `path`, `outcome` |
| `system shutdown` | `restart`, `afterSeconds`, `outcome` |
| `registry list` | `keys`: a list of names. `values`: a list of `name`, `type` (as Windows names it, or its number), `value` (a number, a text or a list of texts; not present for bytes, and for a text that is not ASCII) and `hex` |
| `registry read` | `name`, `hex` |
| `registry write` | `key`, the keys of a value in `registry list`, `outcome` |
| `registry delete` | `key`, `outcome` |
| `registry export` | `keys`: a list of `key`, with its long root, and `values` as in `registry list`. `complete`: false when something was left out |
| `registry import` | `changes`: a list of `line`, `key`, `name` (not present for a key that is deleted), `outcome` and `error`. `accepted`: how many were. `notMade`: keys without values |
| `diagnosis list` | `modules`: a list of `type`, `id` and `index`, of the first table |
| `diagnosis read`, `ethercat coe read`, `ethercat soe read` | A [value](#values); `type` and `value` with `--type` only |
| `diagnosis write`, `ethercat coe write`, `ethercat soe write` | `name`, `hex`, `outcome` |
| `realtime status` | `loadPercent`, `loadLimitPercent`, `cores` (`shared`, `isolated`, `realtime`, a list of their numbers, `type`, `family`, `clock`), `latency`: a list of `processor`, `current`, `maximum`, `limit`; `errors` as in `system info` |
| `realtime task` | `cycles`, `cpu100ns`, `total100ns` (in units of 100 ns, as the device counts), `exceeded` when the device tells it, and with `--cycle` `load`: `cycles`, `cpuMicroseconds` and `totalMicroseconds` of each cycle, `loadPercent` |
| `realtime reset-latency` | `processor`, `current`, `maximum`, `limit`, `outcome`. With `all`, `cores`: a list of these, with `error` for one that failed |
| `realtime reset-exceeded` | `port`, `outcome` |
| `router status` | `memory`, `available` (bytes), `ports`, `drivers`, `transports`, `debugging`, `mailboxSize`, `mailboxUsed` |
| `router ports` | `ports`: a list of `port`, `name`, `nameHex` (when the name is not ASCII), `fixed`, `type`, `queue`, `attributes` (a number) and `properties`, those that are known |
| `router pci` | `found`, and `devices`: a list of `bus`, `slot`, `address`, `interrupt`, `baseAddresses`, `sizes` |
| `license list` | `licenses`: a list of `id`, `name`, `orderNumber`, `status` (a number, 0 is valid), `valid`, `expires`, `instances`, `used`, `volume` |
| `license system` | `systemId`, `platform`, `volume`; `errors` as in `system info` |
| `log write` | `outcome`, which is always `unknown` |
| `ethercat masters` | `devices`: a list of `id`, `type`, `name`, `nameHex`, and `netId` or `error` |
| `ethercat slaves` | `slaves`: a list of `address`, `vendor`, `product`, `revision`, `serial`, `state`, `fault` (bits), `link`, and `error` when the master did not give the identity |
| `ethercat state` | `state`; for a slave also `address`, `fault`, `link` |
| `ethercat set-state` | `state`, `address`, `outcome` |
| `ethercat errors` | `address`, `ports`: four numbers, A to D |
| `ethercat frames` | `time`, `cyclic`, `lostCyclic`, `acyclic`, `lostAcyclic` |
| `ethercat clocks` | `count`, `positive`, `negative`, `maximum`, `positiveClasses`, `negativeClasses` |
| `ethercat frames reset`, `ethercat clocks start`, `stop`, `clear` | `outcome` |
| `ethercat datagram` | `type`, `position`, `register`, `hex`, `workingCounter`, `outcome` |
| `ethercat coe list` | `address`, `objects`: a list of indexes |
| `capture summary` | `start`, `end`; `traffic`: a list of `client`, `device`, `operation`, `command`, `indexGroup`, `requests`, `answers`, `failed`, `sentBytes`, `receivedBytes`, and `times`: `count`, `negative`, and `min`, `median`, `p95`, `p99` and `max`, each with `Microseconds` behind it; `subscriptions`: `client`, `device`, `handle`, `requested`, whether the recording has the request, and then `name`, `indexGroup`, `indexOffset` and `cycle`, `frame`, `samples`, `bytes`, `ended`; `datagrams`; `loginFrames`; `quality`: `packets`, `messages`, `other` by reason, `repeatedBytes`, `gaps`, `conflicts`, `incomplete`, `unanswered`, `unrequested`, `malformed`, `unknownSamples`, `leftOutItems`, `droppedFrames` |
| `capture list` | Lines with the record `exchange`: `frame`, `answerFrame`, `time`, `tookMicroseconds`, `client`, `device`, `clientIp`, `deviceIp`, `connection`, `operation`, `command`, `indexGroup`, `indexOffset`, `name`, `sentBytes`, `receivedBytes`, `error`, `items` with `name`, `indexGroup`, `indexOffset` and `error`, and with `--values` `requestHex` and `answerHex` |
| `axis list` | `axes`: a list of `id`, `name`, `nameHex`, `type`, `typeNumber`, `cycle`, `unit`, `unitHex`; `errors` by the ID of an axis |
| `axis status` | `axis`, as in the list; `state`: `error`, `position`, `setPosition`, `velocity`, `setVelocity`, `overridePercent`, `lag`, `torque`, `setTorque`, `statusWord`, `controlWord`; `status`: `ready`, `failed`, `errorCode`, `flags`, a list of names, `motion`, `motionNumber`, `mode`, `homing`, `coupling`, `monitoring`; `errors` as in `system info`. A value that is not a number is a string, such as `"NaN"` |
| `axis watch` | Lines with the record `sample`: `time`, the keys of `state`, and `lost`, how many samples were lost before it |
| `axis reset`, `axis stop` | `axis`, `outcome` |
| `request` | `indexGroup`, `indexOffset`, `hex`: the answer, `outcome` |

### Files

The report of an upload is in `result`, and for an error in `file`, also when the upload worked and only the output failed:

| Key | |
|---|---|
| `sent` | Bytes that were sent, or may have been |
| `acknowledged` | Bytes for which the device sent no error. That does not say that they are in the file |
| `verified` | Bytes that were compared afterwards |
| `verification` | `sha256`, `size` or `none` |
| `sha256` | Of what was sent; present when it was verified |
| `target` | `changed`, `unchanged` or `unknown`: [what is known about the file](exitcodes.md#what-happened-to-the-file) |
| `temporary` | A file on the device that may be left |

## Values

| Key | |
|---|---|
| `name`, `type` | As the device gives them. By index group and offset, `name` is `<group>:<offset>` and `type` is that of `--type`, or not present |
| `value` | A boolean, a number or a string; an object for a structure, and an array for an array, one in the other for several dimensions. Not present for a type that the device does not describe, or when it would take more than 16 MiB |
| `enumName` | The name of the value of an enumeration, when it has one |
| `variantType` | The type of the value of a `VARIANT`, with `[]` for several. `value` and `hex` are then those of that value. Not present for an empty one, which has no value either |
| `hex` | The bytes, as they were read or sent. Not present in the result of `call`, of `write --pointer`, and of `write --type` for some texts: [see there](commands.md#the-value-of-a-variant) |

`LINT` and `ULINT` go beyond the 53 bits that JavaScript and jq keep exactly: use `hex` where that matters. `NaN`, `+Inf` and `-Inf` are strings, because JSON has no number for them.

A date or a time in `value` is a string, the literal of a PLC program such as `T#1h30m` or `DT#2026-12-31-15:36:55`, without a time zone. One that does not fit is the number the device keeps.

In `value`, an enumeration is always its number, also inside a structure, so that it has one type. A part that the device does not describe is a string of hex digits with `0x`. `adsctl write` takes `value` as it is, apart from such parts and `NaN` and the infinities.

## Streams

`watch`, `state --watch`, `log watch`, `axis watch`, `capture list` and `serve` write one document on each line (JSON Lines), with a `type` and a `record`:

```json
{"schemaVersion":"1.0","type":"sample","record":{"time":"2026-12-24T17:20:52.393635Z","name":"Main.x","type":"INT","value":1,"hex":"0100"}}
```

### log watch

`message` has `time`, `kind` (a number), `levels` (`hint`, `warning`, `error`), `port`, `sender`, `text` and `lost`, the messages that were dropped before it. A sender or text that is not ASCII, and not UTF-8 by its kind, also has `senderHex` or `textHex`.

### state

With `--watch`, `type` is `state`; the record has `time`, the time of the device, the keys of the result of `state`, and `lost`, the number of states that adsctl received and dropped before this one, when there are any.

### watch

`type` is `sample`; the record is a [value](#values) with `time`, the time of the device, and `lost`, the number of samples of this symbol dropped before this one, when there are any.

With `--reconnect` or `--fail-on-gap` there are also records of the `type` `gap`, before the next sample of the symbol:

```json
{"schemaVersion":"1.0","type":"gap","record":{"time":"2026-12-26T19:06:43.7Z","name":"Main.x","since":"2026-12-26T19:06:41.1Z","reason":{"kind":"transport","code":"connection_lost","message":"ads: connection lost: EOF"}}}
```

`time` is when adsctl noticed, by the clock of this machine. `since` is the time of the last sample, by the device, and is not there when there was none. `reason` is an [error](#errors) with the code `connection_lost` or `invalidated`.

The last record has the `type` `summary`, also when the command failed after it connected; an error document follows it then.

| Key | |
|---|---|
| `samples` | Samples written |
| `lost` | Samples adsctl received and dropped |
| `malformed` | Frames that were not valid ADS |
| `compatibility` | Frames accepted because of `--compat` |
| `subscriptions` | For each symbol that was subscribed: `name`, `samples`, `lost`, and `error` when the subscription ended by itself. `lost` also counts losses after the last sample |

With `--reconnect` or `--fail-on-gap`, all of these are sums over every connection, and there are more keys. One that is not there is 0 or false.

| Key | |
|---|---|
| `connections` | Connections made, the first included |
| `gaps` | Gaps of all symbols |
| `unverified` | Samples that were received and not shown, because the connection or the program they came from had ended |
| `unattributed` | Those of `lost` that belong to none of the `subscriptions`, for example because the end came while adsctl subscribed again. Usually there are none. `lost` of the subscriptions and `unattributed` add up to `lost` |
| In `subscriptions` | `gaps`, `unverified`, and `interrupted`: no sample came after the last gap |

### serve

| `type` | `record` |
|---|---|
| `listening` | The first line: `address`; `target`, the AMS address of the first device; `symbols`, their number in all devices; `devices`, each with `target`, `name` and `symbols`; and `discovery`, the UDP address, with `--discovery`; and `fingerprint`, that of the certificate, with `--tls-cert`. With `--mqtt`: `mqtt`, with `broker` and `network`, and no `address` without TCP. With devices on other machines: `forward`, each with `target`, `address` and `source`. `target` is missing when there is no device here |
| `event` | `time`, `event`, `connection`, `remote`, and `reason` when there is one |
| `broker` | With `--mqtt`: `time`, `event`, and `source` and `reason` when there are any |

For `broker`, the `event` is `BrokerConnected`, `BrokerLost`, `BrokerLimited`, `StationGone` or `MessageDropped`.

For `event`, it is `ConnectionAccepted`, `ConnectionRefused`, `ConnectionClosed`, `ChangeDone` or `ChangeRefused`, and with `forward` also `DeviceConnected`, `DeviceLost`, `ForwardRefused` or `ChangeUnknown`. The first two of these have `target`, the NetID of the device, and `source`, that of the router that proved itself with Secure ADS. `ForwardRefused` has `source`, `target`, `command` and `adsError`. `ChangeDone`, `ChangeRefused` and `ChangeUnknown` are about a request that writes, and also have `source` (the AMS address of the client), `target` (that of the device), `command` (the ADS command), `indexGroup`, `indexOffset` and, when refused, `adsError`.

With `--scenario`, `event` is also `FaultHappened`, `DeviceStopped`, `DeviceStarted`, `DeviceRestarted` or `TaskFailed`. Such a record has `time`, `event`, `target` (the AMS address of the device), `elapsed` (the time since the start of the scenario, such as `20.1s`), `fault` and `source` (the client) for a fault, and `reason` when there is one, and no `connection`.

`serve --check` writes no stream but one result with `address`.

## Errors

A failure writes one document to stdout. When stdout itself fails, it goes to stderr on one line. In a stream it is the last line.

```json
{
  "schemaVersion": "1.0",
  "error": {
    "kind": "protocol",
    "code": "symbol_not_found",
    "message": "symbol \"Main.nope\": read-write 127.0.0.1.1.1:851: ads: symbol not found (0x710)",
    "adsError": 1808,
    "hint": "adsctl symbols with a part of the name finds it; a program that is not loaded has no symbols"
  }
}
```

`kind`, `code` and `outcome` are in [exitcodes.md](exitcodes.md). `outcome` is there for the commands that change a device, `file` for those that change a [file](#files), `access` for `sum write`, `handle` or `address`, once that is decided, also with the outcome `unknown`, `adsError` when the device answered with an error, and `hint`, a text for people, when adsctl knows the usual cause. The texts of `message` and `hint` can change.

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
