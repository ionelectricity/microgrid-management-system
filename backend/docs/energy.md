# Energy, tariffs, plans and circuits

## Energy accounting

dc-ems accounts the energy of every meter in 15-minute slots, kept for 10
years (`storage.retention.energy`). The scheme is evcc's metrics (MIT): a
direction with an energy counter is accounted by the counter's increase,
one without by integrating its power. A counter that reads lower once is
taken as a dropout; a second, increasing lower reading confirms a reset.

Meters are found by point name on any device, unless `energy.auto` is
`false`:

| Points | Meter | Group |
|---|---|---|
| `grid.power`, `grid.import_energy`, `grid.export_energy` | `<device>.grid` | grid: import, and export as return |
| `pv.power`, `pv.energy` | `<device>.pv` | pv |
| `battery.power`, `battery.charge_energy`, `battery.discharge_energy` | `<device>.battery` | battery: charge, and discharge as return |
| `home.power` | `<device>.home` | home (consumption) |
| `facility.power`, `facility.it_power` | `<device>.facility`, `<device>.it` | facility, it |
| `lp<n>.charge_power` (evcc) | `<device>.lp<n>` | ev |
| `c<n>.power`, `c<n>.energy` (OCPP) | `<device>.c<n>` | ev |

Power is positive in the group's main direction. W, Wh, MW and MWh are
converted by the point's unit.

```yaml
energy:
  # Two devices that read the same flow would count it twice: evcc reads
  # the inverter here.
  exclude: ["evcc.*"]
  meters:
    - id: it-room-a
      name: IT room A
      group: it              # grid, pv, battery, home, ev, it, facility or consumer
      power: pdu-a/pdu1.power
      energy: pdu-a/pdu1.energy
```

A configured meter replaces the auto meter of the points it reads.

Every slot is stored and flagged, unlike evcc, which drops the slots it
did not follow from their start:

- **partial**: the meter was not followed for all of the slot (dc-ems
  started, a gap of more than a minute, a meter that went silent);
- **recovered**: a counter's increase over a gap or a restart went into
  it, so it may hold energy from before it.

A counter's increase between two readings on either side of a slot
boundary is split by time when they are at most a minute apart. Power is
integrated only over such intervals, so a meter that comes back after an
hour does not multiply its power by the hour. The slot in progress and
the counters' last readings are checkpointed every minute, so a restart
continues the slot.

`GET /api/v1/energy` and the Energy page sum the slots into hours, days
or months of the site's time zone, across daylight saving changes (a
25-hour day has 100 slots). `GET /api/v1/energy.csv` exports them.

## Tariffs

The grid tariff prices each slot's import, the feed-in tariff its export.
The price of every slot is recorded as the slot begins, so costs stay
right after the tariff changes.

```yaml
tariffs:
  currency: EUR
  grid:
    # Time-of-use periods: the first that matches applies, and together
    # they must cover every quarter hour of the year.
    periods:
      - { name: peak, days: [weekdays], summer_time: false, from: "09:30", to: "12:00", price: 0.0 }
      - { name: off-peak, from: "22:00", to: "08:00", price: 0.0 }
      - { name: standard, price: 0.0 }
  feedin: { fixed: 0.0 }
```

The prices above are placeholders: use the contract's. A tariff is
`fixed`, `periods` or `evcc`. Periods take `days`, `months` (`jan`, or
ranges such as `apr-oct` and `nov-feb`), `from` and `to` on the quarter
hour (`to` before `from` runs past midnight), and `summer_time`: `true`
or `false` limits a period to when daylight saving time is, or is not,
in force at the site, for tariffs whose hours follow legal time, such as
Portugal's weekly cycle. The configuration check names the first quarter
hour no period covers.

`evcc: <device>` reads a dynamic tariff (day-ahead prices) from that evcc
device, every 15 minutes; a failed read is retried after a minute.

## Plans

A plan runs a load in the cheapest slots of a tariff before a daily
deadline, as evcc's planner (MIT) picks them:

```yaml
plans:
  - id: night-charge
    name: Charge the battery in the cheapest two hours
    by: "07:00"            # the deadline, local time
    days: [weekdays]
    window: 11h            # how long before the deadline it may start
    duration: 2h
    # tariff: grid; prefer: cheapest (or dearest, to sell at the best price)
    # continuous: true runs in one stretch, the cheapest window
    role: maintenance      # the battery mode commands are for maintenance
    start: { action: battery.mode.charge, target: deye }
    stop: { action: battery.mode.normal, target: deye }
```

The cheapest slots win, the later one among equal prices; the first
slot of several is shortened to start as late as possible. With too
little time left the load runs at once, and with no prices it runs as
late as it can. The plan is made again at every slot boundary, with the
time still to run, so new prices are taken up.

Commands go through the command service as `plan:<id>` with the plan's
role: the same checks and the same command log as a user's. A refused
command is tried again a minute later. The time run is kept in the
database, so a restart neither loses it nor leaves a started load
without its stop. A disabled plan is still listed with the plan it
would follow.

## Circuits

A circuit is a branch with a rating: the grid connection, a feeder, a DC
sector. The OCPP connectors and evcc loadpoints under it are capped so
that it, and every circuit above it, stays within its limits. This is
evcc's circuit tree (MIT):

```yaml
circuits:
  - id: site
    name: Grid connection
    max_power: 41.4          # kW (3 x 60 A at 230 V); max_current in A per phase, or both
    power: grid-meter/grid.power
    timeout: 1m              # an older meter value counts as an overload
  - id: car-park
    name: Car park feeder
    parent: site
    max_current: 32
    currents: [cp-meter/meter.current_l1, cp-meter/meter.current_l2, cp-meter/meter.current_l3]
    loads:
      - { device: carport, connector: 1 }
      - { device: evcc, loadpoint: 1, max_current: 16 }
```

Every second each circuit is measured, by its meter or as the sum of its
loads and the circuits under it. A load may only grow into the headroom
of its circuit and of every circuit above it; a circuit over its limit
cuts its loads back by the excess; and a meter value older than the
circuit's timeout counts as an overload, so the loads are cut back to
nothing until it returns. Where it differs from evcc, it errs on the
safe side:

- a load is checked from the current it draws, so a station that draws
  less than it may cannot later jump into headroom that has gone;
- each circuit's room is shared fairly by the connected loads under it,
  so a car that plugs in is not starved by one already charging: the one
  over its share is cut at once, the other grows as the meters show the
  room;
- a connector without a vehicle waits at its minimum current, or at
  nothing when even that does not fit.

Limits are sent as `ocpp.set_current` (0 pauses below the station's
minimum) or `evcc.max_current` (never below evcc's minimum), through the
command service as `circuit:<id>`. A cut is sent at once when a circuit
is over its limit or the cut is 1 A or more; other changes at most every
30 seconds; the limit is sent again every minute, so a station that
restarted gets it back.

Each circuit publishes `circuit/<id>.power`, `.current`, `.max_power`,
`.max_current`, `.headroom_power`, `.headroom_current`, `.overload`,
`.meter_ok` and `.load<n>.limit`, and has two alarms: an overload
(warning, after 10 s) and a silent meter (critical). Operators may lower
a circuit's limits below its rating, such as for a demand response, and
restore them, from the Power tab or `POST /api/v1/circuits/<id>/limits`;
the change is in the audit trail and kept across restarts.
