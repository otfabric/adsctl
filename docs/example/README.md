# A tank

A small TwinCAT project and what happens in it, for [serve](../serve.md#a-scenario) and for `adsctl generate go`. The [container image](../container.md) has both files in `/example`.

- [Tank.tmc](Tank.tmc) describes the types, the symbols and one method of a PLC project. **It was written by hand. TwinCAT did not make it**, and there is no PLC program behind it.
- [scenario.json](scenario.json) says what the values do: the level goes up and down, a method answers, and four things go wrong.

Both are copies from [go-ads](https://github.com/otfabric/go-ads/tree/main/examples/twin). You may use and change them, under the [licence](../../LICENSE) of this repository.
