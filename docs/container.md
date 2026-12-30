# The container image

`ghcr.io/otfabric/adsctl` is adsctl for Linux on amd64 and arm64. Its main use is a simulated PLC for the tests of a program in any language: no TwinCAT, no controller and no installation.

## Try it

```sh
docker run --rm --name plc -p 127.0.0.1:48898:48898 ghcr.io/otfabric/adsctl:0.24.0 \
  serve --listen 0.0.0.0:48898 --project /example/Tank.tmc --scenario /example/scenario.json \
  --project-writable --insecure-allow-any-client
```

That is [a tank](example/README.md) that fills and drains. Your client needs these:

| | |
|---|---|
| IP address and TCP port | `127.0.0.1`, 48898 |
| AMS address of the PLC | `127.0.0.1.1.1`, port 851 |
| AMS NetID of its own | any |

```sh
adsctl read Main.fbTank -H 127.0.0.1 -t 127.0.0.1.1.1
```

For your own project, mount a directory with its `.tmc` file and a [scenario](serve.md#a-scenario): `-v "$PWD/plc:/plc:ro"`, and `--project /plc/Plc.tmc --scenario /plc/scenario.json`. The user of the image, 65532, has to be able to read them.

## Who gets in

**Nobody, unless you say so.** Without `--route` or `--insecure-allow-any-client`, `serve` does not start.

| | What it checks | What it is worth |
|---|---|---|
| `--insecure-allow-any-client` | Nothing | Whoever reaches the port reads and, with `--project-writable`, writes. Publish the port on `127.0.0.1` only, or use a network of its own |
| `--route netid=ip` | The AMS NetID that a client claims, and the IP address it comes from | **No authentication.** Both are claims on a network that others can use, and nothing is encrypted. It keeps out mistakes |
| `--tls-cert`, `--tls-peer`, with `--route` | The certificate of the client, by its fingerprint or its CA | Proof of who the client is, and encryption: [Secure ADS](serve.md#secure-ads) |

Docker replaces the address of a client that comes through a published port, often by that of its bridge. A `--route` then has to name that one, and holds for every client that comes that way. Containers in one Docker network see each other's own addresses.

With Secure ADS, the certificate and its key are files like the project:

```sh
docker run --rm --name plc -v "$PWD/plc:/plc:ro" -p 127.0.0.1:8016:8016 ghcr.io/otfabric/adsctl:0.24.0 \
  serve --listen 0.0.0.0:8016 --project /plc/Plc.tmc --route "192.0.2.30.1.1=$GATEWAY" \
  --tls-cert /plc/device-cert.pem --tls-key /plc/device-key.pem --tls-peer "192.0.2.30.1.1=$CLIENT_FINGERPRINT"
```

`$GATEWAY` is the address that Docker gives such clients, and `$CLIENT_FINGERPRINT` that of the certificate of the client. The health check of the image looks at port 48898. With another port, add `--no-healthcheck`, and use `docker exec plc /adsctl serve --check --listen 127.0.0.1:8016`.

## In CI

Name the image by its digest. A version is never replaced here, and the digest makes that something your workflow checks and does not have to believe. The [notes of each release](https://github.com/otfabric/adsctl/releases) have it.

GitHub Actions:

```yaml
jobs:
  test:
    runs-on: ubuntu-latest
    env:
      PLC_IMAGE: ghcr.io/otfabric/adsctl:0.24.0@sha256:<digest from the release notes>
    steps:
      - uses: actions/checkout@v7
      - name: Start the simulated PLC
        run: |
          docker run -d --name plc --read-only --cap-drop ALL -v "$PWD/plc:/plc:ro" -p 127.0.0.1:48898:48898 "$PLC_IMAGE" \
            serve --listen 0.0.0.0:48898 --project /plc/Plc.tmc --scenario /plc/scenario.json --project-writable --insecure-allow-any-client
          docker exec plc /adsctl serve --check --timeout 30s
      - run: make test   # your tests, against 127.0.0.1:48898
      - if: always()
        run: docker logs plc
```

GitLab CI, where the service has a name of its own:

```yaml
test:
  services:
    - name: ghcr.io/otfabric/adsctl:0.24.0@sha256:<digest from the release notes>
      alias: plc
      command: [serve, --listen, "0.0.0.0:48898", --project, /example/Tank.tmc, --scenario, /example/scenario.json, --insecure-allow-any-client]
  script:
    - make test   # against plc:48898
```

`serve --check` waits until the PLC accepts connections, for at most `--timeout`, and has the exit code 0 then and 4 otherwise. The image does the same as its health check, every 10 seconds. Each check is a connection, so the output of `serve` has a `ConnectionAccepted` and a `ConnectionClosed`, or a `ConnectionRefused`, from `127.0.0.1`.

`docker stop` ends it in order: it closes the connections, and the exit code is 0.

## What is in it

- The binary of the release for the platform, the example, and the licences. There is no shell and no package manager.
- It runs as the user 65532 and writes no file, so `--read-only --cap-drop ALL` works.
- The tag is the version of adsctl. There is no `latest`. Every image has build provenance: `gh attestation verify oci://ghcr.io/otfabric/adsctl:0.24.0 -R otfabric/adsctl`.
- All other commands work too: `docker run --rm ghcr.io/otfabric/adsctl:0.24.0 --help`. A command that reaches a real device comes from the address of the container or, through Docker, of its host, and the route of the device has to name that.

It is a simulator. It runs no PLC program, and nothing here was compared with a TwinCAT. The images of [ads-interop](https://github.com/otfabric/ads-interop) are something else: they are for the tests of these projects.
