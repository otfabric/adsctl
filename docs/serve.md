# The simulator

`adsctl serve` is an ADS device with virtual symbols, or [several of them](#several-devices), for development and tests. It runs no PLC program: a value changes when a client writes it, or as a [scenario](#a-scenario) says. It prints its connections and the changes clients make, until Ctrl-C or SIGTERM.

| Flag | Default | Meaning |
|---|---|---|
| `--listen` | `127.0.0.1:48898`, or `127.0.0.1:8016` with `--tls-cert` | TCP address. Port 0 takes a free one, which the first line names. It replaces `listen` in the file. An address that is not a loopback address, also one without a host such as `:48898`, gives a warning on stderr at the start, with `--format json` too: other machines can reach the simulator |
| `--discovery` | off | UDP address at which it answers `adsctl discover`, such as `127.0.0.1:48899`. To be found by a broadcast, `:48899` |
| `--address` | `127.0.0.1.1.1:851` | AMS address of the device |
| `--name` | `adsctl` | Name of the device, at most 16 bytes |
| `--symbol` | | `name:type[:rw][=value]`, repeatable |
| `--project` | | [`.tmc` file of a TwinCAT project](#a-twincat-project), whose types, symbols and start values the device has |
| `--project-writable` | off | Clients can write the symbols of the project |
| `--scenario` | | JSON file: [what the values of the project do, and what goes wrong](#a-scenario) |
| `--check` | off | Serve nothing: wait until `adsctl serve` accepts connections at `--listen`, for at most `--timeout`. The exit code is 0 then, and 4 otherwise. For a health check, or a job that waits |
| `--route` | | `netid=ip`, a client to let in, repeatable |
| `--config` | | JSON file |
| `--allow-control` | off | Clients can change the ADS state |
| `--insecure-allow-any-client` | off | Lets in every client that can reach the server |
| `--tls-cert`, `--tls-key` | off | [Secure ADS](#secure-ads): PEM files with the certificate and its key |
| `--tls-peer` | | `netid=fingerprint` of the certificate of a client, or `netid=name` with `--tls-ca`, repeatable |
| `--tls-ca` | | PEM file with the CA that signed the certificates of the clients |
| `--tls-allow-legacy-common-name` | off | With `--tls-ca`: take the common name of a certificate without alternative names |
| `--tls13-only` | off | Refuse TLS 1.2 |
| `--mqtt`, `--mqtt-network` and the other flags with `mqtt` | off | Be a station at an [MQTT broker](#at-an-mqtt-broker), with the flags of [every command](commands.md#ads-over-mqtt) |
| `--mqtt-peer` | | NetID of a client to let in through the broker, repeatable |
| `--compat` | none | `dotnet-add-notification`: accept the subscriptions of the .NET client of Beckhoff, which leaves out the reserved bytes |

- **Clients.** Only clients with a route get in: the NetID they use and the IP address they connect from. ADS can prove neither, so this keeps out mistakes, not attackers. Without `--route`, routes in the file or `--insecure-allow-any-client`, `serve` does not start.
- **Discovery.** With `--discovery` it says its NetID, name and version to whoever asks, without a route, and with `--tls-cert` the fingerprint of its certificate, for `adsctl fingerprint`. It refuses requests to add a route: its routes are those it starts with.
- **Structures.** Types come from the [configuration file](#configuration-file); arrays need no declaration. Clients can read the type table, and reach a part by name: `Main.motor.speed`, `Main.list[1]`.
- **A symbol inside another one** has its bytes there: with `Main.motor` and `Main.motor.speed`, a write to one changes both. The structure comes first, and the type has to be that of its member. A read-only member stops a write to the structure as a whole.
- **Symbols.** Without `rw`, clients cannot write a symbol. Without a value it is zero. The values are those of [`adsctl write`](commands.md#write).

```sh
adsctl serve --route 192.0.2.30.1.1=192.0.2.30 --listen 192.0.2.10:48898 --address 192.0.2.10.1.1:851 \
  --symbol Main.speed:REAL:rw=21.5 --symbol Main.running:BOOL=true --symbol 'Main.list:ARRAY [1..3] OF INT:rw=[1, 2, 3]'
```

## A TwinCAT project

TwinCAT writes a `.tmc` file when it builds a PLC project. With it, `serve` has the types and symbols of the real program, so an HMI or a test can be tried without the machine:

```sh
adsctl serve --route 127.0.0.1.1.1=127.0.0.1 --project Plc.tmc --project-writable
```

- **Every value is the start value of the project**, or zero. One in a form that adsctl does not know is zero too, and a warning says how many. The [configuration file](#configuration-file) can give others: an entry in `symbols` without a `type` is for a symbol of the project.
- **No program runs.** Without a [scenario](#a-scenario), methods cannot be called, and nothing changes by itself.
- `--project-writable` holds for all symbols of the project. The file does not say which ones a PLC protects.
- A symbol without a size, such as an empty function block, is left out with a warning.
- `--symbol` and `symbols` can add more, with the types of the project too.

## A scenario

With `--scenario`, the values of a project change over time, methods answer, and things go wrong:

```sh
adsctl serve --route 127.0.0.1.1.1=127.0.0.1 --project docs/example/Tank.tmc --scenario docs/example/scenario.json
```

Both files are in [docs/example](example/README.md), and in the [container image](container.md). A scenario is JSON:

```json
{
  "version": 1,
  "cycle": "100ms",
  "values": {"Main.stSettings.sName": "Demo tank"},
  "persistent": ["Main.nBatches"],
  "signals": [
    {"symbol": "Main.fbTank.fLevel", "form": "sine", "min": 20, "max": 80, "period": "60s"}
  ],
  "methods": [
    {"symbol": "Main.fbTank", "method": "Drain", "return": true}
  ],
  "faults": [
    {"name": "tank busy", "kind": "refuse", "code": "0x708", "symbols": ["Main.fbTank#Drain"], "from": "20s", "until": "30s"},
    {"name": "lost", "kind": "lose answer", "operations": ["write"], "after": 5, "times": 1},
    {"name": "power cut", "kind": "restart", "from": "5m"}
  ]
}
```

| Key | Meaning |
|---|---|
| `cycle` | How often the signals are set; `100ms` when it is left out |
| `values` | Set once, over the start values |
| `persistent` | Names and patterns of the symbols that keep their value in a `restart`. The project does not say which are |
| `signals` | `form` is `constant`, `steps`, `ramp`, `sine`, `toggle`, `counter` or `noise`. A signal is set in each cycle, over what a client wrote. Noise is the same in every run |
| `methods` | What a method answers, always: `return`, and `outputs` by name. A method without an entry is refused |
| `faults` | `refuse`, `delay`, `silence`, `lose answer`, `disconnect`, `cut answer`: what happens to requests, for `symbols`, `operations`, a time (`from`, `until`) and a number of requests of each client (`after`, `times`). `stop` and `restart` happen to the PLC |

The documentation of package [twin](https://pkg.go.dev/github.com/otfabric/go-ads/twin#Scenario) has every field, and [Test connection failures and recovery](https://github.com/otfabric/go-ads/blob/main/docs/guides/test-failures-and-recovery.md) says what a client can learn from each fault.

- A name or a value that does not fit the project is an error, and `serve` does not start.
- The time begins at zero when `serve` starts, and again with each `restart`: one at `5m` comes every five minutes. A restart ends the connections, and gives all but the persistent symbols their start values.
- Each fault, `stop` and `restart` is a line of the output, such as `FaultHappened`.
- With `--allow-control`, a client that puts the device in Stop also stops the signals, until it is in Run again.
- A scenario goes with the symbols of the project alone. With `--symbol`, or with `symbols` or `types` in the configuration file, `serve` does not start: they would be gone after a restart.
- In the configuration file it is `"scenario": "scenario.json"` beside `project`. The path counts from the directory of that file.

## Secure ADS

With `--tls-cert`, `serve` takes only ADS in TLS ([Secure ADS](commands.md#secure-ads)), and answers nothing without it:

```sh
adsctl serve --route 127.0.0.1.1.1=127.0.0.1 --symbol Main.counter:INT:rw=5 \
  --tls-cert device-cert.pem --tls-key device-key.pem --tls-peer "127.0.0.1.1.1=$CLIENT_FINGERPRINT"
```

- `--tls-peer` ties an AMS NetID to a certificate. A client that says it has another NetID gets nothing. It still needs a route, which says from which IP address it may come.
- The first line has the fingerprint of the certificate of `serve`, for `--tls-fingerprint` of the client.
- To the clients, the NetID of the router is that of the first device.
- Each of these flags asks for TLS: with an empty value, or without `--tls-cert`, `serve` does not start.
- These are flags only: the configuration file has no keys for them, and neither has the environment.

## At an MQTT broker

With `--mqtt`, the device is a station of an [ADS network at a broker](commands.md#ads-over-mqtt):

```sh
adsctl serve --mqtt broker.example --mqtt-network Line1 --mqtt-ca ca.pem --address 192.0.2.10.1.1:851 \
  --mqtt-peer 192.0.2.30.1.1 --symbol Main.speed:REAL:rw=21.5
```

- It then listens on TCP only when `--listen` or `listen` in the file says so.
- `--mqtt-peer` lets a client in by its NetID. A `--route` is for TCP: there is no IP address here. **Only the rights at the broker protect this**: whoever may publish to the topic of the device can use the NetID of the client.
- A broker knows a station by one NetID, so all [devices](#several-devices) need the same one, with different ports.
- The first line is printed when the broker confirmed everything that the device needs to be reached. After a lost connection it comes back by itself. `BrokerLost` and `BrokerConnected` say so.
- These are flags only: the configuration file has no keys for them, and `serve` does not read the variables.

## Devices on other machines

`forward` in the configuration file makes `serve` a gate to a real device ([what it guards](https://github.com/otfabric/go-ads/blob/main/SECURITY.md#forwarding)). Several clients share one connection to it, and a rule says what each may do:

```json
{
  "listen": "192.0.2.40:48898",
  "routes": [{"netId": "192.0.2.30.1.1", "ip": "192.0.2.30"}],
  "forward": [{
    "target": "192.0.2.10.1.1",
    "address": "192.0.2.10",
    "source": "192.0.2.40.1.1",
    "rules": [{"clients": ["192.0.2.30.1.1"], "ports": [851], "access": "observe"}]
  }]
}
```

- `target` is the NetID of the device, `address` its TCP address, and `source` the NetID that `serve` uses there: the device needs a route for it. To the device, all requests come from `source`.
- **A rule** has `clients`, `ports` and `access`, and the last has no default. `full` passes everything on. `observe` passes on a fixed set of requests that are known to read. It protects against mistakes: go-ads does not promise that a device changes nothing when it answers one. `groups` allows other index groups to read, such as `["0x4025"]`, and goes with `observe` only. With `secureOnly`, clients have to use Secure ADS.
- What no rule allows is refused, and printed as `ForwardRefused`.
- **Nothing is repeated.** When it is not known whether the device did something, the client gets no answer, and `ChangeUnknown` says so.
- `wait` is how long to wait for an answer of the device, such as `"2s"`.
- `tls` connects with Secure ADS, with the keys `cert`, `key`, `ca`, `name`, `fingerprints` (a list) and `tls13Only`, as the [flags](commands.md#secure-ads) with these names. The paths count from the directory of the configuration file.
- With only `forward` in the file, `serve` has no device of its own. Next to `devices`, it has both.
- A device behind another `serve` is not reached: there is one step only. `forward` does not go with `--mqtt`.

## Configuration file

`--config device.json` has the same things, and also comments, versions and types:

```json
{
  "address": "192.0.2.10.1.1:851",
  "name": "Plc30 App",
  "version": {"major": 3, "minor": 1, "build": 4024},
  "routes": [{"netId": "192.0.2.30.1.1", "ip": "192.0.2.30"}],
  "types": [
    {"name": "E_State", "values": {"Idle": 0, "Running": 1, "Fault": 2}},
    {"name": "T_Speed", "base": "REAL"},
    {"name": "ST_Motor", "members": [
      {"name": "on", "type": "BOOL"},
      {"name": "speed", "type": "T_Speed", "comment": "m/s"},
      {"name": "state", "type": "E_State"}
    ]},
    {"name": "U_Raw", "union": true, "members": [{"name": "whole", "type": "DWORD"}, {"name": "real", "type": "REAL"}]}
  ],
  "symbols": [
    {"name": "Main.speed", "type": "REAL", "value": 21.5, "writable": true, "comment": "m/s"},
    {"name": "Main.motor", "type": "ST_Motor", "value": {"on": true, "speed": 21.5, "state": "Running"}, "writable": true},
    {"name": "Main.motors", "type": "ARRAY [1..2] OF ST_Motor"},
    {"name": "Main.raw", "type": "U_Raw", "value": {"real": 1.5}},
    {"name": "Main.v", "type": "VARIANT", "variantType": "INT", "value": 5, "writable": true},
    {"name": "Main.other", "type": "FB_Unknown", "hex": "0100000000002c42"}
  ],
  "areas": [
    {"area": "input", "size": 16, "hex": "0102"},
    {"area": "output", "size": 16, "writable": true}
  ]
}
```

- Every key is optional; an unknown key is an error.
- `value` is JSON, or the text that `adsctl write` takes. `hex` is the bytes of a symbol of any type, also one that is not declared, and sets its size. A symbol has one of them, or none.
- A type has `members` (a structure), `values` (an enumeration, of `INT` unless it has a `base`), or only a `base` (an alias). The order of the types has no meaning.
- Each member is aligned to its size, up to 8 bytes, and a structure to its largest member, as TwinCAT 3 does by default. With `union`, all members begin at the same byte, and `value` names one that is as long as the union. For another one, give the bytes in `hex`. There is no way to declare another alignment or a function block.
- `POINTER TO` and `REFERENCE TO` a type need no declaration and have 8 bytes. `"pointsTo": "Main.x"` in an entry of `symbols` makes one point to a symbol or a part of one: clients then read the target as `Main.p^`, or by the name of the reference. With a project, such an entry has no `type`.
- `variantType` is the type of the value of a `VARIANT`, with `[]` for a list. It needs a `value`, which for a text can be `""`. Without both, the `VARIANT` is empty. So is one in a structure, until an entry with its name, such as `Main.motor.v`, gives it a `variantType` and a `value`, without a `type`. A device has at most 100000 of them in structures and arrays, and at most 1000000 members and elements in the structures and arrays that have one: more is refused at the start, with exit code 3, before any of them gets its value. Both are counted from the types, also through arrays in arrays, types that are arrays, and the members that a structure has from the type that it extends. The GUIDs that tell clients the type are of this simulator: each comes from the name of the type.
- `"project": {"file": "Plc.tmc", "writable": true}` is [the file of a TwinCAT project](#a-twincat-project). The path counts from the directory of the configuration file. A symbol of the project gets a value from an entry with its `name` and a `value` or `hex`, and nothing else. `types` cannot use the types of the project.
- `areas` are parts of the memory next to the symbols, which clients reach by [address](commands.md#addresses): `input`, `output`, `retain` and `data`, each with a `size` in bytes, and with the first bytes in `hex`. The symbols themselves are in the area of `%M`. Nothing links the outputs to the inputs.
- `forward` is for [devices on other machines](#devices-on-other-machines).
- `listen` is the TCP address, as `--listen`.
- `--address` and `--name` replace what the file says; `--symbol` and `--route` add to it.
- The file has at most 16 MiB.

## Several devices

A list of `devices` puts more than one behind the same TCP address, as the runtimes of one controller with ports 851 and 852:

```json
{
  "listen": "127.0.0.1:48898",
  "routes": [{"netId": "127.0.0.1.1.1", "ip": "127.0.0.1"}],
  "devices": [
    {"address": "192.0.2.10.1.1:851", "name": "PLC1", "symbols": [{"name": "Main.speed", "type": "REAL", "value": 21.5}]},
    {"address": "192.0.2.10.1.1:852", "name": "PLC2", "symbols": [{"name": "Main.speed", "type": "REAL", "value": 42}]}
  ]
}
```

- Each device has the keys `address`, `name`, `version`, `types`, `symbols` and `areas` of a single one. `address` is needed, and can be there once. At most 1000 devices.
- `listen` and `routes` stay outside the list: they are for all devices. So are `--route`, `--allow-control` and `--compat`. The other keys of a device next to `devices`, and `--address`, `--name` and `--symbol`, are errors.
- The devices share nothing else: a symbol, a type or the ADS state of one says nothing about another.
- A request for a port without a device is refused with ADS error 0x6, and for an unknown NetID with 0x7. `serve` passes on only what [`forward`](#devices-on-other-machines) says.
- With `--discovery`, the NetID, name and version are those of the first device.

The output with `--format json` is in [json-output.md](json-output.md#serve).
