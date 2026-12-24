# Troubleshooting

Start with `adsctl info -v`. The first line of this table that fits is the place to look. Every command gives the same hints.

| What you see | What it means | What to do |
|---|---|---|
| Exit 4 or 5, `no TCP connection to the AMS router` | Nothing answers at `--host` | Check the address, the network, and that a firewall on the device lets in TCP port 48898 |
| Exit 4 or 5, `connected, but there was no answer at all` | The router dropped the request, almost always because it has no route to you | Add a route on the device for the AMS address in the hint and the IP address of your machine. Or set `--source` to the NetID the route has |
| Exit 6, `target machine not found (0x7)` | The router works; the NetID in `--target` is not its own | Take the NetID from the device |
| Exit 6, `target port not found (0x6)` | The device is right; nothing runs on this ADS port | The first PLC runtime is 851 in TwinCAT 3 and 801 in TwinCAT 2. It exists only after a PLC program is activated |
| `info` works, `symbols` ends with exit 6 or 8 | The port has no symbols | Use the port of the PLC runtime |
| Exit 6, `symbol not found (0x710)` | The name is wrong, or the program is not loaded | `adsctl symbols part` lists the names that have the part |
| Exit 6, `not permitted (0x704)` | The variable is read-only | `adsctl symbols` shows the flags |
| Exit 5 after other requests worked | The device is slow or the network loses packets | `--timeout 20s`; compare the response time in `adsctl info` |

## The connection breaks when another tool runs

An AMS router keeps one connection for an IP address. Two adsctl commands at the same time, or adsctl next to a TwinCAT installation on the same machine, take the connection from each other. Use one at a time, or another machine.

## watch prints nothing

- The value does not change: `--cyclic` gives a sample every cycle.
- The line at the end counts malformed frames: the .NET server of Beckhoff needs `--compat dotnet-notification-length`.

## watch loses samples

`[3 lost]` on a line, and the count at the end, are samples adsctl received and had to drop, because the output was slower than the device. Write to a file instead of a terminal, or use a longer `--cycle`. With `--fail-on-overflow` a loss is an error.

## Did my write happen?

Look at `outcome` in the error: [exitcodes.md](exitcodes.md#did-the-write-happen).

## Is it the device or adsctl?

`adsctl serve` is a device that is known to work. The same command against it shows whether the command line is right: [the first recipe](commands.md#try-it-without-a-device).
