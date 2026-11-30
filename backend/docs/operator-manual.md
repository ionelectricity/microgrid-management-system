# Operator manual

## Roles

| Role | Can |
|---|---|
| Viewer | See live values, trends, alarms, notifications, the event log and the command log. |
| Operator | Also acknowledge and shelve alarms, switch relays and outputs, change evcc charge modes, pre-charge, open and reset sectors. |
| Maintenance | Also change setpoints, relay group modes and battery modes, set the relays' clocks, verify the audit trail, and start simulated incidents. |
| Admin | Also manage users and send test notifications. |

Sessions end after 30 minutes without activity, and after 12 hours in any case.

## Reading values

Every value has a quality:

- **good**: read from the device in the last poll.
- **stale**: the device stopped answering. This is the last value it gave. Do not act on it.
- **bad**: the device reported the value as invalid, or refused to send it.
- **simulated**: it comes from the simulator, not from hardware. The screens show a banner whenever simulated values are on display.

A device that stops answering raises a critical communication alarm. Its values turn stale within three polls.

## The dashboard

The dashboard shows the whole site, live:

- **Environment**: each zone's temperature against its limits, humidity and dew point, the active alarms, and the temperatures of the last 24 hours.
- **Power**: the UPSs (on mains or on battery, charge, runtime, load, voltages, battery temperature), the inverters and batteries (Deye, SunSpec), evcc with its loadpoints, the PSUs, PDUs and meters with what they measure, the iON relays with their channels, the DC microgrid with its bus band and sectors, and PUE.
- **Security**: door, leak, smoke and fire contacts, active ones first, with their alarms.
- **IO**: the dry-contact inputs and outputs, and the timers that switch outputs.

Buttons on the dashboard send commands. Each asks you to confirm, with an optional reason for the command log. A button is greyed out when your role cannot use it.

## Alarms

An alarm goes through these states:

1. **Active, unacknowledged.** The condition is present and nobody has seen it yet.
2. **Active, acknowledged.** Someone has seen it. The condition is still present.
3. **Cleared, unacknowledged.** The condition went away before anyone acknowledged it.
4. The alarm leaves the list when it is both cleared and acknowledged. It stays in the history.

If the condition gets worse (warning to critical), the alarm needs a new acknowledgement.

**Acknowledge** an alarm when you have seen it and know what to do. Add a comment if it helps the next shift.

**Shelve** an alarm only when it is a known nuisance, such as a sensor being replaced. Give a reason. Shelving lasts from 1 minute to 24 hours. When it ends, the alarm comes back and needs acknowledging if its condition is still present. A shelved alarm sends no notifications.

**Alarm schedules** can keep chosen alarms from raising at set times (door contacts during office hours), or let them raise without notifying anyone (a maintenance window). The Notifications page shows which schedules are active now.

Besides the alarms of the site's configuration, dc-ems raises its own:

| Alarm | Means |
|---|---|
| `comms-<device>` | The device does not answer. |
| `ems-database` | The database cannot be written: history, events and alarms are not being saved. Critical. |
| `ems-disk` | Little free disk space for the database. |
| `ems-historian`, `ems-journal` | Samples or events were lost in the last 5 minutes. |
| `ems-restart` | dc-ems restarted after an unexpected stop (power cut, crash). Acknowledge it once you know why. |
| `ems-notifications` | A notification channel failed. See the Notifications page. |
| `ems-clock-offset`, `ems-time-server`, `ems-clock-sync` | The EMS clock is off, cannot be checked, or is not synchronized. |
| `clock-<relay>` | A relay's clock is off by more than `sntp.relays.max_offset` (5 s by default). |
| `dc-bus-operating-state`, `dc-insulation`, `dc-leakage`, `dc-sector-<id>-fault` | With the DC module: the bus outside normal operation, low insulation, residual current, a sector fault. |

## Notifications

The Notifications page shows who is told about which alarm, and when:

- the channels (e-mail, SMS, webhook, SNMP trap), each with its last result. An admin can **send a test**;
- the policies: which alarms, the delay before the first message, the repeats and the escalation levels;
- the alarm schedules;
- the alarms being followed, with who was told and the next message due;
- the notification log: every message, sent, failed or written as a dry run. Click a row for its full text.

Acknowledging an alarm stops its repeats and escalation. A message is only sent if the alarm is still active and unacknowledged after the policy's delay.

## Commands

Every command:

1. asks you to confirm it;
2. is checked against your role and the device's state;
3. is sent only if the device communicates;
4. is dropped if it cannot be sent within 10 seconds (it is never sent late);
5. is logged with your name, the time, the target, the value and the result.

The result is one of:

| Result | Meaning |
|---|---|
| confirmed | The device accepted it and now reports the expected state. |
| sent | The device accepted it. There is no reading to confirm it with. |
| unconfirmed | The device accepted it, but did not report the expected state in time. Check the device. |
| refused | The device said no. The message says why. |
| rejected | dc-ems did not send it. The message says why (role, state, communication). |
| expired | It could not be sent in time. Nothing was sent. |
| failed | Sending failed. The device may or may not have acted. Check it. |

dc-ems never works around a controller's own safety logic. It only asks the controller to act.

## DC sectors

Each sector controller runs the pre-charge sequence of VDE SPEC 90037 Table 9.1:

| State | Name | What happens |
|---|---|---|
| 0 | Not ready | Both contacts open. Waiting for the bus voltage UA to reach U1. |
| 1 | Waiting | The bus is up. A pre-charge can start once T1 has passed. |
| 2 | Pre-charging | The sector charges through the pre-charge resistor. |
| 3 | Main charging | Both contacts closed for T3. |
| 4 | Closed | Normal operation. |
| 5 | Error: pre-charge timeout | UB did not reach UA within T2. |
| 6 | Error: pre-charge overcurrent | Too much current while pre-charging. |
| 7 | Error: undervoltage | UA fell to Umin. |
| 8 | Error: overvoltage | UA reached Umax. |
| 9 | Error: overcurrent | Too much current in operation. |
| 10 | Error: overtemperature | The pre-charge resistor is too hot. |

**To close a sector:** wait for state 1, then press **Pre-charge**. The controller charges the sector and closes it by itself. The command is confirmed when the state moves to 2, 3 or 4.

**To open a sector:** press **Open**.

**To reset a fault:** press **Reset**. dc-ems refuses the reset while the fault's cause persists, as the controller would: for an undervoltage, until UA is back at or above Umin; for an overvoltage, until UA is below Umax; for an overtemperature, until the resistor has cooled below Tmax. After a reset the sector returns to state 0, then 1.

The bus band (B1 to B7) and operating state (A1 to A7) follow Tables 7.1 and 7.2. The installation uses the 540 V variant: B3, normal, runs from 485 V to 750 V between L+ and L-.

## Trends and exports

Trends show the mean of each interval, with its minimum and maximum. Short ranges (under 20 minutes) show every sample. The export button downloads the same data as CSV, with UTC times.

## The System page

- **Time**: the EMS clock and whether the operating system keeps it synchronized, the SNTP server's state, and the offset to each upstream time server.
- **SNMP**: the agent's addresses, engine ID and users, and the trap receiver.
- **Audit trail**: the newest link of the hash chain. Maintenance users can **verify the chain**: dc-ems recomputes every link and reports *Intact*, or the first entry that was changed or removed. Write down the head now and then; a later check that ends at the same hash proves nothing before it was changed.
- **Activity**: the event log, filtered by user and by kind.

## Event log

The event log lists logins, device communication changes, alarm changes, commands, notifications, SNMP traps and configuration reloads. Commands sent by a timer show the user `timer:<id>`.
