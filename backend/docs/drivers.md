# Drivers

Each device in `config.yaml` names a `driver`. Every device also takes:

| Setting | Meaning |
|---|---|
| `id`, `name` | The id starts every point key: `<id>/<quantity>`. |
| `category` | Groups the device on the dashboard: `ups`, `psu`, `pdu`, `relay`, `inverter`, `battery`, `meter`, `sensor`, `io`, `ev`, `hvac`, `dc` or `other`. |
| `location` | Free text, such as `Power room`. |
| `poll_interval`, `timeout` | By default `poll.interval` (1 s) and 80 % of it. Slow devices, such as SNMP cards, may want 5 s. |
| `comms_alarm` | `false` drops the communication alarm. On by default. |
| `disabled` | Keeps the device in the file without polling it. |

The drivers are `ionlan` (iON Smart Relay), `modbus` ([register maps](register-maps.md)), `sunspec`, `evcc`, `snmp` and `simulator`.

Signs are the same for every driver: grid power is positive while importing, battery power and current are positive while charging. Power is in kW and energy in kWh, unless a map says otherwise.

## Deye inverters and Pylontech batteries

Deye (and Sunsynk) inverters use the `modbus` driver with one of the maps in [`deploy/maps/deye`](../deploy/maps/deye). They speak Modbus RTU on their RS-485 port: connect it to a USB adapter (`rtu:///dev/ttyUSB0`, 9600 baud) or to a Modbus TCP gateway.

| Map | Inverter |
|---|---|
| `deye-hybrid-3p-lv.yaml` | Three-phase hybrid, low-voltage (48 V) battery, SUN-\*K-SG0\*LP3 |
| `deye-hybrid-3p-hv.yaml` | Three-phase hybrid, high-voltage battery, firmware 1098 or newer |
| `deye-hybrid-3p-hv-pre1098.yaml` | The same before firmware 1098 (energies in tenths of kWh) |
| `deye-hybrid-1p.yaml` | Single-phase hybrid |
| `deye-string.yaml` | String (PV-only) inverter |

The registers come from evcc's Deye templates (MIT) and the kellerza/sunsynk definitions (Apache-2.0); each map names the commits. The hybrid maps publish grid power, voltages and currents per phase, the energies, PV power per MPPT input and in total (`pv.power`), generator power, and the battery's power, state of charge, voltage, current and temperature.

**Pylontech batteries** talk to the inverter over CAN. dc-ems reads them through the inverter: the low-voltage map also publishes the BMS block (registers 210-220): `bms.soc`, `bms.voltage`, `bms.current`, `bms.temperature`, the charge and discharge voltages and current limits, and `bms.alarm_flag`. `bms.manufacturer` reads 1 for PYLON. A direct link to a Pylontech battery's own console or RS-485 port is not supported.

### Battery modes

The hybrid maps have three commands, for the maintenance role, with the same register writes as evcc's battery control:

| Command | What it writes |
|---|---|
| `battery.mode.normal` | Time of use on every day, every program at `minsoc`, grid charging on, discharge current `maxdischargecurrent` |
| `battery.mode.hold` | The same programs, and discharge current 0: the battery does not discharge |
| `battery.mode.charge` | Time of use off, charge from the grid at `gridchargecurrent` up to `maxsoc` |

The writes depend on the site, so `minsoc`, `maxsoc` and `maxacpower` have no default. Set them for each inverter, after checking them against the battery's datasheet:

```yaml
  - id: deye
    name: Deye hybrid inverter
    driver: modbus
    category: inverter
    modbus:
      url: tcp://192.0.2.50:502
      unit_id: 1
      map: maps/deye/deye-hybrid-3p-lv.yaml
      params: { minsoc: 25, maxsoc: 95, maxacpower: 12000 }   # %, %, W
```

`maxdischargecurrent` (100 A) and `gridchargecurrent` (60 A) default to evcc's values. A command is a sequence of writes. If one fails part-way, the command's message says which writes were already made.

`grid.max_sell_power` (the feed-in limit, in W) is writable by maintenance users, from 0 to `maxacpower`.

## SunSpec

```yaml
  - id: pv-roof
    name: Roof PV inverter
    driver: sunspec
    category: inverter
    sunspec: { url: tcp://192.0.2.60:502, unit_id: 1 }
```

On connecting, dc-ems looks for the `SunS` marker at register 40000, then 0, then 50000 (or at `base`), and walks the device's model list. It reads the models it has definitions for, from the SunSpec models repository (Apache-2.0):

| Models | |
|---|---|
| 1 | Common: manufacturer, model, serial number, version |
| 101-103, 111-113 | Inverters, single- and three-phase, integer and float |
| 120, 124 | Nameplate, storage |
| 160 | MPPT inputs |
| 201-204, 211-214 | Meters |
| 802 | Battery |

Each point is published as `m<model>.<point>`, such as `m103.W`, and repeated groups as `m<model>.<n>.<point>`, such as `m160.2.DCW` for the second MPPT input. Scale factors are applied. A value the device marks as not implemented is left out. `models: [103, 160]` limits the reading to some models.

dc-ems adds the conventional quantities that the dashboard uses:

| Quantity | From |
|---|---|
| `ac.power`, `ac.energy` | The inverter model's `W` and `WH` |
| `pv.power` | The inverter's `W`, when the device has no storage or battery model |
| `grid.power`, `grid.import_energy`, `grid.export_energy` | A meter's `W`, `TotWhImp`, `TotWhExp` |
| `battery.soc`, `battery.power`, `battery.voltage` | Model 802 `SoC`, `W` negated (evcc reads it as positive while discharging), `V`; or model 124 `ChaState` |

`aliases` add or replace them, as sums of points (a leading `-` negates a term) times a scale:

```yaml
    sunspec:
      url: tcp://192.0.2.60:502
      aliases:
        pv.power: { sum: [m160.1.DCW, m160.2.DCW], scale: 0.001, unit: kW, name: PV power }
```

The driver only reads. Writing SunSpec controls (model 123, 704 and the like) is not supported yet.

## evcc

```yaml
  - id: evcc
    name: evcc
    driver: evcc
    category: ev
    poll_interval: 2s
    evcc: { url: http://192.0.2.70:7070, token_secret: evcc_token, battery_modes: [normal, holddischarge, charge] }
```

dc-ems reads evcc's `GET /api/state` and publishes:

| Quantity | |
|---|---|
| `grid.power`, `grid.import_energy`, `grid.export_energy` | kW, kWh |
| `pv.power`, `pv.energy`, `home.power` | kW, kWh |
| `battery.soc`, `battery.power`, `battery.capacity`, `battery.mode` | %, kW (charging positive), kWh, the mode name |
| `lp<n>.charge_power`, `lp<n>.charged_energy`, `lp<n>.vehicle_soc` | Per loadpoint, numbered from 1 |
| `lp<n>.charging`, `lp<n>.connected`, `lp<n>.mode`, `lp<n>.vehicle` | |

Commands:

- **`evcc.loadpoint_mode`** (operator): `channel` is the loadpoint number, `value` the mode. The modes allowed are `modes`, by default `off`, `smart` and `now`. Older evcc releases use `off`, `now`, `minpv` and `pv`.
- **`evcc.battery_mode`** (maintenance), when `battery_modes` lists some: `value` is one of them, or `auto` to hand the battery back to evcc.

`token_secret` names the secret with an evcc API key, if evcc asks for one. For HTTPS with a private certificate, give `ca_file`.

## SNMP devices

UPSs, PDUs and other network cards are read over SNMP with an OID map, much like a register map:

```yaml
  - id: ups-a
    name: UPS A
    driver: snmp
    category: ups
    poll_interval: 5s
    snmp:
      target: 192.0.2.40
      version: v3
      user: { name: dc-ems, auth: sha256, auth_secret: snmp_v3_auth, priv: aes, priv_secret: snmp_v3_priv }
      map: maps/snmp/ups-mib.yaml
```

`version` is `v2c` (the default, with `community_secret`), `v1` or `v3` (with `user`). [`deploy/maps/snmp`](../deploy/maps/snmp) has maps for the standard UPS-MIB (RFC 1628), single- and three-phase. They publish `ups.battery.*` (status, charge, runtime, voltage, current, temperature), `ups.input.*`, `ups.output.*` (source, `on_battery`, `on_bypass`, voltage, current, power, load) and the number of active UPS alarms.

An OID map, here three objects of the UPS-MIB:

```yaml
model: UPS-MIB (RFC 1628)
points:
  - { quantity: ups.battery.charge, name: Battery charge, oid: 1.3.6.1.2.1.33.1.2.4.0, unit: "%" }
  - { quantity: ups.battery.status, oid: 1.3.6.1.2.1.33.1.2.1.0, type: enum, states: { 1: unknown, 2: normal, 3: low, 4: depleted } }
  - { quantity: ups.battery.low, oid: 1.3.6.1.2.1.33.1.2.1.0, type: bool, true: [3, 4] }
```

`type` is `number` (the default), `bool` (true for the values in `true`), `enum` (reads the name in `states`) or `string`. `value = raw × scale + offset`. Give the full instance OID, ending in `.0` for a scalar. For vendor objects, such as a PDU's outlets, write a map from the vendor's MIB.

The SNMP agent, the trap receiver and the trap channel are in [SNMP](snmp.md).
