# dc-ems

dc-ems is the backend of the data-centre environment monitoring app (the React app in this repository) and of the DC microgrid supervision app ([dc-microgrid-app](https://github.com/ion-intelligent-electricity/dc-microgrid-app)). It is one Go binary. It runs on a Raspberry Pi 5, a thin client or a 512 MB BeagleBone Black, inside the plant network, without internet.

It polls every device once a second, keeps the live values, stores their history, accounts energy, raises alarms, tells people about them and carries out operator commands. It serves HTTPS (a REST API, JSON-RPC 2.0, a WebSocket with live updates, `/health`, `/metrics` and the built web apps), an OCPP 1.6J central system for charge points, an SNMP agent, an SNMP trap receiver and an SNTP time server.

## What it does

- **Devices.** One driver per protocol, each device in its own loop. A failing device never holds up another.
  - iON Smart Relay over its LAN REST API ([`pkg/ionlan`](pkg/ionlan), a standalone client written against the HANbreaker firmware), including its clock and SNTP settings.
  - Modbus TCP and RTU, described by a register map file per device model. Maps for Deye hybrid and string inverters are included, with the BMS block and fault codes of a Pylontech battery (such as the site's Force H3 on a Deye SUN-30K) read through the inverter.
  - SunSpec inverters, meters and batteries. dc-ems finds their models when it connects, and can limit power and set battery modes (models 704, 123, 124), every write read back.
  - Energy meters by model with [mbmd](https://github.com/volkszaehler/mbmd)'s register definitions: Eastron SDM, Janitza, ABB, DZG and others.
  - evcc: the site's power flows, the loadpoints, the charge and battery modes, the loadpoints' maximum current, and its tariffs.
  - OCPP 1.6J charge points, through dc-ems's own central system ([ocpp-go](https://github.com/lorenzodonini/ocpp-go)) on the plant LAN only: sessions, meter values, start, stop, current limits.
  - SNMP v1, v2c and v3, with an OID map per device model, scalars and tables. Maps for the UPS-MIB (RFC 1628) and for APC, Eaton, Raritan, ServerTech, Vertiv/Geist and CyberPower rack PDUs are included.
  - A simulator for demos and tests, including a charge point that connects to the central system. Its values are always flagged `simulated`.
- **Data model.** Every value has a time and a quality: `good`, `stale`, `bad` or `simulated`.
- **History.** SQLite in WAL mode with full sync, so a power cut cannot corrupt it. Raw samples for 7 days, one-minute aggregates for a year, CSV export.
- **Energy.** kWh per meter in 15-minute slots for 10 years, from counters or integrated power, as evcc's metrics; costs at each slot's tariff (fixed, time of use with seasons, or evcc's dynamic prices); plans that run loads in the cheapest slots with evcc's planner; circuits that keep charge points within the ratings above them, as evcc's circuit tree.
- **Reports.** The site report as a PDF for any period, and scheduled daily, weekly or monthly, archived and e-mailed.
- **Floor plans.** Drawings of the site with live markers.
- **Alarms.** Limits with deadband and delays, state alarms, communication loss, SNMP traps. Acknowledge, shelve, history. They survive a restart. Schedules ignore or silence chosen alarms at set times, such as door contacts during office hours or a maintenance window.
- **Notifications.** E-mail, SMS through a gateway on the LAN, webhooks and SNMP traps, with a delay, repeats and escalation levels. Every message is in the notification log.
- **Commands.** Checked by role, confirmation, parameters, device communication and, for DC sectors, the controller's own rules. Every command is logged and expires if it cannot be sent in time. Timers send commands at set times.
- **Audit trail.** The event journal is a hash chain, keyed with a secret. `dc-ems audit verify` finds any changed, removed or reordered entry.
- **Self-monitoring.** The EMS raises alarms about its own database, disk space, historian, journal, notification channels and clock, and about unexpected restarts.
- **SNMP agent.** Network management systems read every point and the active alarms through SNMPv2-MIB, ENTITY-MIB, ENTITY-SENSOR-MIB and [SEMITRONICA-DC-EMS-MIB](deploy/mibs/SEMITRONICA-DC-EMS-MIB.txt).
- **Time.** An SNTP server for the plant LAN, a check of the host clock against upstream servers, and the relays' SNTP settings.
- **DC microgrid module** (optional): VDE SPEC 90037 voltage bands (Table 7.1, 540 V or 650 V variant), operating states (Table 7.2), the sector pre-charge state machine (Table 9.1), insulation and residual current alarms.
- **Environment module** (optional): zones, dew point, PUE.
- **Security.** Local users with argon2id passwords, four roles, httpOnly session cookies, CSRF tokens, login throttling, TLS, LAN-only binding.

## Quick start

With Go 1.26 or later:

```sh
cd backend
mkdir -p var
cat > var/secrets.yaml <<'EOF'
secrets: { snmp_ro: demo-ro, snmp_traps: demo-traps, webhook_key: demo-webhook-key }
bootstrap_admin: { username: admin, password: "a long demo password" }
EOF
chmod 600 var/secrets.yaml
go run ./cmd/dc-ems run --config deploy/simulator.yaml
```

Open <https://127.0.0.1:8443/api/v1/site> after logging in, or point a front end at it (see below). The simulator configuration runs:

- a DC bus with three sectors;
- a two-aisle server room with a UPS, leak, smoke and door contacts, and dry contacts;
- a charge point on the OCPP central system (127.0.0.1:18887), a vehicle that plugs into it, and a 7.4 kW car park feeder that limits it;
- energy accounting, a made-up time-of-use tariff, a plan, a floor plan and daily and monthly reports;
- notifications as dry runs (they are logged; nothing leaves the machine);
- timers;
- the SNMP agent on 127.0.0.1:16161 (community `demo-ro`), the trap receiver on 16162 and the SNTP server on 11123.

```sh
snmpwalk -v2c -c demo-ro 127.0.0.1:16161 1.3.6.1.4.1.67518.2   # SEMITRONICA-DC-EMS-MIB
go test -race ./...     # unit tests and the end-to-end test
```

## Layout

| Path | What |
|---|---|
| `cmd/dc-ems` | The command: `run`, `validate`, `user add/passwd/list`, `audit verify`, `version` |
| `internal/config` | `config.yaml`, register and OID maps, secrets; strict parsing and validation |
| `internal/model`, `internal/hub` | Values, quality flags, the live table |
| `internal/collector` | One polling loop per device, health, staleness |
| `internal/adapter/...` | Drivers: `ionrelay`, `modbusdev`, `sunspec` (with the SunSpec model definitions), `mbmd`, `evcc`, `ocpp` (the central system and its stations), `snmpdev`, `sim` |
| `internal/historian` | Raw and one-minute tiers, queries, summaries, CSV |
| `internal/energy` | Energy accounting in 15-minute slots |
| `internal/tariff`, `internal/planner`, `internal/plan` | Tariffs and their slot prices; evcc's planner; plans |
| `internal/circuit` | Circuits and the limits of their loads |
| `internal/report` | The site report and its schedules |
| `internal/alarm` | Rules and the alarm list |
| `internal/schedule` | Alarm schedules |
| `internal/notification` | Policies, channels, the notification log |
| `internal/command`, `internal/timer` | Command checks and the command log; timers |
| `internal/journal` | The event journal and its hash chain |
| `internal/selfmon`, `internal/sysclock` | The EMS's own health; the kernel clock state |
| `internal/snmp` | The SNMP agent, the trap receiver and the trap channel |
| `internal/sntp` | The SNTP server, client and clock monitor |
| `internal/auth` | Users, sessions, roles |
| `internal/dcgrid` | VDE SPEC 90037 tables, the pre-charge state machine, sector checks |
| `internal/envmon` | Zones, dew point, PUE |
| `internal/api` | HTTPS, REST, JSON-RPC, WebSocket, static files |
| `pkg/ionlan` | The iON Smart Relay LAN client |
| `deploy/` | Example configs, register and OID maps, the MIB, a demo floor plan, the systemd unit |
| `tools/` | The generators of the Deye and PDU maps |

## Documentation

- [Installation](docs/install.md): Raspberry Pi 5 and thin clients.
- [Operator manual](docs/operator-manual.md).
- [Notifications](docs/notifications.md): channels, policies, alarm schedules, timers.
- [Drivers](docs/drivers.md): Deye with Pylontech, SunSpec, mbmd, evcc, OCPP, SNMP devices and PDUs.
- [Energy](docs/energy.md): the energy accounting, tariffs, plans and circuits.
- [Floor plans and reports](docs/floorplans-and-reports.md).
- [Tender compliance](docs/tender.md): the requirements found, and what dc-ems does for each.
- [Register maps](docs/register-maps.md): adding a Modbus device.
- [SNMP](docs/snmp.md): the agent, the MIB, traps.
- [Time](docs/time.md): the SNTP server and the clock checks.
- [Security](docs/security.md).
- [API](docs/api.md).

## Front ends

- **This repository's app** (`/data-centers/`) shows the whole site on one dashboard: environment, power (UPS, inverters and batteries, evcc, charge points, circuits, relays, the DC microgrid and its sectors, PUE), security contacts and dry contacts. It also has the alarms, energy, floor plan, reports, devices, notifications, system and users pages.
- **dc-microgrid-app** has a Live/Simulator switch. In Live mode it shows the gateway's DC bus and sectors and sends sector commands to it.

During development, run the Vite dev server and add its origin to `server.trusted_origins` (the simulator config already lists the usual ones). The dev servers proxy `/api` to the backend.
