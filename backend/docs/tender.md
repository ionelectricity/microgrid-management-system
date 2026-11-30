# Tender compliance

The full tender list was not available when this was written. This
matrix checks dc-ems against what could be traced:

- the numbered items quoted in the Notion page "ModSecur EMS Initial
  Assessment" (10 February 2025): 6, 12, 16, 21, 26 and 27;
- the unnumbered requirements on the same page (login roles, the data
  centre view, the search bar, user logs, the gateway, the SMS server,
  the PDF tool, scheduled events, alarm thresholds, schedules,
  acknowledgement and resolution, history, polling);
- the claims of the landing page (`src/features/landing`).

Every other numbered item (1-5, 7-11, 13-15, 17-20, 22-25, 28 onward) is
unknown. The quoted items are in Portuguese, as the tender is.

**Status:** **Done**: built and tested. **Partly**: built with a stated
limit. **Not done**: missing; the gap is described.

## Numbered items

| Item | Requirement | Status | Where |
| --- | --- | --- | --- |
| 6 | "Definir visualização de diversos parâmetros para cada um dos equipamentos": show several parameters per device | Done | Dashboard tabs by category (environment, power, security, IO), the Devices page lists every point of a device, the floor plan's markers show chosen points. Layouts come from point names ([register-maps.md](register-maps.md)), not a per-user editor. |
| 12 | "Possibilidade de escrita nos equipamentos pelos protocolos definidos (ex: Alterar setpoint's, On/Off, etc.)": write to devices | Partly | Done for Modbus (setpoints and commands in register maps), iON Smart Relays (on/off), dry-contact outputs, SunSpec (power limit, battery modes, listed points), Deye battery modes, evcc modes and maximum current, OCPP (start, stop, current limit, availability, reset). Every write is confirmed, role-checked and logged ([operator-manual.md](operator-manual.md#commands)). **SNMP SET is not supported**, so SNMP-only devices are read-only. |
| 16 | "Utilização do EMS como gateway onde outros sistemas podem consultar o mesmo e obter valores para outras plataformas; (ex: através de OID's standard SNMP)": the EMS as a gateway | Done | SNMP v2c/v3 agent with its own MIB, SEMITRONICA-DC-EMS-MIB ([snmp.md](snmp.md)); REST, JSON-RPC 2.0 and WebSocket API ([api.md](api.md)); CSV exports. MQTT is not offered. |
| 21 | "Tempo de delay configurado para envio da alarmística e período de repetição do envio das mesmas": alarm send delay and repeat period | Done | Notification policies: delay, repeat interval, maximum repeats, escalation levels and de-escalation ([notifications.md](notifications.md#policies)). |
| 26 | "Notificação em caso de falha de equipamentos ou do próprio EMS": notify on device or EMS failure | Partly | A communication alarm per device; EMS self-monitoring alarms for the database, disk, historian, journal, notification channels, clock and an unexpected restart (raised after the restart, with the last time alive). **A stopped EMS cannot notify by itself**: watch it from outside, by its SNMP agent (sysUpTime) or `GET /health`. |
| 27 | "Definições relacionadas com (…) Notificações (Configuração e visualização dos envios para validação dos envios)": notification settings and a view of what was sent | Done | Notifications page: channels and their health, policies, schedules, pending messages, the log of every message (sent, failed, dry run) and a test send ([notifications.md](notifications.md)). |

## Unnumbered requirements

| Requirement | Status | Where |
| --- | --- | --- |
| Login with admin, editor and viewer accounts; add users, change passwords | Done | Four roles: viewer, operator, maintenance, admin. Users page, forced password change for new accounts, Argon2id hashes, login throttling ([security.md](security.md#users-and-sessions)). |
| Data-centre view: load a picture, place device icons, show a tooltip on hover | Done | Floor plan page: an SVG or picture per plan, live markers coloured by alarms and data quality, tooltips with values, placing markers by clicking (copied as YAML for config.yaml). Markers are saved in the configuration file, not from the browser. |
| Search bar | Done | The search (Ctrl K) finds pages, devices by name, id, location or driver, the open alarms and the floor plans. |
| User logs | Done | System page: the activity log, filtered by user and kind, on a tamper-evident hash chain that can be verified. |
| EMS failure | Partly | As item 26. |
| Gateway | Done | As item 16. |
| SMS server | Done | SMS through an HTTP gateway, with templates and header secrets ([notifications.md](notifications.md#channels)). dc-ems does not drive a GSM modem itself. |
| PDF tool | Done | Site report as a PDF for any period (energy and costs, environment, availability, alarms, notifications, commands), scheduled daily, weekly or monthly, archived and e-mailed ([operator-manual.md](operator-manual.md#reports)). |
| Scheduled events ("Atuação de saídas digitais", "Alarmística") | Done | Timers switch outputs at set times; plans run loads in the cheapest tariff slots; alarm schedules ignore or silence alarms at set times ([notifications.md](notifications.md#timers)). |
| Alarm thresholds | Done | High and low warning and critical limits, deadband, delay, equality rules; built-in rules for the DC bus, the circuits, device communication and the EMS. |
| Times to ignore alarms | Done | Alarm schedules, weekly or on dates, that ignore or silence alarms. |
| Mark as acknowledged; mark as resolved | Done | Acknowledge with a comment, shelve for a time; an alarm closes once it is acknowledged and its condition has cleared. A condition that persists cannot be marked resolved, only shelved. |
| Complete history of readings | Done | Every sample for 7 days, minute statistics for a year, 15-minute energy for 10 years, alarm, notification and command history (retention configurable). |
| Polling settings in the configuration | Done | Per-device poll interval and timeout in config.yaml, validated at start with every problem listed. |
| Widget display settings (show or hide a window or a row) | Not done | The dashboard shows what is configured; there are no per-user layouts. |
| Input configuration | Partly | Inputs are configured in config.yaml and register maps, validated with every problem listed, and reloaded with `systemctl reload` (an invalid file is refused and the old one keeps running); there is no editor in the browser. |

## The landing page's claims

| Claim | Status | Note |
| --- | --- | --- |
| Modbus TCP / RTU | Done | Register maps; SunSpec and mbmd meters over Modbus. |
| SNMP v3, SNMP v2c/v3 trap receiver | Done | Agent, trap receiver and trap channel ([snmp.md](snmp.md)). |
| BACnet/IP object support | Not done | No BACnet driver. |
| Modbus/BACnet auto-discovery | Partly | SunSpec devices list their models and are read without a map; plain Modbus needs a register map. No BACnet. |
| OPC UA client for external integrations | Not done | Left out on purpose; the gateway role is covered by SNMP and the API. |
| Multi-tier notification chains: SMTP, SMS, voice | Partly | E-mail, SMS gateway, webhook and SNMP trap, with escalation and acknowledgement tracking. No voice calls (a voice provider can be driven through the webhook channel). |
| Configurable delay per level, acknowledgement tracking, automatic de-escalation | Done | Notification policies. |
| Redundant sensor arrays with automatic failover; drift detection and calibration scheduling | Not done | Each point has one source. |
| Historical trending | Done | Trends and CSV from the historian. |
| Predictive threshold analysis | Not done | Thresholds act on present values. |
| Tamper-evident timestamps, chain-of-custody logging | Done | The journal is a hash chain, optionally keyed with HMAC, verifiable from the System page. |
| 365 days of log retention | Done | Events are kept 2 years by default. |
| Dry-contact I/O, alarm relay | Done | io.* points, outputs switched by command or timer. |
| Embedded Linux appliance, ARM Cortex-A8 SoC | Done | Builds for 32-bit ARM (BeagleBone Black), arm64 (Raspberry Pi 5) and x86 ([install.md](install.md)). |
| < 100 ms event latency, 99.97 % uptime, 0.1 % accuracy class | Not verifiable | Devices are polled every second by default; uptime and accuracy depend on the installation and the hardware. |
| PRU real-time, cable sensing, seismic monitor | Not done | Hardware functions with no driver in dc-ems. |

## Beyond the items found

These were asked for during development and are in dc-ems: the DC
microgrid module (VDE SPEC 90037 bands, Table 9.1 sector pre-charge, an
insulation and leakage alarm logic), SNTP server and clock monitoring,
Deye inverters with a Pylontech Force H3 battery, evcc, SunSpec, mbmd
meters, vendor PDU maps (APC, Eaton, Raritan, ServerTech, Vertiv/Geist,
CyberPower), energy accounting in 15-minute slots with tariffs and
plans, an OCPP 1.6J central system, and circuits that cap the charge
points.
