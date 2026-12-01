# API

Everything is served over HTTPS on one port. JSON keys are camelCase. Entity times (alarms, events, users) are RFC 3339 UTC strings. Time-series times (`ts`) are Unix milliseconds.

Errors are RFC 7807 problem documents:

```json
{ "type": "about:blank", "title": "Forbidden", "status": 403, "detail": "this needs the operator role or higher" }
```

## Authentication

| | |
|---|---|
| `POST /api/v1/auth/login` | `{"username","password"}` → `{"user","csrfToken","expiresAt"}` and the session cookie. 401 on bad credentials, 429 with `Retry-After` while throttled. |
| `POST /api/v1/auth/logout` | Ends the session. |
| `GET /api/v1/auth/me` | The current user and CSRF token. 401 when logged out. |
| `POST /api/v1/auth/password` | `{"currentPassword","newPassword"}`. |

Send the CSRF token in `X-CSRF-Token` on every POST, PATCH and DELETE.

## Reading

| | Role | |
|---|---|---|
| `GET /health` | none | `{"status": "ok"\|"degraded"\|"down", "devices": {...}, "database", "simulated"}` |
| `GET /metrics` | allowed networks | Prometheus text format |
| `GET /api/v1/site` | viewer | Site, modules, devices, point metadata, alarm rules |
| `GET /api/v1/devices` | viewer | Device health: status, last poll, last error, latency, actions |
| `GET /api/v1/devices/{id}` | viewer | One device and its live points |
| `GET /api/v1/points?keys=a,b` or `?device=x` | viewer | `{"version", "points": [{"key","value","unit","ts","quality"}]}` |
| `GET /api/v1/history?points=a,b&from=-1h&to=&step=` | viewer | Trend buckets per point |
| `GET /api/v1/history.csv?...` | viewer | The same as CSV |
| `GET /api/v1/alarms` | viewer | The alarm list |
| `GET /api/v1/alarms/history?from&to&severity&point&limit` | viewer | Past occurrences |
| `GET /api/v1/alarms/rules` | viewer | Every rule with its limits |
| `GET /api/v1/events?from&to&kind=alarm,command&source&actor&limit&before` | viewer | The event journal, newest first. `actor` filters by user name. |
| `GET /api/v1/commands?from&to&target&limit&before` | viewer | The command log, newest first |
| `GET /api/v1/dc` | viewer | Bus, bands, operating state, sectors with their allowed commands |
| `GET /api/v1/env` | viewer | Zones with their points and alarm limits, PUE |
| `GET /api/v1/notifications?from&to&alarm&channel&status&limit&before` | viewer | The notification log, newest first |
| `GET /api/v1/notifications/status` | viewer | Channels with their last result, policies, followed alarms with the next message due, alarm schedules |
| `GET /api/v1/schedules` | viewer | Alarm schedules and whether each is active now |
| `GET /api/v1/timers` | viewer | Timers with their next and last run |
| `GET /api/v1/energy?from&to&step=15m\|1h\|1d\|1mo&meters=a,b` | viewer | Energy per meter and step of the site's time, with the slot in progress: `{"from","to","step","series":[{"meter","buckets":[{"ts","energy","returnEnergy","cost","slots","expected","partial","recovered","live"}],"energy","returnEnergy","cost"}],"groups","currency"}`. Default today in 15-minute steps; a 15-minute step spans at most 93 days, an hour 400. |
| `GET /api/v1/energy.csv?...` | viewer | The same as CSV, one row per meter and step |
| `GET /api/v1/energy/meters` | viewer | The meters: found by name, configured, or with stored slots only (`active: false`) |
| `GET /api/v1/tariffs?from&to` | viewer | The grid and feed-in tariffs: source, price now, time-of-use period, rates (default the next 24 hours, at most 8 days) |
| `GET /api/v1/plans` | viewer | Plans with their deadline, time run, planned slots and last command |
| `GET /api/v1/circuits` | viewer | Circuits with their ratings, limits in force and loads |
| `GET /api/v1/floorplans` | viewer | Floor plans and their markers |
| `GET /api/v1/floorplans/{id}/image` | viewer | The plan's image; an SVG with a content security policy that forbids scripts |
| `GET /api/v1/reports` | viewer | Report schedules (next, last) and the archive |
| `GET /api/v1/reports/site.pdf?from&to` | viewer | The site report for a period, at most 366 days (default the last seven days from midnight) |
| `GET /api/v1/reports/archive/{name}` | viewer | An archived report |
| `GET /api/v1/system` | viewer | Version, start time, clock state, journal statistics, SNMP agent and trap receiver, SNTP server and upstream servers |
| `GET /api/v1/audit` | viewer | The audit chain head: `{"id", "hash", "keyed"}` |
| `GET /api/v1/audit/verify` | maintenance | Recomputes the chain: `{"ok", "checked", "legacy", "startAfter", "firstId", "lastId", "head", "brokenAt", "problem", "keyed", "duration"}` |

`GET /api/v1/site` lists the modules in use (`dcgrid`, `envmon`, `notifications`, `snmpAgent`, `snmpTraps`, `sntpServer`, `sntpMonitor`, `timers`, `alarmSchedules`) and the web apps served (`apps`: `[{"app": "dc-microgrid", "path": "/dc-microgrid/"}]`). Each device has its `category` and `location`, and the commands it takes with their minimum role.

`from` and `to` accept RFC 3339, Unix milliseconds, or an offset from now such as `-15m`, `-7d` or `+6h`. Without `step`, history returns raw samples for ranges up to 20 minutes, and about 1000 buckets otherwise.

## Acting

| | Role | Body |
|---|---|---|
| `POST /api/v1/alarms/{key}/ack` | operator | `{"comment"}` |
| `POST /api/v1/alarms/{key}/shelve` | operator | `{"minutes": 1-1440, "reason"}` |
| `POST /api/v1/alarms/{key}/unshelve` | operator | |
| `POST /api/v1/commands` | operator | see below |
| `POST /api/v1/notifications/test` | admin | `{"channel"}`; answers the notification log record |
| `POST /api/v1/circuits/{id}/limits` | operator | `{"maxPower", "maxCurrent", "reason"}`: kW and A, at most the ratings; 0 restores a rating. Audited. |
| `POST /api/v1/reports/{id}/run` | maintenance | Makes a schedule's latest due report now, archives and sends it; answers the run |
| `GET/POST /api/v1/users`, `PATCH/DELETE /api/v1/users/{id}` | admin | |

A command:

```json
{ "action": "sector.precharge", "target": "s1", "confirm": true, "reason": "start of shift" }
```

| Action | Target | Parameters | Role |
|---|---|---|---|
| `sector.precharge`, `sector.open`, `sector.reset` | a sector id | | operator |
| `relay.set` | an iON relay | `channel` (1-4) or `group`, `value` true/false | operator |
| `relay.mode` | an iON relay | `group`, `value`: managed, unlock, schedule, manual_override | maintenance |
| `relay.sntp`, `relay.sync_clock` | an iON relay | | maintenance |
| `point.write` | a Modbus device | `point` (quantity), `value` | maintenance |
| a register map's command, such as `battery.mode.hold` | a Modbus device | | the map's `min_role` |
| `evcc.loadpoint_mode` | an evcc device | `channel` (loadpoint, from 1), `value`: a mode | operator |
| `evcc.battery_mode` | an evcc device | `value`: a battery mode or `auto` | maintenance |
| `evcc.max_current` | an evcc device | `channel` (loadpoint), `value`: A | operator |
| `sunspec.power_limit` | a SunSpec device with `power_limit` | `value`: % of the rating, 100 removes the limit | maintenance |
| `battery.mode.normal`, `.hold`, `.charge` | a SunSpec device with `battery_control` | | maintenance |
| `point.write` | a SunSpec device | `point` (one of `writable`), `value` | maintenance |
| `ocpp.start`, `ocpp.stop` | an OCPP station | `channel` (connector) | operator |
| `ocpp.set_current` | an OCPP station | `channel`, `value`: 0 or `min_current`-`max_current` A | operator |
| `ocpp.availability` | an OCPP station | `channel` (0: the station), `value` true/false | operator |
| `ocpp.reset`, `ocpp.trigger`, `ocpp.unlock` | an OCPP station | `value`: soft/hard, a message name; `channel` | maintenance |
| `io.set` | a simulator | `point` (an `io.do*` output), `value` true/false | operator |
| `sim.inject` | a simulator | `value`: incident name, `sector`; for the `chargepoint` profile plug_in, unplug, swipe_card, fault, clear_fault | maintenance |

Timers, plans and circuits send their commands through the same service, logged as `timer:<id>`, `plan:<id>` and `circuit:<id>`.

The answer is always the command log record, with `status` and `message` (see the operator manual). HTTP 403 means the role is too low for any command.

## JSON-RPC 2.0

`POST /api/v1/rpc` takes a request or a batch of up to 50. Methods: `auth.me`, `site.get`, `devices.list`, `points.get`, `history.query`, `alarms.list`, `alarms.history`, `alarms.ack`, `alarms.shelve`, `alarms.unshelve`, `events.list`, `commands.list`, `commands.execute`, `dc.get`, `env.get`, `notifications.status`, `notifications.test` (admin), `timers.list`, `energy.query`, `energy.meters`, `tariffs.get`, `plans.list`, `circuits.list`, `floorplans.list`, `reports.list`, `audit.head`, `audit.verify` (maintenance). Parameters are objects with the same fields as the REST queries and bodies.

Application errors use codes that mirror HTTP: -32001 not logged in, -32003 forbidden, -32004 not found, -32009 conflict, -32029 throttled, -32602 invalid parameters.

## WebSocket

`GET /api/v1/ws` with the session cookie. The server sends:

| `type` | When | Content |
|---|---|---|
| `hello` | on connect | `version`, `serverTime`, `user` |
| `snapshot` | on connect | `seq`, `points`, `alarms`, `devices`, `dc` |
| `delta` | when points change, at most 10 per second | `seq`, `points` (only the changed ones) |
| `alarms` | when the alarm list changes | `version`, `alarms` |
| `devices` | when a device's communication changes | `devices` |
| `dc` | when a DC point changes, at most once a second | `dc` |
| `event` | each journal entry | `event` |
| `pong` | after a client `{"type":"ping"}` | |

Clients may send JSON-RPC requests over the socket. The server closes with code 4401 when the session ends. Reconnect with back-off, and expect a fresh snapshot.
