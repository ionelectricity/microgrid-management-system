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

The drivers are `ionlan` (iON Smart Relay), `modbus` ([register maps](register-maps.md)), `sunspec`, `mbmd` (energy meters), `evcc`, `ocpp` (charge points), `snmp` and `simulator`.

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

**Pylontech batteries** talk to the inverter over CAN. dc-ems reads them through the inverter: the hybrid maps also publish the BMS block (registers 210-220): `bms.soc`, `bms.voltage`, `bms.current`, `bms.temperature`, the charge and discharge voltages and current limits, and `bms.alarm_flag`. `bms.manufacturer` reads 1 for PYLON on the low-voltage map and for PYLON_HV on the high-voltage one. A direct link to a Pylontech battery's own console or RS-485 port is not supported.

**The high-voltage map** reads the BMS block with sunsynk's high-voltage factors (0.1 V and 0.1 A on registers 210, 211, 215 and 216), plus `bms.fault_flag`, `bms.soh` and `bms.rated_capacity`, and the inverter's fault words 555-558 (`fault.word1`-`fault.word4`). Fault code *n* is bit (*n*-1) % 16 of register 555 + (*n*-1) / 16, as sunsynk decodes them; the codes that matter on a DC bus have their own points, such as `fault.dc_insulation`, `fault.dc_leakage`, `fault.ground_gfdi`, `fault.bms_comm_lost` and `fault.arc`. The inverter reports these as fault bits only: it has no register with the insulation resistance or the leakage current itself. [`tools/gen_deye_maps.py`](../tools/gen_deye_maps.py) writes the maps.

**The site** has a Deye SUN-30K-SG01HP3-EU-BM3 with a Pylontech Force H3 (six FH10050 modules and the FC1000 controller, 614.4 V nominal): `deploy/config.example.yaml` reads it with the high-voltage map, binds the DC module's bus to the inverter's battery port, and limits the battery mode currents to 50 A, the Force H3's continuous rating and the inverter's per-input limit. Check `minsoc`, `maxsoc` and `gridchargecurrent` against the battery's commissioning settings, and the firmware against the map (1098 or newer, or the pre-1098 map).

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

### Writes

Writes are off unless the device asks for them, are for the maintenance role, and every one is read back:

```yaml
    sunspec:
      url: tcp://192.0.2.60:502
      power_limit: true          # sunspec.power_limit
      power_limit_revert: 15m    # the inverter drops the limit if dc-ems goes silent
      battery_control: true      # battery.mode.normal, .hold and .charge (model 124)
      max_charge_rate: 50        # % of WChaMax for battery.mode.charge
      writable: [m124.MinRsvPct] # point.write, for these points only
```

- **`sunspec.power_limit`** limits the active power to a percentage of the rating (`WMaxLimPct`); 100 removes the limit. It uses model 704 (DER AC controls) when the device has it, else model 123 (immediate controls), with the write sequence of evcc's `sunspec-inverter-curtailable` template: the percentage, the revert time, then the enable flag.
- **`battery.mode.*`** writes model 124 (storage) as evcc's Fronius GEN24 template does: `normal` lets the battery charge and discharge at up to 100 %, `hold` holds the discharge at 0 %, `charge` charges from the grid at `max_charge_rate`. evcc has verified this sequence on Fronius inverters only; check it on others before relying on it.
- **`point.write`** writes one of the points in `writable`, within its SunSpec type, scale factor and enumeration.

A sequence stops at the first write that fails, and the message says which writes were already made.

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
| `lp<n>.min_current`, `lp<n>.max_current`, `lp<n>.phases`, `lp<n>.current_l1`-`_l3` | A, the active phases, the phase currents (releases that publish `chargeCurrents`) |

Commands:

- **`evcc.loadpoint_mode`** (operator): `channel` is the loadpoint number, `value` the mode. The modes allowed are `modes`, by default `off`, `smart` and `now`. Older evcc releases use `off`, `now`, `minpv` and `pv`.
- **`evcc.battery_mode`** (maintenance), when `battery_modes` lists some: `value` is one of them, or `auto` to hand the battery back to evcc.
- **`evcc.max_current`** (operator): `channel` is the loadpoint, `value` the maximum current in A (`POST /api/loadpoints/<n>/maxcurrent/<A>`); evcc refuses less than the loadpoint's minimum. The [circuits](energy.md#circuits) use it.

A tariff of `tariffs` may name an evcc device: dc-ems then reads evcc's `GET /api/tariff/grid` or `/api/tariff/feedin` every 15 minutes ([energy](energy.md#tariffs)).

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

`type` is `number` (the default), `bool` (true for the values in `true`), `enum` (reads the name in `states`) or `string`. `value = raw × scale + offset`. Give the full instance OID, ending in `.0` for a scalar.

### Tables

A PDU's outlets, phases and sensors are rows of a table. A map's `tables` are walked when the device connects, and each row's columns become points:

```yaml
# From eaton-epdu.yaml: the outlets' currents, of unit 0 of a daisy chain.
tables:
  - name: outlet currents
    entry: 1.3.6.1.4.1.534.6.6.7.6.4.1      # outletCurrentEntry
    walk: 3                                 # a readable column, to find the rows
    where: { 1: 0 }                         # rows whose first index part is 0
    label: 1.3.6.1.4.1.534.6.6.7.6.1.1.3    # outletName: {label}
    columns:
      - column: 3                           # outletCurrent, "Units are milliamps"
        quantity: "outlet{2}.current"
        name: "Outlet {label} current"
        unit: "A"
        scale: 0.001
```

`{1}`, `{2}` and so on in a quantity or a name are the parts of the row's index, `{index}` all of them. A column may `require` other objects to have certain values (a sensor's type or unit), and `fahrenheit` names the object that says a probe reports °F, so that it is converted to °C. `max_rows` (128) bounds a table.

### Vendor PDUs

[`deploy/maps/snmp`](../deploy/maps/snmp) has maps for rack PDUs, generated by [`tools/gen_pdu_maps.py`](../tools/gen_pdu_maps.py) from the vendors' MIBs compiled with pysmi. Every OID, column and enumeration comes from the compiled MIB; each map names the MIB's version and source. Objects whose unit no MIB states are left out. None has been tested on a device.

| Map | PDUs | Points |
|---|---|---|
| `apc-rpdu2.yaml` | APC/Schneider rPDU2 (PowerNet-MIB) | `pdu<n>.*`, `phase<n>.*`, `bank<n>.*`, `outlet<n>.*`, `probe<n>.*`, `group.power`, `group.energy` |
| `eaton-epdu.yaml` | Eaton ePDU (EATON-EPDU-MIB), unit 0 | `input<n>.*`, `group<n>.*`, `outlet<n>.*`, `probe<n>.*` |
| `raritan-px.yaml` | Raritan PX2/PX3, ServerTech PRO3X/PRO4X (PDU2-MIB), PDU 1 | `inlet<n>.*`, `ocp<n>.*`, `outlet<n>.*`, `sensor<n>.*` |
| `servertech-sentry4.yaml` | Server Technology Sentry PRO1/PRO2 (Sentry4-MIB), unit A | `cord<n>.*` with lines, phases, branches and outlets, `probe<n>.*` |
| `vertiv-geist-v5.yaml` | Vertiv/Geist (VERTIV-V5-MIB) | `pdu<n>.*`, `phase<n>.*`, `line<n>.*`, `breaker<n>.*`, `outlet<n>.*`, `thd<n>.*`, `temp<n>.*` |
| `cyberpower-epdu.yaml`, `cyberpower-epdu2.yaml` | CyberPower ePDU, single unit and daisy chain (CPS-MIB) | input, outlets, probes; `group.power`, `group.energy` on ePDU2 |

A daisy chain or a linked group numbers its rows across the PDUs; the maps keep the first PDU (`where`). Read another one by copying the map and changing its `where`.

The SNMP agent, the trap receiver and the trap channel are in [SNMP](snmp.md).

## mbmd energy meters

Energy meters with a Modbus interface are read with the register definitions of [mbmd](https://github.com/volkszaehler/mbmd) (BSD-3-Clause): Eastron SDM, Janitza, ABB, DZG, Siemens PAC2200, Schneider iEM3000, Carlo Gavazzi, Finder, ORNO and others. mbmd's definitions say which register holds which measurement and how to decode it; dc-ems reads them with its own Modbus client, so no mbmd daemon runs.

```yaml
  - id: grid-meter
    name: Grid connection meter
    driver: mbmd
    category: meter
    mbmd: { url: rtu:///dev/ttyUSB1, speed: 9600, unit_id: 2, model: SDM, role: grid }
```

`model` is the mbmd meter type (`SDM`, `SDM220`, `JANITZA`, `DZG` …). `role` prefixes the quantities: `grid` gives `grid.power` (kW, import positive), `grid.import_energy`, `grid.export_energy`, `grid.voltage_l1`, `grid.current_l1` and so on, which the dashboard and the [energy accounting](energy.md) know; `pv`, `battery`, `home`, `load` or `meter` (the default) for others. `measurements` limits what is read, by mbmd measurement name (`Power`, `Import`, `Export`, `VoltageL1` …); the configuration check lists the measurements a model has. `invert` flips the sign of power and swaps import and export, for a meter installed the other way round. Meters are read-only.

Registers next to each other are read in one request; if a meter refuses a combined read, that group is read one measurement at a time from then on.

## OCPP charge points

dc-ems is an OCPP 1.6J central system ([ocpp-go](https://github.com/lorenzodonini/ocpp-go), MIT). The charge points connect to it, not the other way round:

```yaml
ocpp:
  listen: ["192.0.2.10:8887"]   # the plant LAN only, as server.listen
  # tls: true                   # wss://, with the server's certificate
  # heartbeat: 60s
  # meter_interval: 10s         # set as the stations' MeterValueSampleInterval

devices:
  - id: carport
    name: Carport charger
    driver: ocpp
    category: ev
    ocpp:
      station_id: CARPORT-1         # the last part of the URL; default the device id
      password_secret: carport_ocpp # HTTP basic authentication (security profiles 1 and 2)
      connectors: 1
      min_current: 6
      max_current: 16
      # phases: 3, rate_unit: A (or W), id_tag: dc-ems, authorized_tags: [...]
```

Configure the station's central system URL as `ws://192.0.2.10:8887/ocpp/CARPORT-1` (`wss://` with `tls`), with the password as its authorization key. Only configured stations are let in; a browser cannot connect (an `Origin` header is refused). Unlike ocpp-go's own server, which listens on every interface, dc-ems serves OCPP on the addresses in `ocpp.listen` only. A station that reconnects replaces its stale connection.

On connecting, a station is set to send its meter values every `meter_interval` (and `measurands`, if given), and asked for its status and meter values. Transaction ids are dc-ems's and kept in the database with each connector's running transaction, so that a restart can still stop it.

| Quantity | |
|---|---|
| `status`, `error`, `vendor`, `model`, `firmware`, `firmware_status` | The station (connector 0) and its BootNotification |
| `last_message_age`, `min_current`, `max_current` | s; the limits of `ocpp.set_current`, A |
| `c<n>.status`, `c<n>.error`, `c<n>.charging`, `c<n>.connected` | Per connector, from StatusNotification |
| `c<n>.transaction`, `c<n>.session_energy` | The running transaction, and its kWh |
| `c<n>.power`, `c<n>.energy` | kW, the meter in kWh (Energy.Active.Import.Register) |
| `c<n>.current_l1`-`_l3`, `c<n>.voltage_l1`-`_l3`, `c<n>.soc`, `c<n>.offered` | A, V, %, Current.Offered |
| `c<n>.limit` | The current limit dc-ems last set, A |

While a connector charges, power and currents older than three meter intervals are left out, so they turn stale; when it does not, they are zero.

| Command | Role | |
|---|---|---|
| `ocpp.start` | operator | RemoteStartTransaction on a connector (`channel`), with `id_tag` |
| `ocpp.stop` | operator | RemoteStopTransaction of the connector's transaction |
| `ocpp.set_current` | operator | A TxDefaultProfile with one limit, as evcc sets it: 0 pauses, else `min_current`-`max_current` A (in W, at 230 V per phase, with `rate_unit: W`) |
| `ocpp.availability` | operator | ChangeAvailability of a connector, or of the station with channel 0 |
| `ocpp.reset` | maintenance | Reset, `soft` or `hard` |
| `ocpp.trigger` | maintenance | TriggerMessage: StatusNotification, MeterValues, BootNotification or Heartbeat |
| `ocpp.unlock` | maintenance | UnlockConnector |

The [circuits](energy.md#circuits) set the current limits of the connectors under them.

The `simulator` driver's `chargepoint` profile is a charge point that connects to dc-ems's own central system as one of its stations (`simulator: { profile: chargepoint, station: carport }`), with a vehicle that plugs in 20 seconds after the start. The station's values are then flagged simulated.
