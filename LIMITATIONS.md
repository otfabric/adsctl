# Limitations

- **The first route needs a password in clear.** The other form that TwinCAT has uses a key that is the same everywhere, so it protects nothing, and adsctl does not offer it. Add the route on the device where that matters.
- **Discovery is IPv4 only**, and a search stays in the networks of this machine.
- **Structures are written as a whole**, and only when that is safe: not pointers, references, unions, function blocks, or structures with bytes that no member explains. Write their members one by one ([docs/commands.md](docs/commands.md#write)).
- **`TIME` and dates are numbers**, those the device keeps, and only when the device describes them; bytes in hex otherwise.
- **A type table can be outdated.** adsctl checks the version of the PLC program after a read, before a write, and once a second while it watches. A change between that check and the write is not seen, nor are exactly 256 changes. `watch` can print values under the wrong names for up to a second after a change.
- **The type table and the symbol table have to fit one answer** of at most 16 MiB.
- **A value of more than 16 MiB as JSON** is shown as bytes in hex.
- **`sum write` with elementary types only** does not notice a change of the PLC program between the lookup of an address and the write.
- **No structures by index group and offset**, except as bytes, and no command that lists the types.
- **`STRING` is Latin-1.** The code page of the device is not used, so other characters come out wrong; `hex` in the JSON output has the bytes.
- **One request for each symbol** in `read`; `sum read` uses one for all. adsctl does not promise for either that the values are from one PLC cycle.
- **Only two sum commands**: read (0xF080) and write (0xF081). Not the sum read-write (0xF082), nor 0xF083 to 0xF086.
- **No ReadWrite request** with your own index group and data, and `watch` takes names only.
- **No reconnecting.** `watch` ends when the connection is lost.
- **No secure ADS**, no ADS over MQTT, no TwinCAT router API.
- **IPv6** needs `--source`, because a NetID cannot be made from an IPv6 address.
- `serve` runs no PLC program, and has no route table. Its structures have the default alignment of TwinCAT 3, and no unions, pointers or function blocks.
- **Not tested against a real TwinCAT device.** For structures, the evidence is one structure, one array, one enumeration and one alias of Beckhoff's .NET server, and adsctl's own simulator for the rest, such as nested structures. The evidence is the containers in [TESTING.md](TESTING.md), among them Beckhoff's own .NET and C++ libraries. For routes, those containers show that the messages are right, not that a device installs the route; `route list`, `route add` and `route remove` ran only against a device made with go-ads. Try them on a device that is not in production first.
