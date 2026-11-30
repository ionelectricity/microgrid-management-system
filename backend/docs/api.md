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
| `GET /api/v1/system` | viewer | Version, start time, clock state, journal statistics, SNMP agent and trap receiver, SNTP server and upstream servers |
| `GET /api/v1/audit` | viewer | The audit chain head: `{"id", "hash", "keyed"}` |
| `GET /api/v1/audit/verify` | maintenance | Recomputes the chain: `{"ok", "checked", "legacy", "startAfter", "firstId", "lastId", "head", "brokenAt", "problem", "keyed", "duration"}` |

`GET /api/v1/site` lists the modules in use (`dcgrid`, `envmon`, `notifications`, `snmpAgent`, `snmpTraps`, `sntpServer`, `sntpMonitor`, `timers`, `alarmSchedules`) and the web apps served (`apps`: `[{"app": "dc-microgrid", "path": "/dc-microgrid/"}]`). Each device has its `category` and `location`, and the commands it takes with their minimum role.

`from` and `to` accept RFC 3339, Unix milliseconds, or an offset from now such as `-15m` or `-7d`. Without `step`, history returns raw samples for ranges up to 20 minutes, and about 1000 buckets otherwise.

## Acting

| | Role | Body |
|---|---|---|
| `POST /api/v1/alarms/{key}/ack` | operator | `{"comment"}` |
| `POST /api/v1/alarms/{key}/shelve` | operator | `{"minutes": 1-1440, "reason"}` |
| `POST /api/v1/alarms/{key}/unshelve` | operator | |
| `POST /api/v1/commands` | operator | see below |
| `POST /api/v1/notifications/test` | admin | `{"channel"}`; answers the notification log record |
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
| `io.set` | a simulator | `point` (an `io.do*` output), `value` true/false | operator |
| `sim.inject` | a simulator | `value`: incident name, `sector` | maintenance |

The answer is always the command log record, with `status` and `message` (see the operator manual). HTTP 403 means the role is too low for any command.

## JSON-RPC 2.0

`POST /api/v1/rpc` takes a request or a batch of up to 50. Methods: `auth.me`, `site.get`, `devices.list`, `points.get`, `history.query`, `alarms.list`, `alarms.history`, `alarms.ack`, `alarms.shelve`, `alarms.unshelve`, `events.list`, `commands.list`, `commands.execute`, `dc.get`, `env.get`, `notifications.status`, `notifications.test` (admin), `timers.list`, `audit.head`, `audit.verify` (maintenance). Parameters are objects with the same fields as the REST queries and bodies.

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
