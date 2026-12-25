# Limitations

- **The first route needs a password in clear.** The other form that TwinCAT has uses a key that is the same everywhere, so it protects nothing, and adsctl does not offer it. Add the route on the device where that matters.
- **Discovery is IPv4 only**, and a search stays in the networks of this machine.
- **No structures, arrays, enumerations, `TIME` or dates.** You get and give their bytes in hex. A member with a symbol of its own can be read by its name.
- **`STRING` is Latin-1.** The code page of the device is not used, so other characters come out wrong; `hex` in the JSON output has the bytes.
- **One request for each symbol** in `read`; `sum read` uses one for all. adsctl does not promise for either that the values are from one PLC cycle.
- **Only two sum commands**: read (0xF080) and write (0xF081). Not the sum read-write (0xF082), nor 0xF083 to 0xF086.
- **No ReadWrite request** with your own index group and data, and `watch` takes names only.
- **No reconnecting.** `watch` ends when the connection is lost.
- **No secure ADS**, no ADS over MQTT, no TwinCAT router API.
- **IPv6** needs `--source`, because a NetID cannot be made from an IPv6 address.
- `serve` runs no PLC program, and has no symbol handles for structures' members, no data type upload and no route table.
- **Not tested against a real TwinCAT device.** The evidence is the containers in [TESTING.md](TESTING.md), among them Beckhoff's own .NET and C++ libraries. For routes, those containers show that the messages are right, not that a device installs the route; `route list`, `route add` and `route remove` ran only against a device made with go-ads. Try them on a device that is not in production first.
