# SNMP

dc-ems speaks SNMP three ways:

- **The agent**: network management systems (NMS) read every point and the active alarms.
- **The trap receiver**: UPSs, PDUs and other devices tell dc-ems about events. Chosen traps become points, and ordinary alarm rules act on them.
- **The trap channel**: dc-ems sends its alarms to an NMS as notifications.

Polling a device over SNMP is a driver: see [Drivers](drivers.md#snmp-devices).

## The agent

```yaml
snmp:
  agent:
    listen: ["192.0.2.10:161"]
    users: [{ name: nms, auth: sha256, auth_secret: snmp_v3_auth, priv: aes, priv_secret: snmp_v3_priv }]
    # community_secrets: [snmp_ro]       # v2c, read-only
    allow: ["192.0.2.0/24"]
    contact: NOC, +351 210 000 000
    location: Plant 1, room 1
    # points: ["ups-*/*", "env/*"]       # serve only these; default all
```

- The agent is read-only. A SET is answered with `notWritable`.
- **SNMPv3** users must authenticate (`auth`: `sha`, `sha224`, `sha256`, `sha384`, `sha512` or `md5`). They must also encrypt (`priv`: `aes`, `aes192`, `aes256`, `aes192c`, `aes256c` or `des`), unless their `priv` is `none`. Prefer SHA-256 and AES.
- **v2c** communities come from the secrets file. They cross the network in clear text: use them only on a closed segment, or not at all.
- Requests from outside `allow` are dropped. Each source may send 200 requests a second, with bursts of 400.
- Port 161 needs `CAP_NET_BIND_SERVICE`; the systemd unit grants it.
- The **engine ID** is created on first start and kept in the database. The boot counter goes up at every start. The System page and the start-up log show the engine ID.

### What it serves

| Tree | OID | Content |
|---|---|---|
| SNMPv2-MIB system group | 1.3.6.1.2.1.1 | `sysDescr` (version and site name), `sysObjectID` 1.3.6.1.4.1.67518.2.3.1, `sysUpTime`, `sysContact`, `sysName` (the site id), `sysLocation` |
| ENTITY-MIB `entPhysicalTable` | 1.3.6.1.2.1.47.1.1.1 | A `sensor` row for every numeric and boolean point |
| ENTITY-SENSOR-MIB `entPhySensorTable` | 1.3.6.1.2.1.99.1.1 | The sensor's type, scale, precision, value, status, unit, time and update rate |
| SEMITRONICA-DC-EMS-MIB `dcEmsSite` | 1.3.6.1.4.1.67518.2.1.1 | Site id and name, version, point and alarm counts, the audit chain head |
| `dcEmsPointTable` | 1.3.6.1.4.1.67518.2.1.2 | Every point: key, name, unit, value as text, value × 1000, quality, age, device |
| `dcEmsAlarmTable` | 1.3.6.1.4.1.67518.2.1.3 | The alarm list: rule, name, severity, state, message, point, raise time |

Sensor types follow the unit: V (DC when the key names DC, a bus, a battery, PV, a sector, an MPPT or a string; AC otherwise), A, mA, W, kW, Hz, °C, and % for humidity. Other numbers are `other` sensors with two decimals. Booleans are `truthvalue` sensors. `entPhySensorOperStatus` is `ok` for good and simulated values, `unavailable` for stale values or no value yet, and `nonoperational` for bad ones.

A point keeps its index for good. Indices are stored in the database and never reused. The index is the same in the three tables, so `entPhysicalIndex` 12 and `dcEmsPointIndex` 12 are the same point.

The MIB is [`deploy/mibs/SEMITRONICA-DC-EMS-MIB.txt`](../deploy/mibs/SEMITRONICA-DC-EMS-MIB.txt). Load it in the NMS. It sits under Semitrónica's enterprise number 67518, arc 2. Arc 1 is the iON Smart Relay's own MIB.

```sh
# net-snmp, with the MIB
snmpwalk -v3 -l authPriv -u nms -a SHA-256 -A "$AUTH" -x AES -X "$PRIV" \
  -M +:deploy/mibs -m +SEMITRONICA-DC-EMS-MIB 192.0.2.10 dcEmsAlarmTable
snmptable -v3 -l authPriv -u nms -a SHA-256 -A "$AUTH" -x AES -X "$PRIV" \
  -M +:deploy/mibs -m +ENTITY-SENSOR-MIB:ENTITY-MIB 192.0.2.10 entPhySensorTable
```

## The trap receiver

```yaml
snmp:
  traps:
    listen: ["192.0.2.10:162"]
    community_secrets: [snmp_traps]           # v1 and v2c
    users: [{ name: ups, auth: sha256, auth_secret: snmp_v3_auth, priv: aes, priv_secret: snmp_v3_priv }]
    allow: ["192.0.2.0/24"]
    rules:
      - { id: ups-a-on-battery, name: UPS A on battery (trap), oid: 1.3.6.1.2.1.33.2.1, source: 192.0.2.40, hold: 90s }
      - { id: ups-a-alarm, oid: 1.3.6.1.2.1.33.2.3, clear_oid: 1.3.6.1.2.1.33.2.4, source: 192.0.2.40 }
```

Every trap from an allowed source with a valid community or user is written to the event journal, with its source and variables. A v1 trap's OID is built as RFC 3584 does: the enterprise, then 0, then the specific trap number.

A rule turns a trap into a boolean point, `snmp/trap.<id>` unless `point` names another. The point turns true when a trap with `oid` arrives, from `source` if given (an address or a network). It turns false when a trap with `clear_oid` arrives, or when no new trap arrived for `hold`. Then an alarm rule acts on the point like on any other:

```yaml
alarms:
  - id: ups-a-on-battery-trap
    name: UPS A on battery (trap)
    point: snmp/trap.ups-a-on-battery
    equals: { value: true, severity: critical }
```

The UPS-MIB (RFC 1628) notifications are `upsTrapOnBattery` 1.3.6.1.2.1.33.2.1 (resent every minute while on battery, hence `hold: 90s`), `upsTrapTestCompleted` .2.2, `upsTrapAlarmEntryAdded` .2.3 and `upsTrapAlarmEntryRemoved` .2.4. For other devices, take the OIDs from the vendor's MIB.

## The trap channel

A notification channel of type `snmp_trap` (see [Notifications](notifications.md)) sends:

| Notification | OID | When |
|---|---|---|
| `dcEmsTrapAlarmRaised` | 1.3.6.1.4.1.67518.2.0.1 | An alarm raised and its policy's delay passed |
| `dcEmsTrapAlarmCleared` | 1.3.6.1.4.1.67518.2.0.2 | An alarm this manager was told about cleared |
| `dcEmsTrapAlarmAcknowledged` | 1.3.6.1.4.1.67518.2.0.3 | Someone acknowledged it (with `notify_ack`) |
| `dcEmsTrapAlarmActive` | 1.3.6.1.4.1.67518.2.0.4 | A repeat, an escalation or a change of severity |
| `dcEmsTrapTest` | 1.3.6.1.4.1.67518.2.0.5 | A test of the channel |

The alarm notifications carry `dcEmsAlarmKey`, `dcEmsAlarmName`, `dcEmsAlarmSeverity`, `dcEmsAlarmMessage` and `dcEmsAlarmPoint`, indexed by the alarm's number. The test carries `dcEmsSiteId`.

```yaml
notifications:
  channels:
    - id: nms
      type: snmp_trap
      snmp_trap:
        target: 192.0.2.90:162
        version: v3
        user: { name: dc-ems, auth: sha256, auth_secret: snmp_v3_auth, priv: aes, priv_secret: snmp_v3_priv }
```

`version: v1` sends v2c notifications: a v1 trap cannot carry these OIDs. An SNMPv3 notification comes from the agent's engine. Configure the user on the manager with that engine ID: with net-snmp, `createUser -e 0x<engine ID> dc-ems SHA-256 "<auth>" AES "<priv>"` in `snmptrapd.conf`.
