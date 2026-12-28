# Troubleshooting

Start with `adsctl doctor` and the address of the device, or with `adsctl info -v`. The first line of this table that fits is the place to look. Every command gives the same hints.

| What you see | What it means | What to do |
|---|---|---|
| Exit 4 or 5, `no TCP connection to the AMS router` | Nothing answers at `--host` | Check the address, the network, and that a firewall on the device lets in TCP port 48898 |
| Exit 4 or 5, `connected, but there was no answer at all` | The router dropped the request, almost always because it has no route to you | Add a route for the AMS address in the hint and the IP address of your machine: on the device, or with [`adsctl route add-with-password`](commands.md#route-add-with-password). Or set `--source` to the NetID the route has |
| Exit 6, `target machine not found (0x7)` | The router works; the NetID in `--target` is not its own | `adsctl discover` with the address of the device gives its NetID |
| Exit 6, `target port not found (0x6)` | The device is right; nothing runs on this ADS port | The first PLC runtime is 851 in TwinCAT 3 and 801 in TwinCAT 2. It exists only after a PLC program is activated |
| `info` works, `symbols` ends with exit 6 or 8 | The port has no symbols | Use the port of the PLC runtime |
| Exit 6, `symbol not found (0x710)` | The name is wrong, or the program is not loaded | `adsctl symbols part` lists the names that have the part |
| Exit 6, `not permitted (0x704)` | The variable is read-only | `adsctl symbols` shows the flags |
| Exit 5 after other requests worked | The device is slow or the network loses packets | `--timeout 20s`; compare the response time in `adsctl info` |

## Secure ADS does not connect

| What you see | What it means | What to do |
|---|---|---|
| `tls_untrusted`, exit 4 | The router has another certificate than the one you named | Compare the fingerprint in the message with the one that the device shows. If they differ, somebody may be in between |
| `tls_no_common_version`, exit 4 | The router has only old cipher suites | [Set it to TLS 1.3](commands.md#secure-ads) |
| `tls_refused`, exit 9 | The router does not trust the certificate of adsctl, or has no route for `--source` | Add both on the device |
| `no Secure ADS connection`, exit 4 or 5 | Nothing answers on port 8016 | Check the address, the firewall, and that Secure ADS is on in the router |

## ADS over MQTT does not work

- **`no connection to the MQTT broker`**: the broker refused the connection, the login or the topics, or its certificate is not from `--mqtt-ca`. `-v` shows what happened. A certificate for another name needs `--mqtt-name`.
- **A timeout, and the broker is fine**: nobody answered. Compare the network name, letter by letter, and the NetID with `adsctl discover --mqtt`. The device also has to let the NetID in `--source` in.
- **The connection comes and goes**: somebody else uses the same `--mqtt-client-id`.

## ADS over a serial line does not work

- **`cannot use the serial port`**: the port does not exist, another program has it, or you may not use it. On Linux, the user usually has to be in the group `dialout`.
- **A timeout with the hint about this line**: speed, format or addresses differ from those of the device, two wires are not crossed, or the device does not speak ADS there.
- **Some requests work, and longer ones end the connection or are an error**: a request or an answer has 223 bytes at most.

## `--local-router` does not work

| What you see | What to do |
|---|---|
| `no AMS router at`, exit 4 or 5 | TwinCAT does not run on this machine, or its router is at another place: `--local-router=address` |
| `port_refused`, exit 4 | The router gives no AMS port: too many programs may be connected |
| Exit 6, `target machine not found (0x7)` | That router has no route to `--target` |

## discover finds nothing

- The device is in another network: a broadcast stays in its own. Ask for the address of the device: `adsctl discover 192.0.2.10`.
- A firewall drops UDP port 48899, on the device or on your machine. The answers come from port 48899 of the device to a port of adsctl.

## route add-with-password does not work

| What you see | What to do |
|---|---|
| `password_in_clear`, exit 2 | Nothing was sent. Read [what the flag means](commands.md#route-add-with-password) first |
| Exit 9, `login_refused`, `not permitted (0x704)` | The user name or password is wrong, or the user may not add routes |
| Exit 6, `invalid answer`, outcome `unknown` | Usually the same: some devices answer a wrong password that way |
| Exit 5, outcome `unknown` | No answer: check the address and UDP port 48899, then `adsctl info`, because the device may have the route |
| It is accepted, and `adsctl info` still gets no answer | The route is for another address: compare the source in `adsctl info -v` with the NetID and address in the answer, and set `--source` and `--route-address` |

## sum read or sum write ends with exit 8

The device has no sum commands. [`--single-requests`](commands.md#flags-of-the-commands-that-connect) sends a request for each item, and so do `adsctl read` and `adsctl write`.

With `no_handles`, `sum write` found that the device has no handles for symbols. `adsctl write` needs them too. [`--allow-unverified-addresses`](commands.md#sum-write) writes to addresses, which is safe only while nobody changes the PLC program.

## The connection breaks when another tool runs

An AMS router keeps one connection for an IP address. Two adsctl commands at the same time, or adsctl next to a TwinCAT installation on the same machine, take the connection from each other. Use one at a time, or another machine. With `adsctl watch --reconnect` they do so again and again.

## watch prints nothing

- The value does not change: `--cyclic` gives a sample every cycle.
- The line at the end counts malformed frames: the .NET server of Beckhoff needs `--compat dotnet-notification-length`.

## watch prints gaps

Samples may be missing there: the connection was lost, or the device ended the subscription. The reason is on the line. When it happens over and over, look for [another tool](#the-connection-breaks-when-another-tool-runs) on this machine. `stale_types` after a gap means that the device describes the type in another way than before, or not completely: start the command again.

## watch loses samples

`[3 lost]` on a line, and the count at the end, are samples adsctl received and had to drop, because the output was slower than the device. Write to a file instead of a terminal, or use a longer `--cycle`. With `--fail-on-overflow` a loss is an error.

## `does not tell the type of` a symbol

The device tells where the symbol is, and not what it is. `adsctl read` shows its bytes, and `adsctl write --hex` writes them. By [address](commands.md#read), `--type` says what it is.

## A warning that the device does not tell about online changes

adsctl looks for a change of the PLC program before it writes to a name, with a counter that TwinCAT 3 has: `TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt`. The device does not have it. The value was written unless an error follows. Do not write while someone changes the program, or use [`--require-online-change-detection`](commands.md#online-changes) to write nothing then. A simulated device has the counter when you add it: `adsctl serve --symbol TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt:UDINT:rw`.

## call ends with an error

| What you see | What to do |
|---|---|
| `outcome: unknown` | The method may have run, also when the device answered with an ADS error. Look at the state of the machine first |
| `result_unavailable`, exit 7 | The device acknowledged the call. Do not call again to get the result |
| `method_not_found`, exit 6 | `adsctl methods` lists what the device describes. In the PLC program, the method needs the attribute `TcRpcEnable` |
| `no_online_change_detection`, exit 8 | Nothing was called. The device has no counter of online changes. While nobody changes the PLC program, use [`--allow-undetected-online-change`](commands.md#call) |
| `unsupported_type`, exit 8 | Nothing was called. `adsctl methods` shows the input or output that adsctl cannot convert |
| Exit 5, outcome `unknown` | The method took longer than `--timeout`, or the answer was lost. It may still be running |

## Did my write happen?

Look at `outcome` in the error: [exitcodes.md](exitcodes.md#did-the-write-happen).

## A file command fails

| What you see | What to do |
|---|---|
| `the device has no files at AMS port 10000` | The device is not a TwinCAT system with this service, or it does not let this client use it |
| `file_not_found`, exit 6 | `adsctl file list` shows what is there. Put the path in quotes: a shell changes backslashes |
| `file_exists`, exit 6 | Nothing was replaced. `--overwrite` does that |
| `file_content`, exit 6 | The device reported a success and has something else. Look for a full disk |
| Outcome `unknown` | Look at the file before you try again: [what happened to the file](exitcodes.md#what-happened-to-the-file) |

## Is it the device or adsctl?

`adsctl serve` is a device that is known to work. The same command against it shows whether the command line is right: [the first recipe](commands.md#try-it-without-a-device).
