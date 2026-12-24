# Limitations

- **No discovery and no routes.** adsctl cannot search for devices or add a route to one: go-ads v0.1.0 has neither. Add the route with the tools of TwinCAT.
- **No structures, arrays, enumerations, `TIME` or dates.** You get and give their bytes in hex. A member with a symbol of its own can be read by its name.
- **`STRING` is Latin-1.** The code page of the device is not used, so other characters come out wrong; `hex` in the JSON output has the bytes.
- **One request for each symbol.** `read` with several names does not use the sum commands of ADS, so the values are not from one PLC cycle.
- **No ReadWrite request** with your own index group and data, and `watch` takes names only.
- **No reconnecting.** `watch` ends when the connection is lost.
- **No secure ADS**, no ADS over UDP or MQTT, no TwinCAT router API.
- **IPv6** needs `--source`, because a NetID cannot be made from an IPv6 address.
- `serve` runs no PLC program, and has no symbol handles for structures' members, no data type upload and no sum commands.
- **Not tested against a real TwinCAT device.** The evidence is the containers in [TESTING.md](TESTING.md), among them Beckhoff's own .NET and C++ libraries.
