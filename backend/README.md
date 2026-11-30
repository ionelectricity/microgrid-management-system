# dc-ems

dc-ems is the backend of the data-centre environment monitoring app (the React app in this repository) and of the DC microgrid supervision app ([dc-microgrid-app](https://github.com/ion-intelligent-electricity/dc-microgrid-app)). It is one Go binary. It runs on a Raspberry Pi 5, a thin client or a 512 MB BeagleBone Black, inside the plant network, without internet.

It polls every device once a second, keeps the live values, stores their history, raises alarms and carries out operator commands. It serves HTTPS: a REST API, JSON-RPC 2.0, a WebSocket with live updates, `/health`, `/metrics`, and the built web apps.

## What it does

- **Devices.** One driver per protocol, each device in its own loop. A failing device never holds up another.
  - iON Smart Relay over its LAN REST API ([`pkg/ionlan`](pkg/ionlan), a standalone client written against the HANbreaker firmware).
  - Modbus TCP and RTU, described by a register map file per device model.
  - A simulator for demos and tests. Its values are always flagged `simulated`.
- **Data model.** Every value has a time and a quality: `good`, `stale`, `bad` or `simulated`.
- **History.** SQLite in WAL mode with full sync, so a power cut cannot corrupt it. Raw samples for 7 days, one-minute aggregates for a year, CSV export.
- **Alarms.** Limits with deadband and delays, state alarms, communication loss. Acknowledge, shelve, history. They survive a restart.
- **Commands.** Checked by role, confirmation, parameters, device communication and, for DC sectors, the controller's own rules. Every command is logged and expires if it cannot be sent in time.
- **DC microgrid module** (optional): VDE SPEC 90037 voltage bands (Table 7.1, 540 V or 650 V variant), operating states (Table 7.2), the sector pre-charge state machine (Table 9.1), insulation and residual current alarms.
- **Environment module** (optional): zones, dew point, PUE.
- **Security.** Local users with argon2id passwords, four roles, httpOnly session cookies, CSRF tokens, login throttling, TLS, LAN-only binding.

## Quick start

With Go 1.26 or later:

```sh
cd backend
mkdir -p var
printf 'secrets: {}\nbootstrap_admin: { username: admin, password: "a long demo password" }\n' > var/secrets.yaml
chmod 600 var/secrets.yaml
go run ./cmd/dc-ems run --config deploy/simulator.yaml
```

Open <https://127.0.0.1:8443/api/v1/site> after logging in, or point a front end at it (see below). The simulator configuration runs a DC bus with three sectors and a two-aisle server room.

```sh
go test -race ./...     # unit tests and the end-to-end test
```

## Layout

| Path | What |
|---|---|
| `cmd/dc-ems` | The command: `run`, `validate`, `user add/passwd/list`, `version` |
| `internal/config` | `config.yaml`, register maps, secrets; strict parsing and validation |
| `internal/model`, `internal/hub` | Values, quality flags, the live table |
| `internal/collector` | One polling loop per device, health, staleness |
| `internal/adapter/...` | Drivers: `ionrelay`, `modbusdev`, `sim` |
| `internal/historian` | Raw and one-minute tiers, queries, CSV |
| `internal/alarm` | Rules and the alarm list |
| `internal/command` | Command checks and the command log |
| `internal/auth` | Users, sessions, roles |
| `internal/dcgrid` | VDE SPEC 90037 tables, the pre-charge state machine, sector checks |
| `internal/envmon` | Zones, dew point, PUE |
| `internal/api` | HTTPS, REST, JSON-RPC, WebSocket, static files |
| `pkg/ionlan` | The iON Smart Relay LAN client |
| `deploy/` | Example configs, register maps, systemd unit |

## Documentation

- [Installation](docs/install.md): Raspberry Pi 5 and thin clients.
- [Operator manual](docs/operator-manual.md).
- [Register maps](docs/register-maps.md): adding a Modbus device.
- [Security](docs/security.md).
- [API](docs/api.md).

## Front ends

- **This repository's app** (`/data-centers/`) reads the live values, alarms and history from the API.
- **dc-microgrid-app** has a Live/Simulator switch. In Live mode it shows the gateway's DC bus and sectors and sends sector commands to it.

During development, run the Vite dev server and add its origin to `server.trusted_origins` (the simulator config already lists the usual ones). The dev servers proxy `/api` to the backend.
