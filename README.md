# eir

[![Release](https://img.shields.io/github/v/release/st0o0/eir?sort=semver&style=flat-square)](https://github.com/st0o0/eir/releases)
[![GHCR](https://img.shields.io/badge/ghcr.io-st0o0%2Feir-2496ED?style=flat-square&logo=docker&logoColor=white)](https://github.com/st0o0/eir/pkgs/container/eir)
[![License: MIT](https://img.shields.io/badge/License-MIT-green.svg?style=flat-square)](LICENSE)

Docker container network healer that automatically restores dependent containers
when their master restarts or is recreated. The Norse goddess of healing for
your container networks.

## The problem

When a "master" container (e.g. a VPN gateway like bifrost) is recreated or
restarted, every container using `network_mode: "service:<master>"` loses its
network connectivity. Docker does not reconnect dependents automatically, so they
sit there with a dead network stack until someone manually restarts them.

## The solution

eir watches master containers via the Docker event stream. When a master is
recreated or restarted, eir automatically restarts the dependent containers so
they re-attach to the master's fresh network namespace. No manual intervention,
no cron hacks, no downtime.

## Quick start

```yaml
services:
  eir:
    image: ghcr.io/st0o0/eir:latest
    container_name: eir
    restart: unless-stopped
    environment:
      EIR_MASTERS: bifrost
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
```

That's it. eir will watch the `bifrost` container and restart any container
whose `network_mode` points to it whenever bifrost is recreated or restarted.

### Docker socket access

eir needs the Docker socket to watch events and to recreate dependents. The
image runs as root, so the mount above works on every host without further
settings.

Access to the socket gives full control over the Docker daemon, and the `:ro`
flag on the mount does not limit that. eir needs this access to recreate
dependents.

If eir cannot connect to Docker, it logs the error and exits with a non-zero
code.

To run eir as a non-root user, set `user:` and add the group that owns the
socket on that host:

```yaml
    user: "65532:65532"
    group_add:
      - "999" # stat -c '%g' /var/run/docker.sock
```

Membership in that group is still full control over Docker; this only limits
what a compromised process can do inside the container.

#### Optional: socket proxy

Instead of mounting the socket into eir, you can put a socket proxy in front of
it and allow only the API areas eir uses. eir then needs no socket mount and
can run as any user:

```yaml
services:
  socket-proxy:
    image: tecnativa/docker-socket-proxy
    restart: unless-stopped
    environment:
      CONTAINERS: 1 # list and inspect containers
      POST: 1       # restart, stop, remove, create and start dependents
    volumes:
      - /var/run/docker.sock:/var/run/docker.sock:ro
    networks: [socket]

  eir:
    image: ghcr.io/st0o0/eir:latest
    restart: unless-stopped
    user: "65532:65532"
    environment:
      EIR_MASTERS: bifrost
      DOCKER_HOST: tcp://socket-proxy:2375
    networks: [socket]

networks:
  socket:
```

Events, ping and version are allowed by the proxy by default. Keep the proxy on
a network that only eir shares and never publish port `2375`.

This closes off the rest of the API (images, volumes, networks, exec, swarm),
but eir still has to create containers, and whoever can create containers can
still take over the host. Treat the proxy as a reduction, not as isolation.

## Requirements

Docker Engine 19.03 or newer (API version 1.40). Older daemons are rejected by the
Docker client library eir uses.

## Configuration

All configuration is via environment variables.

| Variable | Default | Purpose |
|---|---|---|
| `EIR_MASTERS` | *(required)* | Comma-separated list of master container names to watch |
| `EIR_DISCOVERY_MODE` | `inspect` | Discovery mode: `inspect` or `label` (see below) |
| `EIR_STABILIZE_WAIT` | `15s` | Wait after master start before healing dependents |
| `EIR_MAX_RETRIES` | `3` | Max retry attempts per dependent |
| `EIR_RETRY_BACKOFF` | `5s` | Initial backoff interval (exponential) |
| `EIR_LOG_LEVEL` | `info` | Log level: `debug`, `info`, `warn`, `error` |
| `EIR_LOG_FORMAT` | `text` | Log format: `text` or `json` |

### Multiple masters

```yaml
environment:
  EIR_MASTERS: bifrost,gluetun,tailscale
```

## Discovery modes

eir needs to know which containers depend on each master. Two modes are
available:

### inspect (default)

eir inspects all running containers and finds those whose `NetworkMode` is
`container:<master-id>`. This is fully automatic, no labels needed.

### label

In label mode, dependents opt in with a label:

```yaml
services:
  app:
    image: yourapp:latest
    network_mode: "service:bifrost"
    labels:
      eir.master: bifrost
```

Label mode is useful when inspect is too broad or when containers use indirect
network references.

## Recovery behavior

| Master event | eir action |
|---|---|
| Master **restarted** (same container ID) | `docker restart` each dependent after `EIR_STABILIZE_WAIT` |
| Master **recreated** (new container ID) | Recreate each dependent (stop → remove → create with new NetworkMode → start) after `EIR_STABILIZE_WAIT` |
| Master **stopped** | No action, eir waits for the master to return |

eir preserves each dependent's previous state: a dependent that was stopped
before the master event is recreated but left stopped. Failed heals are retried
with exponential backoff up to `EIR_MAX_RETRIES` times.

## Image

- Registry: `ghcr.io/st0o0/eir`
- Tags: `latest`, `MAJOR.MINOR`, and the exact `MAJOR.MINOR.PATCH` per release.
- Architectures: `linux/amd64`, `linux/arm64`.

## Building from source

```bash
# build the binary
go build -o eir ./cmd/eir

# run tests
go test ./...

# vet + lint (golangci-lint v2)
go vet ./...
golangci-lint run

# build the Docker image
docker build -t eir:local .
```

Commits follow [Conventional Commits](https://www.conventionalcommits.org/);
releases and the GHCR image are cut automatically by release-please.

## License

MIT (see [`LICENSE`](LICENSE)). eir is a pure-Go static binary; the built
image bundles no third-party GPL binaries. Its Go module dependencies are
permissively licensed (MIT/Apache-2.0); see [`NOTICE`](NOTICE).
