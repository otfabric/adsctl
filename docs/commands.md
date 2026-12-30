# Commands

- [Flags of every command](#flags-of-every-command)
- [Flags of the commands that connect](#flags-of-the-commands-that-connect)
- [On the machine of the router](#on-the-machine-of-the-router)
- [Secure ADS](#secure-ads), [ADS over MQTT](#ads-over-mqtt), [ADS over a serial line](#ads-over-a-serial-line)
- [info](#info), [state](#state), [control](#control)
- [symbols](#symbols), [memory](#memory), [read](#read), [write](#write), [watch](#watch)
- [sum read](#sum-read), [sum write](#sum-write)
- [methods](#methods), [call](#call)
- [discover](#discover), [fingerprint](#fingerprint), [doctor](#doctor)
- [route list](#route-list), [route add](#route-add), [route remove](#route-remove), [route enable and disable](#route-enable-and-route-disable), [route add-with-password](#route-add-with-password), [route add-secure](#route-add-secure)
- [file list](#file-list), [file find](#file-find), [file read](#file-read), [file write](#file-write), [file append](#file-append), [file rename](#file-rename), [file delete](#file-delete)
- [snapshot save](#snapshot-save), [snapshot inspect](#snapshot-inspect), [snapshot diff](#snapshot-diff), [snapshot validate](#snapshot-validate), [snapshot restore](#snapshot-restore)
- [project backup](#project-backup), [project inspect](#project-inspect), [project diff](#project-diff), [project validate](#project-validate), [project restore](#project-restore)
- [system state](#system-state), [system description](#system-description), [system restart](#system-restart), [system info](#system-info), [system set-time](#system-set-time), [system shared-cores](#system-shared-cores), [system start-program](#system-start-program), [system shutdown](#system-shutdown)
- [registry list](#registry-list), [registry read](#registry-read), [registry write](#registry-write), [registry delete](#registry-delete), [registry export](#registry-export), [registry import](#registry-import)
- [diagnosis list](#diagnosis-list), [diagnosis read](#diagnosis-read), [diagnosis write](#diagnosis-write)
- [realtime status](#realtime-status), [realtime task](#realtime-task), [realtime reset-latency](#realtime-reset-latency), [realtime reset-exceeded](#realtime-reset-exceeded)
- [router status](#router-status), [router ports](#router-ports), [router pci](#router-pci)
- [license list](#license-list), [license system](#license-system)
- [log watch](#log-watch), [log write](#log-write)
- [ethercat masters](#ethercat-masters), [ethercat slaves](#ethercat-slaves), [ethercat state](#ethercat-state), [ethercat set-state](#ethercat-set-state), [ethercat errors](#ethercat-errors), [ethercat frames](#ethercat-frames), [ethercat clocks](#ethercat-clocks), [ethercat datagram](#ethercat-datagram), [ethercat coe list](#ethercat-coe-list), [ethercat coe read](#ethercat-coe-read), [ethercat coe write](#ethercat-coe-write), [ethercat soe read](#ethercat-soe-read), [ethercat soe write](#ethercat-soe-write)
- [capture summary](#capture-summary), [capture list](#capture-list)
- [axis list](#axis-list), [axis status](#axis-status), [axis watch](#axis-watch), [axis reset](#axis-reset), [axis stop](#axis-stop)
- [request](#request)
- [serve](#serve)
- [generate go](#generate-go)
- [version](#version), [completion](#completion)
- [Where each command is shown](#where-each-command-is-shown)
- [Recipes](#recipes)

## Flags of every command

| Flag | Default | Meaning |
|---|---|---|
| `--format` | `text`, or `ADSCTL_FORMAT` | `text` or `json` ([json-output.md](json-output.md)) |
| `--timeout` | `5s` | Time limit of connecting and of each request |
| `-v`, `--verbose` | off | Logs connections to stderr |
| `-q`, `--quiet` | off | No warnings and no log on stderr; an error is still printed |

## Flags of the commands that connect

Every command that connects to a device has these flags, with these exceptions. `discover`, `fingerprint`, `doctor`, `route add-with-password`, `route add-secure` and `serve` reach a device in their own way, as their sections say. `capture`, `snapshot inspect`, `snapshot diff`, `project inspect`, `project diff`, `version` and `completion` need no device.

| Flag | Default | Meaning |
|---|---|---|
| `-H`, `--host` | `ADSCTL_HOST` | TCP address of the AMS router, port 48898 when it has none, or 8016 with [Secure ADS](#secure-ads) |
| `-t`, `--target` | `ADSCTL_TARGET` | AMS address of the device, `NetID[:port]`, port 851 when it has none. The commands for a service of the system do not use the port: `route`, `file`, `project`, `system`, `registry` and `diagnosis` go to port 10000, the system service, and those from [system info](#system-info) on to the port of their own service |
| `--source` | `ADSCTL_SOURCE`, else the local IPv4 address with `.1.1` | AMS address of adsctl, port 33000 when it has none. Needed on an IPv6 connection |
| `--local-router` | off | The [router of this machine](#on-the-machine-of-the-router) in place of `--host` and `--source` |
| `--compat` | none | `dotnet-notification-length`: accept the notifications of the .NET server of Beckhoff, whose length field is 4 too small. Only `watch` needs it |
| `--utf8-strings` | off | Take every `STRING` for UTF-8. For a PLC project with that setting on a device that does not say so: `adsctl info` shows what it says |
| `--single-requests` | off | Send a request for each item in place of an ADS sum command: for `sum read`, `sum write`, `write --members` and `snapshot` on a device without sum commands. Never done without the flag |

Numbers are decimal, or hexadecimal with `0x`. A leading zero has no meaning: `010` is ten.

## On the machine of the router

Where TwinCAT runs on the same machine, adsctl can be one of its programs: it asks the router for an AMS port and needs no route.

```sh
adsctl info --local-router -t 192.0.2.10.1.1
```

- The router is the Unix socket of TwinCAT/BSD or Beckhoff RT Linux when there is one, and otherwise 127.0.0.1:48898. For another place, write the address after an equals sign: `--local-router=127.0.0.1:48900`, or `--local-router=unix:/path`.
- `--target` can also be another device to which that router has a route.
- `ADSCTL_HOST` and `ADSCTL_SOURCE` are not used then. The flags `--host` and `--source` are an error, and so is everything for TLS.
- It was tested with the router of Beckhoff's .NET packages, and with no TwinCAT router.

## Secure ADS

With `--tls-cert`, the same commands use ADS in TLS on port 8016. It was tested with Beckhoff's .NET router and AdsLib, and not with a TwinCAT router. Try it with your router before you rely on it.

| Flag | Default | Meaning |
|---|---|---|
| `--tls-cert` | `ADSCTL_TLS_CERT` | PEM file with the certificate of adsctl. It turns TLS on |
| `--tls-key` | `ADSCTL_TLS_KEY` | PEM file with its key, without a password, when it is not in the same file |
| `--tls-fingerprint` | `ADSCTL_TLS_FINGERPRINT` | SHA-256 fingerprint of the certificate of the router: 64 hex digits, also with colons. Repeatable, or with commas, for the time in which the router gets another one |
| `--tls-ca` | `ADSCTL_TLS_CA` | PEM file with the CA that signed the certificate of the router. Those of the operating system are not used |
| `--tls-name` | the name or address in `--host` | With `--tls-ca`: the name that the certificate has to have |
| `--tls-allow-legacy-common-name` | off | With `--tls-ca`: take the common name of a certificate that has no alternative names, as in the examples of Beckhoff. Not when the CA is limited to some names |
| `--tls13-only` | off | Refuse TLS 1.2 |

- Say how to know the router: `--tls-fingerprint` or `--tls-ca`, one of them. Nothing turns the check off, and a certificate is never trusted because it is the first. Read the fingerprint on the device itself: `adsctl discover` shows one too, but anybody can answer that.
- Each of these flags that you give, and each of these variables that is set, asks for TLS. Without `--tls-cert`, or with an empty value, such as a shell variable that is not set in `--tls-cert="$CERT"`, the command ends with exit code 2 and sends nothing. adsctl never goes back to ADS without TLS. To use ADS without it, leave them all out, and `unset` the variables.
- The router also has to trust the certificate of adsctl, and to have a route for the AMS NetID in `--source`.
- **A TwinCAT 3.1.4026 router with its default settings is expected to refuse the connection**: `tls_no_common_version`. According to [Beckhoff](https://www.nuget.org/packages/Beckhoff.TwinCAT.Ads.TcpRouter/8.0.123), TwinCAT has TLS 1.2 by default and accepts only two cipher suites with it, which Go does not have. This was not tried with a TwinCAT router. Set it to TLS 1.3 in `StaticRoutes.xml`, as [go-ads](https://github.com/otfabric/go-ads/blob/main/LIMITATIONS.md#secure-ads) shows, and use `--tls13-only`.
- `adsctl info` shows the version of TLS, and the NetID and the fingerprint of the router.
- [`route add-secure`](#route-add-secure) adds the route for your certificate.
- `discover` and `route add-with-password` use UDP, which has no TLS.

## ADS over MQTT

With `--mqtt` and `--mqtt-network`, the same commands reach a device through an MQTT broker, as TwinCAT 3 can. It was tested with Mosquitto, the MQTT router of Beckhoff's .NET packages and the client aioads, and not with a TwinCAT device.

```sh
adsctl read Main.speed --mqtt broker.example --mqtt-network Line1 --mqtt-ca ca.pem --source 192.0.2.30.1.1 -t 192.0.2.10.1.1
```

| Flag | Default | Meaning |
|---|---|---|
| `--mqtt` | `ADSCTL_MQTT` | Address of the broker, port 8883 when it has none, or 1883 with `--mqtt-insecure-plain` |
| `--mqtt-network` | `ADSCTL_MQTT_NETWORK` | Name of the network, with which all topics begin |
| `--mqtt-ca` | `ADSCTL_MQTT_CA` | PEM file with the CA that signed the certificate of the broker. Those of the operating system are not used |
| `--mqtt-name` | the name or address in `--mqtt` | The name that this certificate has to have |
| `--mqtt-cert`, `--mqtt-key` | `ADSCTL_MQTT_CERT`, `ADSCTL_MQTT_KEY` | PEM files with a certificate for the broker, when it wants one. The key can be in the first file |
| `--mqtt-user`, `--mqtt-password-file` | `ADSCTL_MQTT_USER`, `ADSCTL_MQTT_PASSWORD_FILE` | Login at the broker. The password is the first line of the file |
| `--mqtt-client-id` | random | MQTT client ID. A broker ends the connection of whoever has the same one |
| `--mqtt-no-retain` | off | Leave no document at the broker that says that this station exists |
| `--mqtt-insecure-plain` | off | No TLS: everybody on the way can read and change the login and all values |

- **The broker decides who is who.** A login or a certificate proves something to the broker only. Whoever may publish to the topics of the network can use any AMS NetID, also that of a device or yours. Give each station rights to its own topics only.
- `--source` is needed, and has to be a NetID that nobody else on this network has. `--host`, `--local-router` and the flags of Secure ADS are other ways, so they do not go with `--mqtt`. On the command line, `--host` wins over the variables.
- The device has to let your NetID in. For a new station, TwinCAT can take some seconds.
- The variables are for the commands that reach a device, not for `discover` and `serve`. They count only when a broker is used, and a flag wins over its variable. No flag and no variable takes the password itself: `ADSCTL_MQTT_PASSWORD_FILE` names the file. A message about a file names the flag or the variable and the file, and never what is in it.
- **MQTT does not confirm that a message arrived.** A request without an answer ends with `--timeout`, and a write then has the outcome `unknown`: look before you repeat it. adsctl repeats nothing.
- adsctl says at the broker that it is there while it runs, and that it is gone at the end. Its name there is `adsctl`.
- [`discover --mqtt`](#discover) lists the stations of a network. [`serve --mqtt`](serve.md#at-an-mqtt-broker) puts a simulated device there. `doctor`, `fingerprint` and the first `route` commands do not use a broker.

## ADS over a serial line

With `--serial`, the same commands reach a device over a serial line, with the frames that Beckhoff publishes for it. No other implementation with these frames is known, so it was tested with go-ads at both ends, and not with a TwinCAT device.

```sh
adsctl state --serial /dev/ttyUSB0 --serial-baud 115200 --source 192.0.2.30.1.1 -t 192.0.2.10.1.1
```

| Flag | Default | Meaning |
|---|---|---|
| `--serial` | | The port, such as `/dev/ttyUSB0`, `/dev/cu.usbserial-1` or `COM3` |
| `--serial-baud` | `9600` | Speed of the line |
| `--serial-format` | `8N1` | 8 data bits, parity `N`, `E` or `O`, and 1 or 2 stop bits. All of it as at the other end |
| `--serial-address`, `--serial-peer` | `0` | Addresses of adsctl and of the device on the line, from 0 to 255, when it has more than two devices |

- `--source` is needed. `--host`, `--local-router`, `--mqtt` and the flags of Secure ADS are other ways, so they do not go with `--serial`. The variables for the host and the broker are not used then.
- **A request or an answer has 223 bytes at most.** Beckhoff does not publish how longer ones are divided. Symbols and types are read one by one, which takes time, and a longer value is an error: read parts of it.
- **Each frame is sent once.** Without a confirmation in time the connection ends, and a write then has the outcome `unknown`: look before you repeat it.
- The line has no login: whoever is on it can do what adsctl can.
- `doctor`, `discover`, `fingerprint`, the first `route` commands and `serve` do not use a serial line.

## info

`adsctl info` reads the name, version and state of the device. It also shows how the device is reached: the router, the AMS address adsctl uses for itself (the one the device needs a route to), and how long the state request took. When the device tells, also how the PLC program stores a `STRING`, Latin-1 or UTF-8, and the code page of names.

## state

`adsctl state` reads the ADS state, such as `Run`, `Stop` or `Config`, and the device state, a number whose meaning the device defines.

With `--watch` it prints the state of now and then each other one, with the time of the device:

```text
2026-12-27T13:10:41.1Z Run (device state 0)
2026-12-27T13:12:03.4Z Stop (device state 0)
```

| Flag | Meaning |
|---|---|
| `--is` | Exit code 1 when the device has another state than this one: a name or a number, repeatable |
| `--wait` | With `--is`, how long to wait for the state. Exit code 5 when the time is over |
| `--watch` | Print each change of the state, until Ctrl-C |
| `--count` | End after this many states |
| `--duration` | End after this time |

- `--wait` asks twice a second. It goes on when the device does not answer, ends the connection, or has no such port yet, as while TwinCAT starts, and connects again. It ends at once with an error that waiting does not change, such as a wrong certificate. So a wrong address looks like a device that is away: the error at the end has the last one.
- `--wait` only reads. A device that was just asked to restart may still answer with the state before: `system restart` waits for the new start itself.
- The device looks every 100 ms: a state that ends sooner can be missed.
- Beckhoff documents this for a PLC. The system service, a router and an EtherCAT master refuse it or send nothing.
- A lost connection ends the command with exit code 4, when the network says so. A device that only goes silent looks the same as one whose state does not change.
- With `--count`, ending before that many states is an error: 5 after `--duration`, 130 after Ctrl-C.

## control

`adsctl control run|stop|reset|config|reconfig|<number> --yes` sends a WriteControl request. **It can stop a machine.** The answer says that the device accepted the request, not that it has reached the state: wait for it with `adsctl state --is run --wait 1m`. The output names the state that was requested.

`--device-state` sets the device state that goes with it, 0 by default. In TwinCAT, the PLC runtime (port 851) takes `run`, `stop` and `reset`, and the system service (port 10000) takes `reset` and `reconfig`.

A number, such as `control 10`, is sent as it is, also one without a name. Beckhoff documents what a few states do: what a device does with another one is up to the device, and it may accept it without doing anything.

## symbols

`adsctl symbols [text or pattern]` lists name, type, size, index group, index offset, flags (`read-only`, `persistent`) and comment. A device need not flag everything that it refuses to write. With a text, only the symbols that have it in their name; upper and lower case are the same.

With `*` or `?`, it is a pattern for the whole name, and finds members of structures and elements of arrays too. Quote it, so that the shell leaves it alone:

| Pattern | Finds |
|---|---|
| `'Main.*.speed'` | The member `speed` of every structure in `Main` |
| `'Main.motor?'` | `Main.motor1`, and not `Main.motor12` |
| `'Main.list[*]'` | The elements of an array. They come only with brackets in the pattern |
| `'Main.**'` | Everything below `Main`, at any depth |

`*` is any text and `?` one character, both without a dot; `**` is any number of names. For a pattern adsctl reads the type table of the device, and without one the command fails.

## memory

`adsctl memory` asks a PLC runtime how many bytes its memory areas have: the memory of `%M`, the inputs `%I` and outputs `%Q` of the process image, the retain data and the data of the program.

- Not every device tells each of them. The error is in its row then, and the exit code is 7. When the device tells none, the command ends with that error.
- The size is the end of what an [address](#addresses) can reach, not what the program uses.

## read

`adsctl read name...` reads symbols by name. `adsctl read --group 0x4020 --offset 0 --type INT` reads a value by its address.

- Elementary types (`BOOL`, the integers, `REAL`, `LREAL`), `STRING` and `WSTRING` are decoded. A `STRING` is UTF-8 when its declaration has the attribute `TcEncoding` with that value, or when the PLC project has that setting and the device says so; otherwise it is Latin-1. For text that is not ASCII adsctl asks the device once. When the device does not say clearly which, text that is not ASCII is shown as bytes in hex. A string is shown in quotes, with control characters escaped.
- A structure or an array is printed as JSON on one line, with its members in the order of the device: `{"on": true, "speed": 21.5, "state": "Running"}`. You can change that text and give it to [`write`](#write).
- A date or a time is printed as the literal of a PLC program: `T#1h30m`, `TOD#15:36:55`, `D#2026-12-31`, `DT#2026-12-31-15:36:55`, and the same with `LTIME#`, `LTOD#`, `LDATE#` and `LDT#`. ADS sends no time zone: it is what the clock of the device shows. What does not fit is printed as the number the device keeps, such as a `DATE` that is not at midnight ([LIMITATIONS.md](../LIMITATIONS.md)).
- An enumeration is printed as the name of its value, or as the number when it has no name. An alias or a subrange is printed as what it stands for, and a pointer as its address.
- A part has a name of its own: `Main.motor.speed`, `Main.list[3]`. `'Main.list[1..4]'` stands for four elements, here and in `sum read` and `watch`: at most 1000, and with one dimension only.
- A `VARIANT` is printed as the value it has now, with its type: `Main.v = 5 (VARIANT of INT)`, `[1, 2] (VARIANT of INT[])` for several, or `empty`. Its bytes are only an address. When the device gives no such value, or does not describe its type, a warning says so and you get those bytes. In JSON, `hex` has the bytes that the device sent for what is shown: the value or the symbol. A `VARIANT` in a structure is shown the same way, as `{"variantType": "INT", "value": 5}`, or `null` when it is empty. `sum read` always shows the bytes of the symbol, and so does `watch` when the device takes a subscription to them: `adsctl serve` does not.
- `'Main.list.items[]'` stands for the elements in use of an array whose length another variable has, as the attribute `TcArrayLengthIs` in its declaration says. Another array is an error. Also for `sum read`.
- Of a type that the device does not describe you get the bytes in hex.
- TwinCAT 2.11 calls an `INT` `INT16` in its symbol table. adsctl takes it for `INT` and shows that name, when the type table of the device has no type `INT16`: a program can have one of its own. Without a usable table you get the bytes, and `write` and `sum write` write nothing. `symbols` shows the name that the device gives.
- A value that takes more than 16 MiB as JSON is shown as bytes in hex, with a warning. That takes long member names in a large array.
- For the first symbol that is not elementary, and for a `STRING` in a structure, adsctl reads the type table of the device: a few more requests, and on a large PLC program megabytes. Without a usable table, a warning says so and you get bytes. When the symbol version of the device changes meanwhile, the command ends with an error and prints no values. An online change does not change that version ([LIMITATIONS.md](../LIMITATIONS.md)).
- When the device refuses some of the symbols, the others are still printed and the exit code is 7. When it refuses all, the exit code is that of the first.
- The symbols are read one after the other, so the values are not from one PLC cycle.

| Flag | Meaning |
|---|---|
| `-g`, `--group` and `-o`, `--offset` | Index group and offset, instead of a name |
| `--type` | Type of the value there, such as `INT` or `STRING(80)` |
| `-l`, `--length` | Bytes to read at most, instead of `--type`; shown in hex |

A read by index group and offset is not always without effect: a device can define index groups where reading does something, such as clearing a buffer. The maker of the device documents them. Reading a symbol by name has no such effect.

### Addresses

`read`, `write`, `watch`, `sum read` and `sum write` take an address of the PLC in place of a name:

| Address | Is |
|---|---|
| `%MB10`, `%IB10`, `%QB10` | Byte 10 of the memory, the inputs or the outputs, as `BYTE` |
| `%MW10`, `%MD10`, `%ML10` | 2, 4 or 8 bytes from byte 10, as `WORD`, `DWORD` or `LWORD` |
| `%MX10.7`, `%IX10.7`, `%QX10.7` | Bit 7 of byte 10, as `BOOL` |
| `%MD4:REAL` | The same bytes as another elementary type of that size |

- The number is always that of a byte, as in TwinCAT 3: `%MW10` and `%MB10` begin at the same byte.
- **Nothing checks which variable is there.** After a change of the program it can be another one, and adsctl does not notice. So `--require-online-change-detection`, `--reconnect` and `--fail-on-gap` need names.
- An output that you write is written again by the PLC program in its next cycle, when the program sets it.

## write

`adsctl write name value --yes` reads the type of the symbol, converts the value and writes it.

| Type | Value |
|---|---|
| `BOOL` | `true`, `1`, `on`, `false`, `0`, `off` |
| Integers | Decimal or `0x`; it has to fit the type |
| `REAL`, `LREAL` | Decimal, such as `21.5` or `1e-3`. `REAL` takes the nearest value it has |
| `STRING(n)` | The text itself, at most n bytes: Latin-1 (ISO 8859-1), which has no euro sign, or UTF-8, as [`read`](#read) takes it. Text that is not ASCII is refused when the device does not say clearly which |
| `TIME`, `LTIME` | `T#1h30m` or `1h30m`: whole numbers of `d`, `h`, `m`, `s`, `ms`, and for `LTIME` `us` and `ns`, in this order. Only the first can be more than fits in the unit above it: `90m`, not `1h90m` |
| `TOD`, `LTOD` | `TOD#15:36:55.5` or `15:36:55.5`; without the prefix also `15:36` |
| `DATE`, `LDATE` | `D#2026-12-31` or `2026-12-31` |
| `DT`, `LDT` | `DT#2026-12-31-15:36:55` or `2026-12-31-15:36:55`; without the prefix also with a space or a `T` before the time, and without seconds. No time zone: it is what the clock of the device shows |
| Any date or time | The number the device keeps, such as milliseconds for `TIME` |
| Subrange, such as `INT (1..5)` | A number within the bounds |
| `WSTRING(n)` | The text itself, at most n UTF-16 code units |
| Enumeration | The name of a value, or a number |
| Structure | JSON with every member: `'{"on": true, "speed": 21.5, "state": "Running"}'` |
| Array | JSON with every element: `'[1, 2, 3]'`, and `'[[1, 2], [3, 4]]'` for two dimensions |
| Any type | With `--hex`: the bytes of the symbol, all of them, little-endian |

`adsctl write 21.5 --group 0x4020 --offset 4 --type REAL --yes` writes by address, with `--type` or `--hex`. **Nothing checks that such a value fits the variable that is there**: a wrong offset or type overwrites something else. Use the name when there is one.

A negative value looks like a flag. Put `--` in front of the arguments: `adsctl write --yes -- Main.offset -5`.

A value that does not fit is refused before anything is written.

For a structure or an array:

- **All of it is written.** If you read a structure, change a member and write it back, you also write the other members, which the PLC may have changed in between. To change one member, write that: `adsctl write Main.motor.speed 21.5 --yes`.
- A missing, unknown or repeated member is an error, and so is a missing element.
- **A union is JSON with one of its members**, and that member has to be as long as the union. A shorter one is refused, since it would leave the other bytes open: write it by its own name, as in `Main.u.b`, or with `--members`.
- adsctl refuses pointers, references, function blocks, and structures with bytes that no member explains: writing those could damage the running program. Write the members, with `--members`.
- **A symbol that the device flags as an address is refused as well**, by `write` and `sum write`, also when its type is only `ULINT`: `unsupported_type`, exit code 8, and nothing is sent. `--hex` still writes its bytes.
- **For a name, adsctl looks for a change of the PLC program**: see [below](#online-changes).
- By index group and offset, `--type` takes elementary types and strings only: give a structure as bytes with `--hex`.

### Some members of a structure

`adsctl write Main.motor '{"speed": 21.5, "after": "T#5s"}' --members --yes` writes the members that the JSON names, and leaves the others alone. Members of members are written one by one too, and so are the elements of an array of structures. An array of plain values is written as a whole.

- Every value is converted first. When one is wrong, nothing is written.
- It is one [sum write](#sum-write) with a name for each member, so **it is not atomic**, and each member has an outcome of its own. The exit code is 7 when any was not accepted. It writes by handle, and not to a device without handles.
- A union takes one member.

### The value of a VARIANT

`adsctl write Main.v 21.5 --type LREAL --yes` gives a `VARIANT` a value and the type that it then has. For several values, the type ends with brackets and the value is a JSON list: `adsctl write Main.v '[1, 2, 3]' --type 'INT[]' --yes`.

- The device has to describe the type with a GUID.
- adsctl does not empty a `VARIANT`.
- In JSON, `hex` has the bytes of the value. It is not there for a text that is stored differently in a program with UTF-8: how the device stores it is asked twice, for the output and for the write.
- adsctl was tested with devices made with go-ads only.

### An address in a pointer

`adsctl write Main.p 0x1F40 --pointer --yes` writes a number into a variable that is a pointer. **A wrong address can crash the PLC program or damage its data**, and nothing can check one. Without the flag, adsctl refuses such a variable. The JSON of the result has the address in `value` and no `hex`, since adsctl does not know for sure how many bytes the write had.

### Online changes

`write` and `sum write` ask for the revision of the PLC program before they open the symbols of a command, and once more right before they write. The revision is the symbol version of the device and, with TwinCAT 3, its count of online changes and the time the program was compiled. When it changed, nothing is written: `stale_types`, exit code 6, outcome `not_sent`.

**This is best effort, and no transaction.** It does not protect against every online change:

- A change after the second look and before the device carries out the write is not noticed. The look itself is a series of requests, not a snapshot.
- A device without the counter, such as TwinCAT 2, does not tell about online changes. adsctl then warns on stderr and writes all the same, and the result has `"onlineChangeDetection": false`.
- By index group and offset nothing is checked, because no name tells which variable is meant.

| Flag | Meaning |
|---|---|
| `--require-online-change-detection` | Write nothing when the device does not tell about online changes: `no_online_change_detection`, exit code 8. For names only |

| The device | Default | With the flag |
|---|---|---|
| Has the counter, and the program did not change | Writes | Writes |
| Shows that the program changed | Refuses | Refuses |
| Does not have the counter | Warns and writes | Refuses |
| Does not have a symbol version: it answers the first request for it with ADS error 0x701 or 0x702 | Warns and writes | Refuses |
| Does not permit access to its revision (ADS error 0x704) | Refuses | Refuses |
| Gives any other error, an invalid answer or none, at any point of a look | Refuses | Refuses |

The first revision counts for the whole command: the one of the type table is compared with it too, and so is the last one when `--allow-unverified-addresses` leads to addresses. A structure, an array or an enumeration needs the type table, which cannot be read from a device without a symbol version.

The two looks cost up to 17 small requests. `sum write` looks twice more when it reads the type table, up to 33 in all. `write` does so four times more, up to 49, because it also looks before and after it opens the symbol for the types.

## watch

`adsctl watch name...` subscribes to symbols, or to [addresses](#addresses), and prints a line for each sample, until Ctrl-C.

| Flag | Default | Meaning |
|---|---|---|
| `--cycle` | `100ms` | How often the device looks at the value |
| `--max-delay` | `0` | How long the device may collect samples before it sends them |
| `--cyclic` | off | A sample every cycle, not only when the value changed |
| `--count` | no limit | End after this many samples, of all symbols together |
| `--duration` | no limit | End after this time |
| `--reconnect` | off | [Connect again](#watch-after-a-lost-connection) when the connection is lost, and print a gap for each symbol |
| `--reconnect-min-wait` | `1s` | Wait before the first attempt to connect again. It doubles after each that fails, and has some randomness. With `--reconnect` only |
| `--reconnect-max-wait` | `30s` | Longest wait between two attempts. With `--reconnect` only |
| `--fail-on-gap` | off | End with exit code 7 at the first gap, when samples may be missing |
| `--fail-on-overflow` | off | End with exit code 7 at the first lost sample, for when every sample matters, also when `--count`, `--duration` or Ctrl-C ends the watch at that moment. Samples that were still waiting are not printed |

- The time is that of the device. A change that comes and goes within a cycle is not seen.
- When adsctl cannot keep up, the oldest samples of a symbol are dropped and its next line ends with `[n lost]`.
- With `--count`, ending before that many samples is an error: 5 after `--duration`, 130 after Ctrl-C. Without it, both are a normal end.
- Structures, arrays and enumerations are printed as [`read`](#read) does. Such a sample, and one of an `INT16` of TwinCAT 2, makes adsctl ask the device, once a second at most, for the [revision of the program](#online-changes). When it changed, the command ends with exit code 6 (`stale_types`). In the second before that, a value can be under the name of another member, and for as long as you watch when the device does not count online changes.
- A lost connection ends the command with exit code 4, unless you give `--reconnect` or `--fail-on-gap`.
- At the end, a line on stderr counts the samples printed, the samples lost by adsctl, the malformed frames, and the frames accepted because of `--compat`; a warning names each symbol with losses, also when no sample followed them. With `--format json` it is a `summary` record on stdout. A device can also leave out samples of its own; ADS does not report those.

### Watch after a lost connection

With `--reconnect`, a lost connection does not end the command. adsctl connects again and subscribes again, and each symbol has a line with its gap before its next sample:

```text
2026-12-26T19:06:41.1Z Main.speed = 21.5 (REAL)
2026-12-26T19:06:43.7Z Main.speed: gap, samples may be missing since 2026-12-26T19:06:41.1Z: ads: connection lost: EOF
2026-12-26T19:06:44.9Z Main.speed = 23 (REAL)
```

- The time of a gap is when adsctl noticed it, by the clock of this machine. `since` is the time of the last sample, by the device.
- A device can also end a subscription while the connection stays, as when a PLC program is downloaded. That is a gap too, with the reason that the device ended it.
- The first connection has to work, and every symbol has to be there: a wrong address or name ends the command at once.
- Afterwards it ends when a symbol is gone (exit code 6), or when its type is not described as before (`stale_types`, 6): another size, member or name of an enumeration, or no description at all. A value is never shown with the types of another program as far as the device tells.
- Samples that arrived before a gap, and whose types can no longer be checked, are not shown. The summary counts them as not shown, apart from the lost ones. The last of them waits for `--timeout`: when the types can be checked by then, it is shown, and otherwise the command ends, as with `stale_types` after a change of the program without a gap. It does not take another sample for that.
- `--count` counts samples of all connections, and no gaps. `--duration` goes on while there is no connection. Both, and Ctrl-C, end the command as without `--reconnect`; the summary then says for which symbols no sample came after the last gap.
- `--fail-on-overflow` is about samples that adsctl received and had to drop, and `--fail-on-gap` about those it may never have received. With `--reconnect` it counts the losses of all connections. Give both when every sample matters. `--fail-on-gap` needs no `--reconnect`, and with it adsctl does not connect again.
- The summary has the sum over all connections, and the losses of each symbol, also those right before a gap or the end.
- A connection that breaks without a word, such as a pulled cable, is noticed only after some minutes, by the keep-alive of the operating system. Until then `watch` prints nothing, as when no value changes. With `--cyclic` you can tell the two apart.
- Nothing is written to the device on the way, and no other request is repeated.
- Two commands with `--reconnect` from one machine to one router can take the connection from each other for ever ([troubleshooting](troubleshooting.md#the-connection-breaks-when-another-tool-runs)).

## sum read

`adsctl sum read item...` reads several values with one request, the ADS sum command 0xF080. An item is one of:

| Item | Reads |
|---|---|
| `Main.counter` | A symbol, with its type |
| `%MW10`, `%MD4:REAL` | An [address](#addresses) |
| `0x4020:8:REAL` | `<group>:<offset>:<type>` |
| `0x4020:8:4` | `<group>:<offset>:<length>`: bytes, in hex |

- adsctl looks up each name first, with a request of its own, and twice when one of them needs the type table. When one of them needs the type table and the [revision of the program](#online-changes) changed meanwhile, the command ends with an error.
- Every item is printed, also when it failed. The exit code is 7 when any failed, and when all did.
- A device can have no sum commands: exit code 8. With `--single-requests` adsctl sends a request for each item, so the values are further apart in time. Some devices answer for all items with the error of one: `adsctl read` shows which.
- A sum command has at most 500 items.
- ADS does not say how many bytes the device had for an item. Ask for the size of the variable.

## sum write

`adsctl sum write item=value... --yes` writes several values with one request (0xF081). An item is a name, an [address](#addresses) or `<group>:<offset>:<type>`, and the values are those of [`write`](#write), also structures and enumerations for a name. With `--hex` all values are bytes, and a place is `<group>:<offset>`. One command takes names or places, and an address is a place.

| Flag | Meaning |
|---|---|
| `--allow-unverified-addresses` | When the device has no handles, write names to the addresses of their symbols |
| `--require-online-change-detection` | Write nothing when the device does not tell about [online changes](#online-changes). For names only |

- **It is not atomic.** The device writes what it can, and an item that fails does not undo the others.
- **Every item has an outcome**: `accepted`, `refused` or `unknown` ([exitcodes.md](exitcodes.md#did-the-write-happen)). The last line counts them. The exit code is 7 when any item was not accepted.
- **An error of the whole request is about every item.** After a timeout the outcome is `unknown`: the device may have written all of them, some or none. Read them before you repeat it.
- adsctl gets a handle for every name and converts all values first. When one is wrong, nothing is written.
- **Names are written by handle**, with the values of elementary types, structures and `--hex` alike. A device can refuse a handle that became invalid when the PLC program changed (ADS error 0x711): that item is `refused`, and the others are written all the same. Run the command again for that item; adsctl does not repeat it.
- **A handle does not protect the layout of a structure.** An online change can move its members. So adsctl looks for a change of the program before it opens the symbols and right before it writes, for every name, and writes nothing when it finds one. That is [best effort](#online-changes): do not write structures while someone changes the program.
- **A device without handles is an error**, `no_handles` with exit code 8, and nothing is written. It counts as such only when it refuses the handle of every symbol with ADS error 0x701 or 0x702, and gave none before. With `--allow-unverified-addresses` adsctl then warns and writes to the addresses it looks up. An address can belong to another variable after a change of the program, so use the flag only while nobody changes it. adsctl compares the symbol version before the lookup and before the write, and writes nothing when it changed, or when the device gave one only once. A device without handles has no counter that adsctl can read, so it does not tell about online changes, and with `--require-online-change-detection` nothing is written.
- **With `--single-requests`** there is no sum command. adsctl stops at the first item without an answer, also when a router says so in place of the device, or whose handle became invalid, and sends no more: those items are `not_sent`, code `skipped`, and are safe to write.
- `--allow-unverified-addresses` changes nothing else. adsctl does not go over to addresses when access is not permitted (0x704), when a handle became invalid, after a timeout, or once it has sent the write.
- `access` in the JSON output is `handle` or `address`: how the values were written, or were to be written when an error came after that was decided.
- Nothing checks that a value written to `<group>:<offset>` fits the variable that is there.

## methods

`adsctl methods instance` lists the methods that the device describes for the type of a symbol, with inputs, return value, outputs and comment. It calls nothing. The column `CALLABLE` is `yes`, or `no` with the reason. As [`call`](#call) is.

- TwinCAT describes methods that have the attribute [`TcRpcEnable`](https://infosys.beckhoff.com/content/1033/tc3_plc_intro/7145472907.html) in the PLC program. Whether that includes those that a function block inherits was not tested.
- `yes` means that adsctl can convert the inputs and the result. It does not mean that a call is safe for the machine.
- Not callable are methods with references, interfaces or pointers, except a pointer whose length another input has, and everything that the device does not describe completely.
- When a function block has many methods with very large values, adsctl does not check them all. The rest is `no: not checked`, with a warning; `call` checks the one that it calls.
- A long name or signature is complete, and moves the rest of its row. The table ends after about 4 MiB with the number of methods that are left; `--format=json` lists them all.

## call

`adsctl call instance#method input=value... --yes` calls a method once and prints its return value and outputs. **It runs code in the PLC and can move a machine.** Put the address in quotes where your shell takes `#` for a comment.

It was tested with the ADS server of Beckhoff's .NET packages and with devices made with go-ads, and not with a TwinCAT device.

| Flag | Meaning |
|---|---|
| `--yes` | Do it. Without it nothing is sent |
| `--allow-undetected-online-change` | Call also when the device has no counter of [online changes](#online-changes). Without it, nothing is called then: `no_online_change_detection`, exit code 8 |

- **Every input needs a value**, in the form that [`write`](#write) takes: a structure is JSON, an enumeration a name or a number, an array a JSON list. A `VAR_IN_OUT` is an input, and comes back as an output. A pointer whose length another input has, by the attribute `TcRpcLengthIs`, takes the bytes themselves in hex: `n=2 data=6162`. Nothing has a default. Upper and lower case are the same in names. A missing, unknown or repeated input is an error, and nothing is called.
- **A result is not an error.** When a method returns `FALSE` or an error number, the exit code is 0: look at the return value. The outcome `accepted` means that the device acknowledged the call, not that the machine did what the method is for.
- **A call is never repeated.** After an error, `outcome` says what is known ([exitcodes.md](exitcodes.md#did-the-method-run)). Unless it is `not_sent`, look at the state of the machine before you call again.
- A method that starts something should take an identifier from the caller, so that the PLC program can recognise a repetition.
- adsctl compares the [revision of the PLC program](#online-changes) before it opens the method, right before the call, and after it. When it changed before, nothing is called. When it changed after, the result is not shown, because it may not go with the types: `result_unavailable`.
- All values together have to fit 16 MiB as they are printed, the spaces of the JSON included. With more, none is shown: `result_unavailable`, and the outcome stays `accepted`.
- **That is best effort, and a call is no transaction.** After an online change between the last look and the call, the device can run the method with wrong inputs. By default adsctl refuses a device that does not tell about online changes, where `write` only warns, because wrong inputs run code.
- `--timeout` is also how long adsctl waits for the method to end. The method runs in the time left in a PLC cycle, so it should be short.

## discover

`adsctl discover` searches the networks this machine is connected to for TwinCAT devices, with a broadcast on UDP port 48899. `adsctl discover 192.0.2.10` asks one device. The answer has the NetID that `--target` needs, the TwinCAT version, the version of the operating system and the name, with the full host name and the description when the device sends them. A device answers without a route.

| Flag | Meaning |
|---|---|
| `--broadcast` | Broadcast address to search, instead of those of every network of this machine; repeatable |
| `--mqtt`, `--mqtt-network` and the other flags with `mqtt` | List the stations of a network at an [MQTT broker](#ads-over-mqtt) |

- A search waits the whole `--timeout`. Nobody answering is not an error: the list is empty, and a warning says so.
- Routers do not pass broadcasts on. For another network, give the address of the device.
- When a part of the search failed, what was found is printed and the exit code is 7.
- Nothing proves who sent an answer. Compare the NetID with the device before you change it.
- With `--mqtt`, adsctl listens for the whole `--timeout`, says nothing itself, and shows what each station said last: that it is there, or that it has gone. A station that leaves no such document at the broker is not found. The variables of the environment do not count here.

## fingerprint

`adsctl fingerprint 192.0.2.10` asks a device, on UDP port 48899, for the fingerprint of its certificate, and prints only that: what `--tls-fingerprint` takes. A device that sends none has no Secure ADS, or does not say so: exit code 8, `no_fingerprint`.

**Nothing proves who sent the answer.** Somebody in between can send the fingerprint of their own certificate. Compare it with the one that TwinCAT shows on the device before you trust it.

## doctor

`adsctl doctor 192.0.2.10` needs only the network address of a device. It asks for the AMS NetID on UDP port 48899, connects to the AMS router, and reads the state of the system service (port 10000) and of the PLC runtimes at the ports 851 and 801. It changes nothing.

It asks each port on its own, and one answer is enough for exit code 0. So a PLC is found on a device whose system service is missing, refuses the request or does not answer. For each port without a state it says which of these it is:

| `status` | Meaning |
|---|---|
| `answered` | The state of the port follows |
| `no_port` | The router says that nothing is there: ADS error 0x6, 0xD or 0x748 |
| `refused` | Not permitted: ADS error 0x704, 0x723 or 0x1E |
| `ads_error` | Any other ADS error |
| `no_answer` | The time ran out, or the router ended the connection, also a second one for this port only |
| `failed` | An answer that cannot be read |

When no port gives its state, the error has what each of them did, and the exit code is that of the one that says most.

| Flag | Meaning |
|---|---|
| `-H`, `--host` | TCP address of the AMS router, when it is not that of the device |
| `-t`, `--target` | NetID that the device has to have. With it, a device that does not answer on UDP is tried too |
| `--source` | AMS address of adsctl, or `ADSCTL_SOURCE`; the local IPv4 address with `.1.1` by default |

The flags for [Secure ADS](#secure-ads) work too. `ADSCTL_HOST` and `ADSCTL_TARGET` are not used. A missing route cannot be told apart from a router that is starting: both take the connection and do not answer.

## route list

`adsctl route list` lists the routes of a device: the clients its AMS router answers. `--target` names the device; its port is not used. The names of the flags come from the source of another implementation: Beckhoff publishes none.

## route add

`adsctl route add name netid address --yes` adds a route for another client, over ADS and without a password. The device needs a route to this machine already. With `--temporary` the route is gone after a restart of TwinCAT.

Whoever has a route can read and change the device. `accepted` means that the device took the request: read `adsctl route list` afterwards.

## route remove

`adsctl route remove name --yes` removes a route. Another project, [go-ads of RuneRoven](https://github.com/RuneRoven/go-ads/blob/ee6f3a5741a1d0be88e6045dc3a90f2f2612356d/docs/PROTOCOL.md), reports firmware that answers with success and keeps the route. That was not seen here. Read `adsctl route list` afterwards.

**Do not remove the route to your own machine** unless you mean to: adsctl does not reach the device without it. `adsctl info` shows its NetID as the source.

## route enable and route disable

`adsctl route disable broker.example --topic Line1 --yes` disables a route over MQTT that is in the configuration of a device, and `adsctl route enable broker.example --topic Line1 --yes` enables it again. Neither adds or removes one. They were not tested with a TwinCAT device.

| Flag | Meaning |
|---|---|
| `--topic` | The topic of the route, when the argument is the address of the broker. Without it, the argument is the name that the route has in the configuration |
| `--temporary` | Only until TwinCAT starts again |
| `--yes` | Agrees to the change |

**Do not disable the route that adsctl uses itself** unless you mean to: the device may then be out of reach, and even its answer lost. No request is known that reads whether a route is enabled.

## route add-with-password

`adsctl route add-with-password device --user name --insecure-send-password-in-clear --yes` adds the first route to a device, the one for this machine. It asks the device on UDP port 48899, with a user of the device who may add routes.

**The user name and password are not encrypted.** Everyone on the path to the device can read them. So it needs two flags, and sends nothing without both:

| Flag | Meaning |
|---|---|
| `--yes` | Agrees to the change |
| `--insecure-send-password-in-clear` | Agrees to send the user name and password without encryption |
| `-u`, `--user` | The user; required |
| `--password-file` | File with the password in its first line, or `ADSCTL_PASSWORD_FILE`; `-` for stdin. Without it, adsctl asks for it on the terminal |
| `--source` | NetID the route is for, or `ADSCTL_SOURCE`; the local IPv4 address with `.1.1` by default |
| `--route-address` | IP address or host name the route is for; the local IPv4 address by default |
| `--name` | Name of the route; the address by default |
| `--temporary` | The route is gone after a restart of TwinCAT |

- No flag and no environment variable takes the password itself: other users and programs of the machine could see it. `--password-file` and `ADSCTL_PASSWORD_FILE` name a file that has it. Give the file to your user only, as with `chmod 600`.
- The flag wins over the variable. A file that cannot be read, or has no password of at most 1024 bytes in its first line, not counting the end of the line, is exit code 3, and nothing is sent. The message names the flag or the variable and the file, and never what is in it.
- When stdin is a terminal, `--password-file -` asks there too, and does not show what you type.
- `--password-stdin` is another way to write `--password-file -`. It is deprecated.
- The password is sent once, to one device. adsctl refuses broadcast addresses.
- When no valid answer comes, the outcome is `unknown`. A wrong password can be answered that way: pyads and a recording of PLC4X have such an answer, as the [sources of go-ads](https://github.com/otfabric/go-ads/blob/main/docs/STANDARDS.md#discovery-and-routes) say. `adsctl info` shows whether the route works.
- [go-ads of RuneRoven](https://github.com/RuneRoven/go-ads/blob/ee6f3a5741a1d0be88e6045dc3a90f2f2612356d/docs/PROTOCOL.md) reports that TwinCAT 3.1.4026 stores the address the request came from, not `--route-address`. That was not seen here.
- Where a password in clear is not acceptable, use `route add-secure`, or add the route on the device itself.

## route add-secure

`adsctl route add-secure device -t netid --user name --tls-cert file --tls-fingerprint print --yes` logs in once at a device with [Secure ADS](#secure-ads), so that it adds a route for that certificate. After that, the other commands connect with the certificate and no password.

| Flag | Meaning |
|---|---|
| `--yes` | Agrees to the change |
| `-u`, `--user` | A user of the device who may add routes; required |
| `-t`, `--target` | NetID of the device, or `ADSCTL_TARGET`; required |
| `--password-file` | File with the password in its first line, or `ADSCTL_PASSWORD_FILE`; `-` for stdin. Without it, adsctl asks for it on the terminal |
| `--source` | NetID the route is for, or `ADSCTL_SOURCE`; the local IPv4 address with `.1.1` by default |

- adsctl compares the fingerprint before it sends the user name and the password. Read it on the device itself: a wrong one sends them to somebody else. A CA is not enough here.
- The login is sent once. Without a valid answer the outcome is `unknown`, and `adsctl info` with the same certificate shows whether there is a route.
- When the router has another NetID than `--target`, the error is `other_device` and the outcome `accepted`: the route is there.
- It was tested with devices made with go-ads only: no other server that takes a login is known.

## file list

Beckhoff does not publish the bytes of these requests, and no TwinCAT device was tested.

`adsctl file list 'C:\Recipes\*'` lists names, sizes and times (UTC). `*` stands for any characters and `?` for one, in the last part of the path only. The list is empty when nothing fits. A directory that does not exist is an error with exit code 6, except for the root of a drive: the device gives the same answer for an empty one.

For every `file` command:

- A path is that of the device. Put it in quotes, because a shell changes backslashes. Only printable ASCII can be sent, 255 characters at most.
- `--boot` makes paths relative to the boot directory of TwinCAT.
- adsctl does not confine a path: the device resolves `..` and variables such as `%TC_INSTALLPATH%`.
- `--target` names the device; its port is not used.

## file find

`adsctl file find 'C:\TwinCAT\3.1\Boot'` lists a directory with everything below it, with whole paths. `--max-depth 1` stops at what is directly in it, and `--max-depth 0` only looks whether the path exists: exit code 6 when it does not. With a separator at its end, the directory itself is not in the result, and it still has to exist.

The root of a drive has no entry itself, so end its path with a separator: `C:\`. A device gives the same answer for an empty root and for one that does not exist, so adsctl fails with exit code 6 for both.

The search always ends, also when links lead in a circle:

- `--max-entries` files and directories: 100000 by default, 1000000 at most. No more are kept in memory.
- `--max-bytes` of answers from the device: 64 MiB by default, 1 GiB at most. Answers of a directory whose list failed later count too.
- 64 directories down, or as `--max-depth` says. A path has at most 255 bytes, so 127 is the most there can be.

Entries and bytes are counted after each directory, and one directory with more than 100000 entries is reported as not listed. Each directory takes requests of its own, so the result is no snapshot.

Whatever could not be listed is reported, and never left out silently: the exit code is 7, stderr has a warning for the first ten directories, and in the JSON `complete` is false and `incomplete` has each directory with its reason:

| `code` | Why |
|---|---|
| `limit` | `--max-entries` was reached in this directory |
| `depth` | More than 64 directories down, without `--max-depth` |
| `stopped` | Not looked at, because the search stopped before: at one of the limits, or because the device does not answer |
| `path` | Its name cannot be sent, or its path is too long |
| any other | The error of the device, such as a missing right. adsctl goes on with the other directories, unless the device does not answer any more |

What a `--max-depth` of yours leaves out does not count as missing.

## file read

`adsctl file read path` writes the bytes to stdout as they are; after an error a part of them can be there. `adsctl file read path local-file` writes a local file, which gets its name only when all of the content has arrived. Only you can read it (mode 0600).

| Flag | Meaning |
|---|---|
| `--overwrite` | Replace the local file when it exists |
| `--allow-growing` | Do not compare the file before and after, for one that is written meanwhile, such as a log |

- adsctl compares size and time on the device before and after, and fails with `file_changed` when they differ. This is no snapshot: a change that leaves both as they were is not noticed.
- `--format json` needs a local file.
- Without `--overwrite`, the local file system needs hard links: that is how adsctl makes sure to replace nothing.
- With `--overwrite`, adsctl replaces a regular file only, and not a link, a directory or a device. It looks before the transfer and again right before it gives the file its name. A program that changes the local name between that look and the rename is not noticed: a link that it puts there is replaced itself, and what it points to stays as it is. Use a directory that others cannot write to.

## file write

`adsctl file write path local-file --yes` writes a whole file; with `-` the content comes from stdin. **A file in the boot directory can become the program that the device runs after its next start.**

1. adsctl writes a temporary file, `ads-…`, next to it on the device.
2. It reads that back and compares the SHA-256 with what it sent.
3. It renames it. The old file is not touched before that.

This is a verified upload in steps and no promise of an atomic replacement: what the device does in the rename is not published.

| Flag | Meaning |
|---|---|
| `--overwrite` | Replace the file when it exists. Without it, it is left alone |
| `--verify-size-only` | Compare the size and not the content: does not notice wrong bytes |

After an error, look at [what is known about the file](exitcodes.md#what-happened-to-the-file). A temporary file can be left, and the error names it.

## file append

`adsctl file append path local-file --yes` adds to the end of a file, and creates it when it does not exist. It changes the file directly: after an error, a part of the content can be in it. Afterwards adsctl reads the file, and compares its length and what was added, but not what was there before. `--verify-size-only` is as for `file write`.

## file rename

`adsctl file rename path new-path --yes` renames or moves one file. A file that has the new name is replaced only with `--overwrite`. Directories are refused. When no answer came, do not repeat it: look with `file list` which of the names is there.

## file delete

`adsctl file delete path --yes` deletes one file. It cannot be undone. There are no patterns, and directories are refused.

## snapshot save

No TwinCAT device was tested.

`adsctl snapshot save before.json` saves the persistent variables of a PLC: value, bytes and the whole type of each. Patterns after the file name others, as in [`symbols`](#symbols): `adsctl snapshot save recipes.json 'Recipes.**'`.

| Flag | Meaning |
|---|---|
| `--exclude pattern` | Leaves out what matches. It is listed in the file without a value. Repeatable |
| `--read-twice` | Reads everything a second time, and names what changed in between |
| `--overwrite` | Replaces the file when it exists |

- **The values are not from one moment.** adsctl reads them one command after the other while the PLC goes on.
- Pointers, references and interfaces are not saved: an address means nothing after a restart. They and whatever cannot be read are named, and the exit code is 7, unless `--exclude` names them.
- A file can have what is secret in a plant. Only you can read it, and it is not encrypted.
- It is no backup of the PLC project.
- **A file of more than 8 MiB, or with more than 20,000 variables or 10,000 types and members, is read with `--large` only**, by `inspect`, `diff`, `validate` and `restore`: reading it can take more memory than a small gateway has. `save` and `restore` warn when they wrote such a file. The most is 256 MiB, or 32 MiB on a 32-bit system.

## snapshot inspect

`adsctl snapshot inspect before.json 'Main.*'` prints where a snapshot is from, and its variables, or those that a pattern names as a whole. It needs no device. When all values together take more than 4 MiB as a table or 16 MiB as JSON, the rest is left out: each variable is still listed, a warning and `valuesLeftOut` have the number, and the exit code is 7. Name fewer variables then.

## snapshot diff

`adsctl snapshot diff before.json after.json` compares two snapshots by the names of their variables, with their whole types. It needs no device. The exit code is 1 when anything differs, and 0 when nothing does.

| `status` | Meaning |
|---|---|
| `same`, `differs` | The type is the same; so are the values, or not |
| `type changed` | Another layout or meaning, also inside a structure. `detail` has the first difference |
| `type unknown` | Nothing describes a part of the type |
| `missing` | The second file, or the device, does not have it, or no value of it |
| `not in the snapshot` | The first file has no value of it |
| `only there` | Only the second file has it |
| `read-only` | `validate`: the device does not let clients write it |
| `left out` | `validate`: by `--exclude` |

## snapshot validate

`adsctl snapshot validate before.json` compares every variable of a snapshot with a PLC, writes nothing, and says what a restore would write. `OLD` is the snapshot and `NEW` the device. `--exclude` leaves variables out.

What it says about a restore are four things, and the JSON has a key for each:

| Key | Meaning |
|---|---|
| `compatible` | No variable stops a restore. False when one is missing, read-only, of another type, or has no value in the snapshot |
| `stateSupported` | The PLC is in Stop or Run. In any other state, no flag makes a restore possible |
| `needsFlags` | The flags that a restore needs with this device, as it is now |
| `notChecked` | What only the restore finds out, before it writes: `handles`, whether the device gives one for each variable, and `overlapping_variables`, whether variables that share bytes agree |

The exit code is 1 when `compatible` or `stateSupported` is false, and 0 otherwise, also when values differ or flags are needed. 0 is no promise that a restore works.

## snapshot restore

`adsctl snapshot restore before.json --yes` writes what differs from the snapshot. **It changes a machine.** Without `--yes` it shows the list of `validate` and writes nothing.

adsctl compares every variable first, and opens those that differ. When one is missing, read-only, of another type, cannot be opened, or has no value in the snapshot, it writes nothing at all.

| Flag | Meaning |
|---|---|
| `--exclude pattern` | Leaves out variables that stop the restore, or that shall stay. They are neither compared nor written, and the result names them. Repeatable |
| `--other-device` | The snapshot is of another AMS NetID or port |
| `--while-running` | The PLC runs. Its program can change a value again, or work with half of them |
| `--allow-undetected-online-change` | The device has no counter of [online changes](#online-changes). Only while nobody changes the PLC program |
| `--allow-unverified-addresses` | Allows addresses with a device that has no handles at all, which are index group and offset, and can be those of another variable after an online change. Handles come first all the same. When the device gives some handles, refuses them, or does not answer, nothing is written. As in [`sum write`](#sum-write) |
| `--backup-file file` | Name of the backup. By default that of the snapshot, with `.before-` and the time |

- **There is no undo.** adsctl saves the values that it replaces to a snapshot first and reads that file back. When that fails, also because the disk does not confirm the file or its name, it writes nothing. No flag turns this off. Restore the backup to go back.
- It is not atomic. adsctl writes by handle, and `access` in the JSON says whether it did. Before each request that writes, also with `--single-requests`, it looks at the state of the PLC and the revision of its program, and stops when they changed. The device can still change between that look and the write.
- Nothing is sent twice. After a write without a valid answer, nothing more is sent.
- Each variable is read again. An `accepted` write is one that the device acknowledged; `verified` says that the value was there afterwards. **The exit code is 0 only when all are both**, and 7 otherwise. That and `complete` are about the selected variables: `excluded` names the others, which can still differ.
- TwinCAT writes persistent data to disk when it stops, or when the program asks for it. A restore does not make the values outlive a power failure.

## project backup

No TwinCAT device was tested.

`adsctl project backup machine.zip` saves all files of the boot directory of a device, with the directories below it: the program that runs after the next start, its configuration, and the persistent data. The archive is a ZIP with a manifest and a SHA-256 for each file.

| Flag | Meaning |
|---|---|
| `--exclude path` | Leaves out the file with this path below the boot directory. The archive lists it without content. Repeatable |
| `--overwrite` | Replaces the archive when it exists |

- **The files are not from one moment.** adsctl reads one after the other. One that changes while it is read, or cannot be read, is in the archive with the reason and without content. At the end adsctl lists the directories again, and names what is new, gone or different. In both cases the exit code is 7.
- An archive can have know-how and secrets of a plant. Only you can read it, and it is not encrypted.
- It is no replacement for the project in TwinCAT XAE, which has the source.

## project inspect

`adsctl project inspect machine.zip` checks the whole archive and prints where it is from and its files. It needs no device. The checksums find damage, and do not prove who made the archive.

## project diff

`adsctl project diff before.zip after.zip` compares two archives by the content of their files. It needs no device. The exit code is 1 when anything differs, and 0 when nothing does.

| `status` | Meaning |
|---|---|
| `same`, `differs` | The content is the same, or not |
| `missing` | The second archive, or the device, does not have the file |
| `not in the archive` | The first archive lists it without content |
| `unreadable` | The second archive has no content of it, or the device does not give it |
| `only there` | Only the second archive, or the device, has it |
| `no directory` | `validate`: the device does not have the directory |
| `file and directory` | `validate`: a file on one side and a directory on the other |
| `left out` | `validate`: by `--exclude` |

## project validate

`adsctl project validate machine.zip` compares every file of an archive with a device by its content, writes nothing, and says what a restore would write. `OLD` is the archive and `NEW` the device. In the JSON, `compatible` says whether no file stops a restore, and `needsFlags` which flags one needs with this device, as it is now.

The exit code is 1 when a file stops a restore, and 0 otherwise, also when files differ or flags are needed.

## project restore

`adsctl project restore machine.zip --yes` writes the files of the archive that the device does not have, or has with other content. **It replaces the program that the machine runs after its next start.** Without `--yes` it shows the list of `validate` and writes nothing.

adsctl compares every file first. When one is not in the archive, cannot be read, or belongs to a directory that the device does not have, it writes nothing at all. **adsctl cannot make a directory**, because no request for it is published: make it on the device first.

| Flag | Meaning |
|---|---|
| `--exclude path` | Leaves out a file that stops the restore, or that shall stay. It is neither compared nor written, and the result names it. Repeatable |
| `--other-device` | The archive is of another AMS NetID, as after a controller was replaced |
| `--not-in-config` | TwinCAT is not in Config. It can then write its own files, such as the persistent data when it stops, over the restored ones |
| `--allow-undetected-restart` | The device does not tell about its starts. Only while nobody starts TwinCAT |
| `--backup-file file` | Name of the backup. By default that of the archive, with `.before-` and the time |

- **There is no undo.** adsctl saves the files that it replaces to an archive first and reads that back. When that fails, it writes nothing. No flag turns this off. Restoring that backup is **no complete way back**: files that the restore made new were not there before, so they are not in it and stay on the device.
- **No file is deleted.** One that only the device has stays, and can matter for the next start. `onlyOnDevice` names them. So a complete restore does not mean that the directory is that of the archive.
- It is not atomic. Each file is written under a temporary name, compared, renamed, and read once more. Before each, adsctl looks at the state of TwinCAT, and stops when it changed or TwinCAT started again. That finds most changes, and is no lock: the state can change right after the look. After the first failure nothing more is sent, and nothing is sent twice.
- **The exit code is 0 only when all is written and verified**, and 7 otherwise. The boot directory can then have files of two projects: do not start TwinCAT before it is repaired. `temporaryFile` is one that may be left behind.
- adsctl never starts or stops TwinCAT.

## system state

`adsctl system state` reads the state of the system service of TwinCAT, with its version and the restart index, which changes when TwinCAT starts again. `platform`, `os` and `flags` are numbers as the device sends them: Beckhoff does not say what they mean. The names of the flags come from the source of other implementations. Not every device has this. [`state`](#state) asks the ADS device in `--target`, such as the PLC runtime.

## system description

`adsctl system description` prints what the device says about its hardware and system, an XML text. Beckhoff publishes neither the request nor the text.

## system restart

`adsctl system restart --yes` asks the system service to start TwinCAT again, in run mode, or in config mode with `--config`. **That stops every PLC program and every axis of the device.** Then adsctl waits, over a lost connection too, until the device counted another start and is in that mode.

| Flag | Default | Meaning |
|---|---|---|
| `--yes` | off | Agrees to the change |
| `--config` | off | Config mode, in which no PLC program runs |
| `--wait` | `3m` | Time limit of the whole restart |

- The request is sent once. When `--wait` ends first, the outcome is `unknown`: read `adsctl system state`.
- A device that does not count its starts is not asked: `no_restart_counter`.
- [`control`](#control) with `reset` asks the ADS device in `--target`, such as one PLC runtime, and does not wait.
- It was tested with simulated devices only.

## system info

`adsctl system info` reads the name and platform of the computer, the name of the active TwinCAT project, the version of TwinCAT, and the clock, in UTC and as it shows. The device does not tell its time zone. Not every device tells each of them: the others are shown with exit code 7.

This command and those below, up to [`request`](#request), reach services of the TwinCAT system at AMS ports of their own, so a port in `--target` is not used. Beckhoff documents some of the requests; the rest comes from the source of other implementations. They were tested with simulated devices and not with a TwinCAT device. Those that change something need `--yes`, are sent once, and have an [outcome](exitcodes.md).

## system set-time

`adsctl system set-time now --yes` sets the clock to that of this computer, and `set-time 2026-12-28T14:30:00Z` to that time. With `--local`, the device gets what the time reads in its own time zone, as its local time. Programs that measure with the clock see a jump.

## system shared-cores

`adsctl system shared-cores 3 --yes` sets how many processor cores the operating system uses too; the others are for TwinCAT only. `reset` gives all of them back. It holds from the next start of the computer on. With too few cores the operating system may not work.

## system start-program

`adsctl system start-program 'C:\Tools\backup.exe' --yes` starts a program on the device. **It can do anything there.** The device tells whether it started it, and not what became of it.

| Flag | Meaning |
|---|---|
| `--arguments` | Arguments, as one text |
| `--directory` | Directory of the device in which it runs |
| `--hidden` | Without a window |

## system shutdown

`adsctl system shutdown --yes` shuts the computer down. **Every program on it ends, also the PLC**, and somebody has to switch it on again. With `--restart` it starts again. `--after 10s` lets the device wait before. adsctl does not wait: when the device goes down before it answers, the outcome is `unknown`. To start TwinCAT only, use [`system restart`](#system-restart).

## registry list

`adsctl registry list 'HKLM\SOFTWARE\Beckhoff\TwinCAT3'` lists the keys below a key of the registry of Windows, and its values. A key begins with `HKLM`, `HKCU` or `HKCR`, or their long names. The name of the default value is empty. A key that does not exist looks like an empty one. Each entry takes a request.

## registry read

`adsctl registry read 'HKLM\SOFTWARE\Example' Line` reads the bytes of one value, as hex: this request does not tell the type.

## registry write

`adsctl registry write 'HKLM\SOFTWARE\Example' Line REG_DWORD 4 --yes` writes a value, and makes its key when there is none. The value that was there is gone.

| Type | Value |
|---|---|
| `REG_SZ`, `REG_EXPAND_SZ` | A text of ASCII |
| `REG_MULTI_SZ` | Several texts, an argument each |
| `REG_DWORD`, `REG_QWORD` | A number, decimal or `0x` |
| `REG_BINARY`, `REG_NONE` | Bytes in hex |

## registry delete

`adsctl registry delete 'HKLM\SOFTWARE\Example' --yes` deletes a key **with everything below it**. Nothing brings it back, and adsctl does not look at what is there. A key directly below a root is refused.

## registry export

`adsctl registry export 'HKLM\SOFTWARE\Example' > example.reg` prints a key with all its values and keys, in the form of the registry editor of Windows with the first line `REGEDIT4`. regedit reads the file: that was tested on Windows Server 2025. A text with control characters, such as an end of line, is in there as `hex(1)`.

A key or value whose name is not printable ASCII is left out, and so is a text that is not ASCII, because how the device encodes it is not known. A warning names each of the first ten, with the end of a long key, and one more says how many others there are. `complete` in the JSON is false, and the exit code is 7. Each key and value takes a request, so this is no snapshot. More than 16 MiB is refused with exit code 8: of text, or of names of keys that adsctl has still to read, which it keeps with their whole path.

## registry import

`adsctl registry import example.reg --yes` writes the values of such a file, or of stdin with `-`. It reads both forms of regedit: `REGEDIT4`, and `Windows Registry Editor Version 5.00` in UTF-16 or bytes.

- The whole file is checked before anything is sent. Without `--yes` nothing is sent either: exit code 3 says that the file is wrong, and 2 that only `--yes` is missing.
- Each value is one request, in the order of the file. adsctl stops at the first that is not accepted, repeats nothing and undoes nothing. The result has the outcome of each: `--format json` lists them. The exit code is 7 when some were accepted.
- A file can delete keys, with everything below them: `[-HKEY_LOCAL_MACHINE\...]`. That needs `--delete-keys` too.
- ADS has no request to delete one value (`"name"=-`): such a file is refused. **A key without values is not made**: ADS has no request for it, because a key is made with its first value. stderr has a warning, and `notMade` in the JSON lists them. A key that only has keys with values below it is made with those. So a key without values that was exported is missing after the import.
- Texts and names that are not ASCII are refused, and types other than those of `registry write`.

A file that `adstool` exported has the bytes of each `dword` the other way round, and nothing in it tells. **Do not import it**: [adstool.md](adstool.md#files-of-the-registry).

## diagnosis list

`adsctl diagnosis list` lists the modules of the hardware diagnosis (MDP) that industrial PCs of Beckhoff have, with their type and ID. An ID can be another one after a start of the device. `TABLES` is the index of the first table of a module, `-` when the ID is too large for one.

## diagnosis read

`adsctl diagnosis read 0x8010:1 --type UINT` reads an entry of a table. Beckhoff documents the tables of each type of module. Without `--type` it prints the bytes.

## diagnosis write

`adsctl diagnosis write 0x8011:2 1 --type UINT --yes` writes an entry; with `--hex` the value is bytes. Some entries configure the computer, such as its IP address.

## realtime status

`adsctl realtime status` reads how much of the processor the real-time system uses and may use, how the cores are divided, and the latency on each of its cores. No source gives the unit of the latency; TwinCAT shows microseconds.

## realtime task

`adsctl realtime task 350` reads the counters of a task by its AMS port: its cycles, the time it computed and the time from the start to the end of its cycles, and, when the device tells, how many cycles took too long. The first three start again at 0 after their largest value.

| Flag | Default | Meaning |
|---|---|---|
| `--cycle` | | Cycle time of the task, which the device does not tell: adsctl reads twice and prints the load |
| `--interval` | `1s` | Time between the two readings, at most `5m` |

## realtime reset-latency

`adsctl realtime reset-latency 1 --yes` starts the maximum latency of a core anew, also for others who read it.

`adsctl realtime reset-latency all --yes` reads which cores the real-time system has, and sends one request for each. Each core has an outcome of its own. It goes on after a core that the device refused, and sends nothing more after a request without an answer. The exit code is 7 when not all were accepted.

## realtime reset-exceeded

`adsctl realtime reset-exceeded 350 --yes` sets the count of cycles that took too long to 0.

## router status

`adsctl router status` reads the memory of the AMS router, and how much is registered at it. The routes are with [`route list`](#route-list).

## router ports

`adsctl router ports` lists the ports that are registered at the router, with their names and what is known about each.

## router pci

`adsctl router pci 0x15EC:0x5000` finds the PCI devices of a kind, vendor and device, and with two more numbers the vendor and number of the subsystem. A device reports a limited number: a warning says when there are more.

## license list

`adsctl license list` lists the licences with their products, status and end. **The IDs identify the device: treat the output as private.**

## license system

`adsctl license system` reads the ID that licences of the device are made for, the platform level and the number of the volume licence.

## log watch

`adsctl log watch` prints the messages that the logger gets from now on, until a signal ends it. They can have names and values of the application.

| Flag | Meaning |
|---|---|
| `--count`, `-n` | End after this many messages |
| `--duration` | End after this time; with `--count`, exit code 5 when there were fewer |

## log write

`adsctl log write 'Recipe 4 loaded' --yes` writes a message to the logger. The logger does not answer, so the outcome is `unknown` with exit code 0: do not take it for a proof that the message is there.

| Flag | Default | Meaning |
|---|---|---|
| `--kind` | `hint` | `hint`, `warning` or `error` |
| `--sender` | `adsctl` | Name of the sender, at most 19 bytes |
| `--message-box` | off | Opens a window on the device |

## ethercat masters

`adsctl ethercat masters` lists the I/O devices of TwinCAT. An EtherCAT master has a NetID of its own: give it in `--target` to the other `ethercat` commands. The host stays the same.

## ethercat slaves

`adsctl ethercat slaves` lists the slaves of a master with state, links and identity. The list takes several requests. When the slaves are not the same before and after, the error is `slaves_changed`.

## ethercat state

`adsctl ethercat state` reads the state of the master, and `adsctl ethercat state 1001` that of a slave.

## ethercat set-state

`adsctl ethercat set-state safeop --yes` asks the master for a state, `init`, `preop`, `boot`, `safeop` or `op`, and with it all slaves; with an address, one slave. **Outputs can change or go off, and with them a machine.** `accepted` says that the master took the request: read the state to see when it is there.

## ethercat errors

`adsctl ethercat errors 1001` reads the CRC errors of each port of a slave.

## ethercat frames

`adsctl ethercat frames` reads how many frames the master sent and lost. `adsctl ethercat frames reset --yes` sets the counters to 0, also for others.

## ethercat clocks

`adsctl ethercat clocks` reads the statistics of the distributed clocks, which a master has after `adsctl ethercat clocks start --yes`. `adsctl ethercat clocks stop --yes` ends them and `adsctl ethercat clocks clear --yes` sets them to 0. No source gives the units.

## ethercat datagram

`adsctl ethercat datagram BRD 0 0x130 --yes` sends one EtherCAT datagram with 4 bytes to the bus and prints what came back. Types that write take the bytes: `datagram FPWR 1001 0x120 01000000 --yes`. **A write can change any register of a slave while the machine runs.** Some registers also change when they are read, so every type needs `--yes`.

## ethercat coe list

`adsctl ethercat coe list 1001` lists the indexes of the objects of a slave.

## ethercat coe read

`adsctl ethercat coe read 1001 0x1018:1 --type UDINT` reads an object. Without `--type` it prints the bytes, and with `--complete` all subindexes at once.

## ethercat coe write

`adsctl ethercat coe write 1001 0x8010:1 4000 --type UINT --yes` writes an object; with `--hex` the value is bytes. It can configure a drive or an output that is in use.

## ethercat soe read

`adsctl ethercat soe read 1001 S-0-0036 --type INT` reads a parameter of a servo drive, given as `S-0-0036`, `P-0-0100` or a number.

| Flag | Default | Meaning |
|---|---|---|
| `--drive` | `0` | Drive in a slave with several |
| `--element` | `value` | Part: `value`, `name`, `attribute`, `unit`, `minimum`, `maximum`, `default` or `status` |
| `--type` | | Elementary type; bytes without it |

## ethercat soe write

`adsctl ethercat soe write 1001 S-0-0036 100 --type INT --yes` writes the value of a parameter. It can configure a drive that is moving.

## capture summary

`adsctl capture summary problem.pcapng` explains a recording of ADS traffic, from Wireshark, tcpdump or Network Monitor. It needs no device and no rights. It prints the requests of each client to each device, how many failed, how long the answers took, the subscriptions with their samples, and what is missing in the recording. The tests here use recordings that they make themselves. go-ads, which reads the file, was compared with Wireshark for recordings of TwinCAT 2 and TwinCAT 3 devices.

- The times are from the request to its answer, **where the recording was made**: at the client, the network is in them.
- A request without an answer is not lost for certain: the answer can have come after the recording.
- There is no 95th percentile with fewer than 20 answers, and no 99th, which is in the JSON, with fewer than 100.
- Traffic in TLS stays closed. A file can have 64 MiB; `editcap -c` and `tcpdump -w` with a filter for port 48898 make smaller ones.
- **A recording of `route add-with-password` has a user name and a password in clear.** adsctl warns, and never prints them.

## capture list

`adsctl capture list problem.pcapng` prints a line for each request, with the number of its packet to find it in Wireshark, the variable behind a handle, the response time and the error. Parts of a sum command that failed get a line of their own.

| Flag | Meaning |
|---|---|
| `--failed` | Only requests that the device refused, or a part of them |
| `--unanswered` | Only requests without an answer in the recording |
| `--slower` | Only answers that took longer than this time, such as `100ms` |
| `--name` | Only variables with this text in their name, in any case |
| `--count`, `-n` | End after this many requests |
| `--values` | Print the bytes of requests and answers, too. They can have values of the plant |

With several of `--failed`, `--unanswered` and `--slower`, a request that fits one of them is printed.

## axis list

`adsctl axis list` lists the axes of the NC, at AMS port 500, with ID, name, type, cycle time and unit. The requests are those that Beckhoff documents, they were tested with devices made with go-ads, and no TwinCAT device was tested. **No command moves an axis**: a movement needs the interlocks of the PLC program, which can offer it as a variable or a [method](#call).

## axis status

`adsctl axis status 1` shows the position, velocity and lag of an axis, its flags and its error. These are several requests, so the values can be of different cycles. The mode, homing and coupling are numbers in the JSON, because their names are not documented with them.

## axis watch

`adsctl axis watch 1` prints the position, velocity, lag and error of an axis over time, until a signal ends it.

| Flag | Default | Meaning |
|---|---|---|
| `--cycle` | `100ms` | Time between two samples |
| `--count`, `-n` | no limit | End after this many samples. The exit code is 5 when `--duration` ends before |
| `--duration` | no limit | End after this time |

## axis reset

`adsctl axis reset 1 --yes` resets the error of an axis. **An error can be what keeps a machine still**: look at the machine first. The answer says that the NC took the request, and not that the axis is ready: look at `axis status` afterwards.

## axis stop

`adsctl axis stop 1 --yes` stops an axis, as the NC does it for a program. **This is no emergency stop and no safety function**: it comes late, or not at all when the connection fails. The answer says that the NC took the request, and not that the axis stands still.

## request

`adsctl request --group 0xF003 --offset 0 --length 4 --hex 4d61696e2e7800 --yes` sends one ADS ReadWrite request with your own bytes, to the port in `--target`, and prints the answer. What it does depends on the index group, so it always needs `--yes`. This example opens a handle. For a request that only reads or writes, use [`read`](#read) and [`write`](#write) with `--group` and `--offset`.

| Flag | Default | Meaning |
|---|---|---|
| `--group`, `-g`; `--offset`, `-o` | | Where to |
| `--length`, `-l` | `0` | Bytes to read at most |
| `--hex` | none | Bytes to send |

## serve

`adsctl serve` simulates a device, or several behind one address, with symbols of your own or [those of a TwinCAT project](serve.md#a-twincat-project). It listens on the loopback address, and warns on stderr at the start when `--listen` names another one: other machines can reach it then. With `--check` it only waits until such a simulator accepts connections. See [serve.md](serve.md), and [container.md](container.md) for the image that runs it.

## generate go

`adsctl generate go` writes Go code from the `.tmc` file of a TwinCAT project, for programs that use [go-ads](https://github.com/otfabric/go-ads): a struct for each structure, a type with constants for each enumeration, and a typed name for each symbol. A name or a type that the project does not have then does not compile. It needs no device.

```sh
adsctl generate go --project Plc.tmc --out plc/plc.go
adsctl generate go --project Plc.tmc --symbol 'Main.*' --rename ST_Motor=Motor --package motor
```

| Flag | Default | Meaning |
|---|---|---|
| `--project` | | The `.tmc` file |
| `--out`, `-o` | `-` | The Go file; `-` is stdout. The directory has to exist |
| `--package` | `plc` | Name of the package |
| `--symbol` | all | Only these symbols and the types they need: a name, or a [pattern](#symbols) such as `Main.*`; repeatable |
| `--rename` | | `plc-name=GoName`, for a type, a member such as `ST_Motor.bOn`, or a symbol; repeatable. Needed where two names of the PLC are one in Go |
| `--overwrite` | off | Replace the file also when it was not generated |

- The same project gives the same code. A file with the same content is not written again.
- A file that was generated is replaced without a flag, so that `go generate` can run it. Another one needs `--overwrite`.
- What has no code, such as an interface, is a warning on stderr, and in `omitted` with `--format json`. The exit code is 0.
- The code says which types it was made for. A device with others is refused before a value is read or written: [the guide](https://github.com/otfabric/go-ads/blob/main/docs/guides/generate-go-code.md) says what that is worth.

## version

`adsctl version` prints the version. `--json` is the same as `--format json`.

## completion

`adsctl completion bash|zsh|fish|powershell` prints a completion script; the [README](../README.md#shell-completion) says where to put it.

## Where each command is shown

Every command, the section that has an example of it, and the recipes that use it. `cmd/commands_shown_test.go` fails when a command is missing here, when a link leads nowhere, or when the section has no example. For a command that changes a device, the example has `--yes`, and the section says what it changes.

| Command | Its section | Recipes |
|---|---|---|
| `axis list` | [axis list](#axis-list) | [Find out why an axis stands still](#find-out-why-an-axis-stands-still) |
| `axis reset` | [axis reset](#axis-reset) | [Find out why an axis stands still](#find-out-why-an-axis-stands-still) |
| `axis status` | [axis status](#axis-status) | [Find out why an axis stands still](#find-out-why-an-axis-stands-still) |
| `axis stop` | [axis stop](#axis-stop) |  |
| `axis watch` | [axis watch](#axis-watch) | [Find out why an axis stands still](#find-out-why-an-axis-stands-still) |
| `call` | [call](#call) | [Call a method and look at what it returned](#call-a-method-and-look-at-what-it-returned) |
| `capture list` | [capture list](#capture-list) | [Find out what goes wrong between two computers](#find-out-what-goes-wrong-between-two-computers) |
| `capture summary` | [capture summary](#capture-summary) | [Find out what goes wrong between two computers](#find-out-what-goes-wrong-between-two-computers) |
| `completion` | [completion](#completion) |  |
| `control` | [control](#control) | [Restart the PLC program](#restart-the-plc-program) |
| `diagnosis list` | [diagnosis list](#diagnosis-list) |  |
| `diagnosis read` | [diagnosis read](#diagnosis-read) |  |
| `diagnosis write` | [diagnosis write](#diagnosis-write) |  |
| `discover` | [discover](#discover) | [Reach a device through an MQTT broker](#reach-a-device-through-an-mqtt-broker), [Try sum commands and discovery without a device](#try-sum-commands-and-discovery-without-a-device), [Reach a device for the first time](#reach-a-device-for-the-first-time) |
| `doctor` | [doctor](#doctor) | [Find out why a device does not answer](#find-out-why-a-device-does-not-answer) |
| `ethercat clocks` | [ethercat clocks](#ethercat-clocks) |  |
| `ethercat clocks clear` | [ethercat clocks](#ethercat-clocks) |  |
| `ethercat clocks start` | [ethercat clocks](#ethercat-clocks) |  |
| `ethercat clocks stop` | [ethercat clocks](#ethercat-clocks) |  |
| `ethercat coe list` | [ethercat coe list](#ethercat-coe-list) |  |
| `ethercat coe read` | [ethercat coe read](#ethercat-coe-read) | [Find an EtherCAT slave with a problem](#find-an-ethercat-slave-with-a-problem) |
| `ethercat coe write` | [ethercat coe write](#ethercat-coe-write) |  |
| `ethercat datagram` | [ethercat datagram](#ethercat-datagram) |  |
| `ethercat errors` | [ethercat errors](#ethercat-errors) | [Find an EtherCAT slave with a problem](#find-an-ethercat-slave-with-a-problem) |
| `ethercat frames` | [ethercat frames](#ethercat-frames) | [Find an EtherCAT slave with a problem](#find-an-ethercat-slave-with-a-problem) |
| `ethercat frames reset` | [ethercat frames](#ethercat-frames) |  |
| `ethercat masters` | [ethercat masters](#ethercat-masters) | [Find an EtherCAT slave with a problem](#find-an-ethercat-slave-with-a-problem) |
| `ethercat set-state` | [ethercat set-state](#ethercat-set-state) |  |
| `ethercat slaves` | [ethercat slaves](#ethercat-slaves) | [Find an EtherCAT slave with a problem](#find-an-ethercat-slave-with-a-problem) |
| `ethercat soe read` | [ethercat soe read](#ethercat-soe-read) |  |
| `ethercat soe write` | [ethercat soe write](#ethercat-soe-write) |  |
| `ethercat state` | [ethercat state](#ethercat-state) |  |
| `file append` | [file append](#file-append) |  |
| `file delete` | [file delete](#file-delete) |  |
| `file find` | [file find](#file-find) |  |
| `file list` | [file list](#file-list) | [Exchange a recipe, and keep the old one](#exchange-a-recipe-and-keep-the-old-one) |
| `file read` | [file read](#file-read) | [Exchange a recipe, and keep the old one](#exchange-a-recipe-and-keep-the-old-one) |
| `file rename` | [file rename](#file-rename) |  |
| `file write` | [file write](#file-write) | [Exchange a recipe, and keep the old one](#exchange-a-recipe-and-keep-the-old-one) |
| `fingerprint` | [fingerprint](#fingerprint) |  |
| `generate go` | [generate go](#generate-go) | [Use a project in a Go program](#use-a-project-in-a-go-program) |
| `info` | [info](#info) | [Use Secure ADS](#use-secure-ads), [Reach a device over a serial line](#reach-a-device-over-a-serial-line), [Add the first route with Secure ADS](#add-the-first-route-with-secure-ads), [Reach a device for the first time](#reach-a-device-for-the-first-time) |
| `license list` | [license list](#license-list) | [Look at the health of a device](#look-at-the-health-of-a-device) |
| `license system` | [license system](#license-system) |  |
| `log watch` | [log watch](#log-watch) | [Look at the health of a device](#look-at-the-health-of-a-device) |
| `log write` | [log write](#log-write) |  |
| `memory` | [memory](#memory) | [Look at the process image](#look-at-the-process-image) |
| `methods` | [methods](#methods) | [Call a method and look at what it returned](#call-a-method-and-look-at-what-it-returned) |
| `project backup` | [project backup](#project-backup) | [Keep the boot project of a machine](#keep-the-boot-project-of-a-machine) |
| `project diff` | [project diff](#project-diff) | [Keep the boot project of a machine](#keep-the-boot-project-of-a-machine) |
| `project inspect` | [project inspect](#project-inspect) |  |
| `project restore` | [project restore](#project-restore) | [Keep the boot project of a machine](#keep-the-boot-project-of-a-machine) |
| `project validate` | [project validate](#project-validate) | [Keep the boot project of a machine](#keep-the-boot-project-of-a-machine) |
| `read` | [read](#read) | [Try it without a device](#try-it-without-a-device), [Reach a device through an MQTT broker](#reach-a-device-through-an-mqtt-broker), [Reach a device over a serial line](#reach-a-device-over-a-serial-line), [Let an HMI look at a PLC, and not change it](#let-an-hmi-look-at-a-plc-and-not-change-it), [Simulate two PLCs behind one address](#simulate-two-plcs-behind-one-address), [Find members by a pattern and read them](#find-members-by-a-pattern-and-read-them), [Read a symbol by its address](#read-a-symbol-by-its-address), [Look at the process image](#look-at-the-process-image), [Use a VARIANT](#use-a-variant), [Read and change a structure](#read-and-change-a-structure), [Save a recipe and restore it](#save-a-recipe-and-restore-it) |
| `realtime reset-exceeded` | [realtime reset-exceeded](#realtime-reset-exceeded) |  |
| `realtime reset-latency` | [realtime reset-latency](#realtime-reset-latency) |  |
| `realtime status` | [realtime status](#realtime-status) | [Look at the health of a device](#look-at-the-health-of-a-device) |
| `realtime task` | [realtime task](#realtime-task) | [Look at the health of a device](#look-at-the-health-of-a-device) |
| `registry delete` | [registry delete](#registry-delete) |  |
| `registry export` | [registry export](#registry-export) | [Back up a key of the registry, and put it back](#back-up-a-key-of-the-registry-and-put-it-back) |
| `registry import` | [registry import](#registry-import) | [Back up a key of the registry, and put it back](#back-up-a-key-of-the-registry-and-put-it-back) |
| `registry list` | [registry list](#registry-list) | [Change a value of the registry, and keep the old one](#change-a-value-of-the-registry-and-keep-the-old-one) |
| `registry read` | [registry read](#registry-read) |  |
| `registry write` | [registry write](#registry-write) | [Change a value of the registry, and keep the old one](#change-a-value-of-the-registry-and-keep-the-old-one) |
| `request` | [request](#request) |  |
| `route add` | [route add](#route-add) | [Let another machine in, and out again](#let-another-machine-in-and-out-again) |
| `route add-secure` | [route add-secure](#route-add-secure) | [Add the first route with Secure ADS](#add-the-first-route-with-secure-ads) |
| `route add-with-password` | [route add-with-password](#route-add-with-password) | [Reach a device for the first time](#reach-a-device-for-the-first-time) |
| `route disable` | [route enable and route disable](#route-enable-and-route-disable) |  |
| `route enable` | [route enable and route disable](#route-enable-and-route-disable) |  |
| `route list` | [route list](#route-list) | [Let another machine in, and out again](#let-another-machine-in-and-out-again) |
| `route remove` | [route remove](#route-remove) | [Let another machine in, and out again](#let-another-machine-in-and-out-again) |
| `router pci` | [router pci](#router-pci) |  |
| `router ports` | [router ports](#router-ports) |  |
| `router status` | [router status](#router-status) | [Look at the health of a device](#look-at-the-health-of-a-device) |
| `serve` | [serve](#serve) | [Try it without a device](#try-it-without-a-device), [Try it with your own project](#try-it-with-your-own-project), [Use Secure ADS](#use-secure-ads), [Reach a device through an MQTT broker](#reach-a-device-through-an-mqtt-broker), [Let an HMI look at a PLC, and not change it](#let-an-hmi-look-at-a-plc-and-not-change-it), [Try sum commands and discovery without a device](#try-sum-commands-and-discovery-without-a-device), [Call a method and look at what it returned](#call-a-method-and-look-at-what-it-returned), [Simulate two PLCs behind one address](#simulate-two-plcs-behind-one-address) |
| `snapshot diff` | [snapshot diff](#snapshot-diff) |  |
| `snapshot inspect` | [snapshot inspect](#snapshot-inspect) |  |
| `snapshot restore` | [snapshot restore](#snapshot-restore) | [Keep persistent variables over a download](#keep-persistent-variables-over-a-download) |
| `snapshot save` | [snapshot save](#snapshot-save) | [Keep persistent variables over a download](#keep-persistent-variables-over-a-download) |
| `snapshot validate` | [snapshot validate](#snapshot-validate) | [Keep persistent variables over a download](#keep-persistent-variables-over-a-download) |
| `state` | [state](#state) | [Restart TwinCAT and go on when it runs](#restart-twincat-and-go-on-when-it-runs), [Is the PLC running?](#is-the-plc-running), [Write down each stop of the PLC](#write-down-each-stop-of-the-plc), [Restart the PLC program](#restart-the-plc-program) |
| `sum read` | [sum read](#sum-read) | [Try sum commands and discovery without a device](#try-sum-commands-and-discovery-without-a-device), [Find members by a pattern and read them](#find-members-by-a-pattern-and-read-them), [Read several values from a device without sum commands](#read-several-values-from-a-device-without-sum-commands) |
| `sum write` | [sum write](#sum-write) | [Try sum commands and discovery without a device](#try-sum-commands-and-discovery-without-a-device), [Find the items of a sum write that failed](#find-the-items-of-a-sum-write-that-failed), [See how a sum write reached the variables](#see-how-a-sum-write-reached-the-variables) |
| `symbols` | [symbols](#symbols) | [Try it without a device](#try-it-without-a-device), [Use the router of this machine](#use-the-router-of-this-machine), [Find members by a pattern and read them](#find-members-by-a-pattern-and-read-them), [Read a symbol by its address](#read-a-symbol-by-its-address) |
| `system description` | [system description](#system-description) |  |
| `system info` | [system info](#system-info) | [Look at the health of a device](#look-at-the-health-of-a-device) |
| `system restart` | [system restart](#system-restart) | [Restart TwinCAT and go on when it runs](#restart-twincat-and-go-on-when-it-runs) |
| `system set-time` | [system set-time](#system-set-time) |  |
| `system shared-cores` | [system shared-cores](#system-shared-cores) |  |
| `system shutdown` | [system shutdown](#system-shutdown) |  |
| `system start-program` | [system start-program](#system-start-program) |  |
| `system state` | [system state](#system-state) |  |
| `version` | [version](#version) |  |
| `watch` | [watch](#watch) | [Record a variable for a minute](#record-a-variable-for-a-minute), [Watch for days, through restarts of the PLC](#watch-for-days-through-restarts-of-the-plc), [Record without a gap, or fail](#record-without-a-gap-or-fail), [Wait for the next change](#wait-for-the-next-change), [Look at the process image](#look-at-the-process-image) |
| `write` | [write](#write) | [Try it without a device](#try-it-without-a-device), [Write only when an online change would be noticed](#write-only-when-an-online-change-would-be-noticed), [Look at the process image](#look-at-the-process-image), [Change some members, and leave the rest to the PLC](#change-some-members-and-leave-the-rest-to-the-plc), [Use a VARIANT](#use-a-variant), [Read and change a structure](#read-and-change-a-structure), [Save a recipe and restore it](#save-a-recipe-and-restore-it) |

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

### Try it with your own project

TwinCAT writes a `.tmc` file when it builds a PLC project. `serve` plays a device with its symbols and their start values:

```sh
adsctl serve --route 127.0.0.1.1.1=127.0.0.1 --project Plc.tmc --project-writable
```

With `--scenario`, the values change by themselves, and things go wrong when you say so. This is an example that is there already:

```sh
adsctl serve --route 127.0.0.1.1.1=127.0.0.1 --project docs/example/Tank.tmc --scenario docs/example/scenario.json
```

[serve.md](serve.md#a-scenario) has the form of a scenario, and says what a project does not have. The same runs [in a container](container.md), for the CI of a program in any language.

### Use a project in a Go program

Let `go generate` make the code, with this line in a Go file of the program:

```go
//go:generate adsctl generate go --project Plc.tmc --out plc/plc.go
```

```sh
adsctl generate go --project Plc.tmc --out plc/plc.go
```

Then `plc.MainMotorSpeed.Read(ctx, types)` is a value of the right type. In CI, run `go generate` and then `git diff --exit-code`, so that code from an old project does not stay unnoticed.

### Keep persistent variables over a download

```sh
adsctl snapshot save before.json --exclude '**.link'
# download the new program, and stop the PLC
adsctl snapshot validate before.json
adsctl snapshot restore before.json --exclude '**.link' --yes
adsctl snapshot validate before.json --exclude '**.link'
```

`validate` names each variable that the new program has otherwise. Leave those out with `--exclude`, and set them by hand.

### Keep the boot project of a machine

```sh
adsctl project backup machine.zip
# something was changed, and has to go back: set TwinCAT to Config first
adsctl project validate machine.zip
adsctl project restore machine.zip --yes
adsctl project validate machine.zip
```

The new program runs from the next start of TwinCAT, which adsctl leaves to you. To see what somebody changed, make a second archive and compare the two with `adsctl project diff`.

### Look at the health of a device

```sh
adsctl system info
adsctl realtime status
adsctl realtime task 350 --cycle 10ms --interval 5s
adsctl router status
adsctl license list
adsctl log watch
```

### Find an EtherCAT slave with a problem

The master has a NetID of its own, which the first command prints. The others take it in `--target`:

```sh
adsctl ethercat masters
adsctl ethercat slaves -t 192.0.2.10.2.1
adsctl ethercat frames -t 192.0.2.10.2.1
adsctl ethercat errors 1001 -t 192.0.2.10.2.1
adsctl ethercat coe read 1001 0x1008 -t 192.0.2.10.2.1
```

### Back up a key of the registry, and put it back

```bash
adsctl registry export 'HKLM\SOFTWARE\Example' > example.reg
adsctl registry import example.reg --yes
```

The import writes what is in the file. Values that were added since stay.

### Change a value of the registry, and keep the old one

```sh
adsctl registry list 'HKLM\SOFTWARE\Example' --format json > before.json
adsctl registry write 'HKLM\SOFTWARE\Example' Line REG_DWORD 4 --yes
```

### Use Secure ADS

A certificate of your own and its fingerprint, which the router has to trust, made with OpenSSL:

```sh
openssl req -x509 -newkey rsa:2048 -nodes -days 365 -subj "/CN=$(hostname)" -keyout adsctl-key.pem -out adsctl-cert.pem
openssl x509 -in adsctl-cert.pem -noout -fingerprint -sha256
```

Then name both files, and the fingerprint that the device shows for its own certificate:

```sh
export ADSCTL_TLS_CERT=adsctl-cert.pem ADSCTL_TLS_KEY=adsctl-key.pem
adsctl info -H 192.0.2.10 -t 192.0.2.10.1.1 --tls-fingerprint "$ROUTER_FINGERPRINT"
```

Without a device, [`adsctl serve --tls-cert`](serve.md#secure-ads) is the other end.

### Reach a device through an MQTT broker

```sh
export ADSCTL_MQTT=broker.example ADSCTL_MQTT_NETWORK=Line1 ADSCTL_SOURCE=192.0.2.30.1.1
adsctl discover --mqtt "$ADSCTL_MQTT" --mqtt-network "$ADSCTL_MQTT_NETWORK" --mqtt-ca ca.pem
adsctl read Main.speed -t 192.0.2.10.1.1 --mqtt-ca ca.pem
```

With a broker that wants a login, the variables name the files. The password is the first line of a file only you can read:

```sh
chmod 600 ~/.mqtt-password
export ADSCTL_MQTT_CA=ca.pem ADSCTL_MQTT_USER=line1 ADSCTL_MQTT_PASSWORD_FILE=~/.mqtt-password
adsctl read Main.speed -t 192.0.2.10.1.1
```

Without a device, with a broker on this machine that needs no login:

```sh
adsctl serve --mqtt 127.0.0.1 --mqtt-network Test --mqtt-insecure-plain --address 192.0.2.10.1.1:851 \
  --mqtt-peer 192.0.2.30.1.1 --symbol Main.speed:REAL:rw=21.5
```

### Reach a device over a serial line

```sh
export ADSCTL_SOURCE=192.0.2.30.1.1 ADSCTL_TARGET=192.0.2.10.1.1
adsctl info --serial /dev/ttyUSB0 --serial-baud 115200 --serial-format 8E1
adsctl read Main.speed --serial /dev/ttyUSB0 --serial-baud 115200 --serial-format 8E1
```

### Find out what goes wrong between two computers

```sh
tcpdump -i eth0 -w problem.pcap 'tcp port 48898'        # while it happens; or save it in Wireshark
adsctl capture summary problem.pcap                     # who asks what, how slow, how many errors
adsctl capture list problem.pcap --failed --unanswered  # the requests to look at, with their packet numbers
adsctl capture list problem.pcap --slower 100ms --name Main.speed
```

### Find out why an axis stands still

```sh
adsctl axis list                                  # which ID it has
adsctl axis status 1                              # "failed" and the number of the error, or a flag that is missing
adsctl axis watch 1 --cycle 50ms --format json > axis1.ndjson   # record it while somebody tries again
adsctl axis reset 1 --yes                         # once the cause is gone and nobody is at the machine
adsctl axis status 1                              # did it help?
```

### Let an HMI look at a PLC, and not change it

`serve` takes the connections of the clients, and passes on only what [reads](serve.md#devices-on-other-machines):

```sh
cat > gate.json <<'EOF'
{
  "listen": "192.0.2.40:48898",
  "routes": [{"netId": "192.0.2.30.1.1", "ip": "192.0.2.30"}],
  "forward": [{
    "target": "192.0.2.10.1.1", "address": "192.0.2.10", "source": "192.0.2.40.1.1",
    "rules": [{"clients": ["192.0.2.30.1.1"], "ports": [851], "access": "observe"}]
  }]
}
EOF
adsctl serve --config gate.json
```

The PLC needs a route for `192.0.2.40.1.1`. From the HMI:

```sh
adsctl read Main.speed -H 192.0.2.40 -t 192.0.2.10.1.1 --source 192.0.2.30.1.1
```

### Try sum commands and discovery without a device

```sh
adsctl serve --route 127.0.0.1.1.1=127.0.0.1 --discovery 127.0.0.1:48899 --symbol Main.a:INT:rw=1 --symbol Main.b:REAL:rw=2.5 --symbol Main.ro:INT=3
```

In another terminal:

```sh
export ADSCTL_HOST=127.0.0.1 ADSCTL_TARGET=127.0.0.1.1.1
adsctl discover 127.0.0.1
adsctl sum read Main.a Main.b Main.ro
adsctl sum write Main.a=5 Main.b=7.5 --yes
adsctl sum write Main.a=6 Main.ro=4 --yes      # Main.ro is refused, Main.a is written: exit code 7
```

### Find out why a device does not answer

```sh
adsctl doctor 192.0.2.10
```

### Use the router of this machine

```sh
adsctl symbols motor --local-router -t 192.0.2.10.1.1
```

### Add the first route with Secure ADS

With the certificate of [the recipe above](#use-secure-ads), and the fingerprint that the device shows:

```sh
export ADSCTL_TLS_CERT=adsctl-cert.pem ADSCTL_TLS_KEY=adsctl-key.pem ADSCTL_TLS_FINGERPRINT="$ROUTER_FINGERPRINT"
adsctl route add-secure 192.0.2.10 -t 192.0.2.10.1.1 --user Administrator --yes
adsctl info -H 192.0.2.10 -t 192.0.2.10.1.1
```

The first command asks for the password on the terminal. In a script, add `--password-file ~/.ads-password`, or `--password-file -` to read it from stdin.

### Restart TwinCAT and go on when it runs

```sh
adsctl system restart --yes --wait 5m && adsctl state --is run --wait 1m
```

### Reach a device for the first time

Find it, add a route to this machine, and see whether it works. adsctl asks for the password, which goes over the network in clear:

```sh
adsctl discover
adsctl route add-with-password 192.0.2.10 --user Administrator --insecure-send-password-in-clear --yes
adsctl info -H 192.0.2.10 -t 192.0.2.10.1.1
```

In a script, the password comes from a file only you can read. The variable names the file, not the password:

```sh
chmod 600 ~/.ads-password
adsctl route add-with-password 192.0.2.10 --user Administrator --insecure-send-password-in-clear --yes --password-file ~/.ads-password
ADSCTL_PASSWORD_FILE=~/.ads-password adsctl route add-with-password 192.0.2.10 --user Administrator --insecure-send-password-in-clear --yes
```

From a program that keeps passwords, it comes on stdin, and is in no file:

```sh
pass show plant/line1 | adsctl route add-with-password 192.0.2.10 --user Administrator --insecure-send-password-in-clear --yes --password-file -
```

### Let another machine in, and out again

```sh
adsctl route add engineering 192.0.2.40.1.1 192.0.2.40 --yes
adsctl route list
adsctl route remove engineering --yes && adsctl route list
```

### Exchange a recipe, and keep the old one

```sh
adsctl file list 'C:\Recipes\*'
adsctl file read 'C:\Recipes\7.xml' 7-old.xml
adsctl file write 'C:\Recipes\7.xml' 7-new.xml --overwrite --yes
```

In a script, repeat an upload only when the file is known to be as it was:

```sh
adsctl file write 'C:\Recipes\7.xml' 7-new.xml --overwrite --yes --format json | jq -r 'if .error then .error.file.target // .error.outcome else "written" end'
```

### Find the items of a sum write that failed

```sh
adsctl sum write Main.a=6 Main.ro=4 --yes --format json | jq -r '.result.items[] | select(.outcome != "accepted") | [.name, .outcome, .error.message] | @tsv'
```

### See how a sum write reached the variables

```sh
adsctl sum write Main.a=6 Main.b=8 --yes --allow-unverified-addresses --format json | jq -r .result.access      # handle or address
```

### Write only when an online change would be noticed

```sh
adsctl write Main.setpoint 21.5 --yes --require-online-change-detection      # exit 8 when the device has no counter
```

This narrows the time in which a change goes unnoticed. It does not close it.

### Call a method and look at what it returned

```sh
adsctl methods Main.pump                       # Start  speed: REAL, id: UDINT  BOOL  state: E_State  yes
adsctl call 'Main.pump#Start' speed=21.5 id=17 --yes
```

In a script, tell a call that failed from a method that said no:

```sh
if out=$(adsctl call 'Main.pump#Start' speed=21.5 id=17 --yes --format json); then
  [ "$(echo "$out" | jq .result.return.value)" = true ] || echo "the pump refused to start"
else
  echo "$out" | jq -r '.error | "\(.outcome): \(.message)"'      # only not_sent is safe to repeat
fi
```

`adsctl serve` has no methods to try this with.

### Is the PLC running?

```sh
adsctl state --is run > /dev/null || echo "not running, or no answer"
```

### Record a variable for a minute

```sh
adsctl watch Main.speed --cycle 10ms --duration 1m --format json | jq -r 'select(.type == "sample") | .record | [.time, .value] | @csv' > speed.csv
```

### Watch for days, through restarts of the PLC

```sh
adsctl watch Main.speed Main.state --reconnect --format json > samples.jsonl
jq -r 'select(.type == "gap") | .record | [.time, .name, .since, .reason.code] | @tsv' samples.jsonl      # where samples may be missing
```

### Record without a gap, or fail

```sh
adsctl watch Main.speed --cyclic --cycle 10ms --duration 1m --fail-on-gap --fail-on-overflow --format json > speed.jsonl || echo "not complete"
```

### Simulate two PLCs behind one address

```sh
cat > plant.json <<'EOF'
{
  "routes": [{"netId": "127.0.0.1.1.1", "ip": "127.0.0.1"}],
  "devices": [
    {"address": "192.0.2.10.1.1:851", "name": "PLC1", "symbols": [{"name": "Main.speed", "type": "REAL", "value": 21.5}]},
    {"address": "192.0.2.10.1.1:852", "name": "PLC2", "symbols": [{"name": "Main.speed", "type": "REAL", "value": 42}]}
  ]
}
EOF
adsctl serve --config plant.json
```

In another terminal:

```sh
adsctl read Main.speed -H 127.0.0.1 -t 192.0.2.10.1.1:851      # Main.speed = 21.5 (REAL)
adsctl read Main.speed -H 127.0.0.1 -t 192.0.2.10.1.1:852      # Main.speed = 42 (REAL)
```

### Wait for the next change

The first sample is usually the current value, the second the change:

```sh
adsctl watch Main.done --count 2 --duration 10m
```

### Find members by a pattern and read them

```sh
adsctl symbols 'Main.*.speed'
adsctl symbols 'Main.*.speed' --format json | jq -r '.result.symbols[].name' | tr '\n' '\0' | xargs -0 adsctl sum read --
adsctl read 'Main.list[1..4]'
```

The names come from the device. Behind `--` each is a name and never a flag, and `xargs -0` keeps a name with a space whole. Flags for the device, such as `-H`, go before the `--`.

A sum command takes at most 500 items.

### Write down each stop of the PLC

```sh
adsctl state --watch --format json | jq -r 'select(.type == "state") | .record | [.time, .adsStateName] | @csv' >> states.csv
```

### Read a symbol by its address

`adsctl symbols` gives the index group and offset:

```sh
adsctl symbols Main.counter                    # GROUP 0x4020, OFFSET 0x0, SIZE 2
adsctl read -g 0x4020 -o 0x0 --type INT        # 0x4020:0x0 = 6 (INT)
```

The address of a symbol can change when the PLC program does.

### Look at the process image

```sh
adsctl memory                                  # how large it is
adsctl read %IB0 %IX2.7 %QW4                   # inputs and outputs
adsctl watch %IX2.7                            # a line when the input changes
adsctl write %MD4:REAL 21.5 --yes              # nothing checks which variable is there
```

### Change some members, and leave the rest to the PLC

```sh
adsctl write Main.motor '{"speed": 30, "after": "T#5s"}' --members --yes
```

### Use a VARIANT

```sh
adsctl read Main.v                             # Main.v = 5 (VARIANT of INT)
adsctl write Main.v 2.5 --type LREAL --yes     # wrote Main.v = 2.5 (VARIANT of LREAL)
```

### Read several values from a device without sum commands

```sh
adsctl sum read Main.a Main.b --single-requests
```

### Read and change a structure

```sh
adsctl read Main.motor                         # Main.motor = {"on": true, "speed": 21.5, "state": "Running"} (ST_Motor)
adsctl write Main.motor.speed 30 --yes         # one member
adsctl write Main.motor '{"on": false, "speed": 0, "state": "Idle"}' --yes   # all of it
adsctl read Main.motor --format json | jq '.result.symbols[0].value.speed'
```

To try it without a device, use the configuration file in [serve.md](serve.md#configuration-file).

### Save a recipe and restore it

```sh
adsctl read Main.recipe --format json | jq -c '.result.symbols[0].value' > recipe.json
adsctl write Main.recipe "$(cat recipe.json)" --yes
```

jq before 1.7 rounds a `LINT` or `ULINT` beyond 53 bits. Save `hex` instead and write it with `--hex` where that matters.

### Restart the PLC program

```sh
adsctl control stop --yes && adsctl state --is stop --wait 30s
adsctl control run --yes && adsctl state --is run --wait 30s
```
