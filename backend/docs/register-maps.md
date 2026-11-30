# Register maps

A register map describes one Modbus device model: which registers hold which values, in which format. Several devices of the same model share one map file. Keep maps in `/etc/dc-ems/maps/`.

Take the registers from the device manual. Never guess them. Name the source in `source:`, so the next person can check it. The Deye maps in [`deploy/maps/deye`](../deploy/maps/deye) are complete examples; see [Drivers](drivers.md#deye-inverters-and-pylontech-batteries).

## A minimal map

```yaml
model: Environment sensor
points:
  - quantity: inlet_temp
    name: Inlet temperature
    register: 40001
    type: float32
    unit: "°C"
```

Then add the device to `config.yaml`:

```yaml
devices:
  - id: env-a
    name: Aisle A sensor
    driver: modbus
    modbus: { url: tcp://192.0.2.30:502, unit_id: 1, map: maps/env-sensor.yaml }
```

The point's key is `<device id>/<quantity>`: here `env-a/inlet_temp`. Use that key in alarms, zones and the DC module.

## Addresses

Use a Modicon reference in `register`. The first digit gives the table:

| Reference | Table | Access |
|---|---|---|
| 00001-09999 | coils | read and write, one bit each |
| 10001-19999 | discrete inputs | read, one bit each |
| 30001-39999 | input registers | read |
| 40001-49999 | holding registers | read and write |

Six-digit references (`400001` to `465536`) reach the higher addresses.

References start at 1. If a manual gives zero-based addresses instead, use `table` and `address`:

```yaml
  - { quantity: inlet_temp, table: holding, address: 0, type: float32 }
```

## Types

| Type | Registers | Notes |
|---|---|---|
| `bool` | - | coils and discrete inputs; or a bit of a register with `bit: 0-15` |
| `uint16`, `int16` | 1 | |
| `uint32`, `int32`, `float32` | 2 | |
| `uint64`, `int64`, `float64` | 4 | |

`byte_order` (`big` or `little`) and `word_order` (`high_first` or `low_first`) apply to the whole map. Most devices use the defaults, `big` and `high_first`. If a float reads as nonsense, try `word_order: low_first`.

## Scaling

`value = raw × scale + offset`. A register in tenths of a volt has `scale: 0.1` and `unit: V`.

## Setpoints

Mark a point `writable` to let maintenance users write it. A number needs `min` and `max`, in engineering units. dc-ems refuses values outside them and confirms a write by reading the value back.

```yaml
  - { quantity: fan_speed_setpoint, register: 40100, type: uint16, unit: "%", writable: true, min: 20, max: 100 }
```

## Commands

A map can tie a command to a fixed register write. The DC sector commands use this:

```yaml
commands:
  - { action: sector.precharge, sector: 1, write: { register: 40201, type: uint16, value: 1 } }
  - { action: sector.open,      sector: 1, write: { register: 40202, type: uint16, value: 1 } }
  - { action: sector.reset,     sector: 1, write: { register: 40203, type: uint16, value: 1 } }
```

The registers above are an illustration only. Use the controller's documented registers.

A command can also be a sequence of writes, made in order, with a description for the operator and a minimum role (`operator` by default, or `maintenance`):

```yaml
commands:
  - action: battery.mode.hold
    description: Keep the battery from discharging.
    min_role: maintenance
    writes:
      - { register: 40147, value: 255, note: "146 Time of Use on, every day" }
      - { register: 40110, value: 0, note: "109 Battery Max Discharging Current" }
```

If a write fails part-way, the command's message says which writes were already made.

## Parameters

Values that depend on the site, such as a minimum state of charge, are parameters of the map. A write value, `min` or `max` can be `"${name}"` (keep the quotes). The map declares each parameter, with a default or without one; each device sets them under `modbus.params`:

```yaml
params:
  minsoc: { description: "Lowest state of charge, in %, that the battery keeps." }   # no default: each device must set it
  maxdischargecurrent: { default: 100, description: "Discharge current limit, in A." }
```

```yaml
    modbus: { url: tcp://192.0.2.50:502, unit_id: 1, map: maps/deye/deye-hybrid-3p-lv.yaml, params: { minsoc: 25, maxsoc: 95, maxacpower: 12000 } }
```

Every device that uses the map must set the parameters without a default. `dc-ems validate` lists the missing ones, and a configuration without them does not load.

## Derived points

A map can add sums of its own points, each term optionally negated with a leading `-`, times a `scale`:

```yaml
derived:
  - { quantity: pv.power, name: PV power, unit: kW, sum: [pv.power_1, pv.power_2, pv.power_3, pv.power_4] }
```

A derived point is `bad` while any of its terms is not `good`.

## Names the dashboard and the modules know

Name quantities after these conventions and they show up in the right place, with no further configuration. Signs: grid power positive while importing, battery power and current positive while charging.

| Quantity | Shown on |
|---|---|
| `ups.*`, such as `ups.output.on_battery`, `ups.battery.charge`, `ups.output.load` | Power tab, UPS card (the names of the UPS-MIB maps) |
| `grid.power`, `pv.power`, `ac.power`, `home.power`, `battery.soc`, `battery.power`, `bms.soc` (kW, %) | Power tab, energy card of the device |
| `lp<n>.charge_power`, `lp<n>.mode` | Power tab, evcc loadpoints |
| any points of a device with `category: psu`, `pdu` or `meter` (or `inverter`, `battery` without the quantities above) | Power tab, a card listing them |
| booleans with `door`, `leak`, `smoke`, `fire`, `motion`, `tamper`, `intrusion` or `flood` in the quantity or name | Security tab |
| booleans named `io.*`, `di<n>`, `do<n>`, `input*`, `output*` | IO tab: inputs if read-only, outputs if writable |

### DC microgrid

The DC module finds the bus and sector values by name. Name the quantities in the map after these conventions, or bind each one in `dcgrid.bus.points` and `dcgrid.sectors[].points`:

| Quantity | Unit | Meaning |
|---|---|---|
| `bus.voltage` | V | L+ to L- |
| `bus.plus_to_pe`, `bus.minus_to_pe` | V | each pole to earth |
| `bus.insulation` | kΩ | insulation resistance |
| `bus.leakage` | mA | residual current |
| `battery.soc` | % | |
| `battery.power`, `pv.power`, `grid.power` | kW | |
| `sector<N>.state` | | Table 9.1 state, 0-10 |
| `sector<N>.ua`, `sector<N>.ub` | V | bus side and sector side |
| `sector<N>.current` | A | |
| `sector<N>.temperature` | °C | pre-charge resistor |

## How reads are grouped

Points of the same table within 8 registers of each other are read together, up to 120 registers per request. For example, 40 float32 values in consecutive registers take one request.

If the device refuses one request (a Modbus exception), only that request's points turn `bad`. If the connection fails, the whole poll fails and dc-ems reconnects.

## Testing a map without the device

`internal/modbussim` is a Modbus TCP server with plain register tables. The tests use it. You can use it from a short Go program to serve the values from a manual's example and check the map against them.
