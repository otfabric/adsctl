# Testing

| Command | What it does |
|---|---|
| `make check` | Everything the pull request gate runs, except the release platforms |
| `make test` | Tests with the race detector |
| `make coverage coverage-pkg-check` | The coverage gates: 85 % in total, 70 % per package |
| `make build-all` | Compiles for every release platform into `release/` |

No test needs hardware or a network.
