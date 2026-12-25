# The simulator

`adsctl serve` is an ADS device with virtual symbols, for development and tests. It runs no PLC program: a value changes only when a client writes it. It prints its connections and the changes clients make, until Ctrl-C or SIGTERM.

| Flag | Default | Meaning |
|---|---|---|
| `--listen` | `127.0.0.1:48898` | TCP address. Port 0 takes a free one, which the first line names |
| `--discovery` | off | UDP address at which it answers `adsctl discover`, such as `127.0.0.1:48899`. To be found by a broadcast, `:48899` |
| `--address` | `127.0.0.1.1.1:851` | AMS address of the device |
| `--name` | `adsctl` | Name of the device, at most 16 bytes |
| `--symbol` | | `name:type[:rw][=value]`, repeatable |
| `--route` | | `netid=ip`, a client to let in, repeatable |
| `--config` | | JSON file |
| `--allow-control` | off | Clients can change the ADS state |
| `--insecure-allow-any-client` | off | Lets in every client that can reach the server |
| `--compat` | none | `dotnet-add-notification`: accept the subscriptions of the .NET client of Beckhoff, which leaves out the reserved bytes |

- **Clients.** Only clients with a route get in: the NetID they use and the IP address they connect from. ADS can prove neither, so this keeps out mistakes, not attackers. Without `--route`, routes in the file or `--insecure-allow-any-client`, `serve` does not start.
- **Discovery.** With `--discovery` it says its NetID, name and version to whoever asks, without a route. It refuses requests to add a route: its routes are those it starts with.
- **Symbols.** Without `rw`, clients cannot write a symbol. Without a value it is zero. The values are those of [`adsctl write`](commands.md#write).

```sh
adsctl serve --route 192.0.2.30.1.1=192.0.2.30 --listen 192.0.2.10:48898 --address 192.0.2.10.1.1:851 \
  --symbol Main.speed:REAL:rw=21.5 --symbol Main.running:BOOL=true
```

## Configuration file

`--config device.json` has the same things, and also comments, versions and types that adsctl does not know:

```json
{
  "address": "192.0.2.10.1.1:851",
  "name": "Plc30 App",
  "version": {"major": 3, "minor": 1, "build": 4024},
  "routes": [{"netId": "192.0.2.30.1.1", "ip": "192.0.2.30"}],
  "symbols": [
    {"name": "Main.speed", "type": "REAL", "value": "21.5", "writable": true, "comment": "m/s"},
    {"name": "Main.motor", "type": "ST_Motor", "hex": "0100000000002c42"}
  ]
}
```

- Every key is optional; an unknown key is an error.
- `value` is text, also for a number. `hex` is the bytes of a symbol of any type, and sets its size. A symbol has one of them, or none.
- `--address` and `--name` replace what the file says; `--symbol` and `--route` add to it.
- The file has at most 16 MiB.

The output with `--format json` is in [json-output.md](json-output.md#serve).
