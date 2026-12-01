# Notifications, alarm schedules and timers

Alarms reach people through **channels**. **Policies** decide which alarms go to which channels, when, and how often. **Alarm schedules** ignore or silence chosen alarms at set times. **Timers** send commands at set times.

[`deploy/config.example.yaml`](../deploy/config.example.yaml) has a full example. `dc-ems validate` checks every block below.

## Channels

```yaml
notifications:
  base_url: https://192.0.2.10:8443/data-centers/   # messages link to the alarm list there
  channels:
    - { id: log, type: log }
    - id: duty-email
      type: email
      email: { server: mail.example.net:587, from: "dc-ems <dc-ems@example.net>", to: [duty@example.net],
               username: dc-ems@example.net, password_secret: smtp_password }
```

| Type | Sends | Settings |
|---|---|---|
| `log` | Nothing. It writes the message to the service log and the notification log. | |
| `email` | One mail to all the `to` addresses, through an SMTP server. | `server` (host:port), `security` (`starttls` by default, `tls`, or `none` for a server on the same host only), `from`, `to`, `username` with `password_secret`, `ca_file` |
| `sms` | One HTTP request per number, to an SMS gateway on the LAN. | `url`, `method` (POST), `to`, `body`, `content_type`, `headers`, `header_secrets`, `max_length` (160), `ca_file` |
| `webhook` | The message as JSON, in a POST. | `url`, `signing_secret`, `headers`, `header_secrets`, `ca_file` |
| `snmp_trap` | An SNMP notification of SEMITRONICA-DC-EMS-MIB to a management system. | `target` (host:port, port 162 by default), `version` (`v2c` or `v3`), `community_secret` or `user` |

Secrets, such as passwords and tokens, go in the secrets file. The configuration only names them.

- **`dry_run: true`** writes each message to the notification log, with its recipients and text, and sends nothing. Use it while commissioning.
- **Test a channel** from the Notifications page (**Send a test**, admin only). The answer shows the result straight away.
- A failed send is tried twice more, after 5 and 30 seconds. While a channel's last attempt failed, the built-in alarm `ems-notifications` is active.
- Each channel sends from its own queue, so a slow mail server never delays an SMS.

### SMS gateways

The body is a Go template with `.To` (the number) and `.Text` (the message, at most `max_length` characters). `{{json .Text}}` writes a JSON string, `{{query .Text}}` a URL-encoded one. The default body is `{"to": {{json .To}}, "text": {{json .Text}}}`. A gateway that takes a form:

```yaml
    - id: duty-sms
      type: sms
      sms:
        url: https://192.0.2.80/cgi-bin/sms
        content_type: application/x-www-form-urlencoded
        body: "number={{query .To}}&message={{query .Text}}"
        to: ["+351910000000"]
        header_secrets: { Authorization: sms_token }   # the header's value is the secret sms_token
```

### Webhooks

The body is JSON:

```json
{
  "site": { "id": "plant-1", "name": "Plant 1", "timezone": "Europe/Lisbon" },
  "event": "raise",
  "time": "2026-12-12T09:14:03Z",
  "subject": "[Plant 1] CRITICAL alarm: UPS A on battery",
  "text": "UPS A on battery: true\n\nSeverity:  critical\nRaised:    2026-12-12 09:13:33 WET\n...",
  "link": "https://192.0.2.10:8443/data-centers/alarms",
  "policy": "critical",
  "level": 1,
  "alarm": { "id": 42, "key": "ups-a-on-battery", "severity": "critical", "message": "UPS A on battery: true", "...": "..." }
}
```

`event` is `raise`, `repeat`, `escalate`, `deescalate`, `ack`, `clear` or `test`. `text` is the same text as the e-mail body. `level` is the escalation level, from 1. `alarm` is the alarm as `GET /api/v1/alarms` returns it. `actor` names the user who acknowledged, or who sent the test.

With `signing_secret`, the header `X-DCEMS-Signature: sha256=<hex>` carries the HMAC-SHA-256 of the body, keyed with that secret. The receiver should compute the same and compare in constant time.

### SNMP traps

The trap OIDs and their objects are in [SNMP](snmp.md#the-trap-channel).

## Policies

```yaml
  policies:
    - id: critical
      match: { severities: [critical] }
      delay: 30s
      repeat: 15m
      notify_ack: true
      escalation:
        - { after: 0s, channels: [duty-email, nms] }
        - { after: 15m, channels: [duty-sms] }
    - id: warnings
      match: { severities: [warning] }
      delay: 5m
      escalation:
        - { after: 0s, channels: [duty-email] }
```

The first policy whose `match` fits an alarm applies. `match` takes `severities`, `rules` (alarm rule ids) and `points` (point keys). Every field given must fit. Rules and points take patterns such as `zone*-leak` or `ups-a/*`. An empty `match` fits every alarm. An alarm that no policy matches notifies no one.

| Setting | Meaning |
|---|---|
| `delay` | How long the alarm must stay active and unacknowledged before the first message. An alarm acknowledged or cleared sooner sends nothing. Without a delay, the first message goes out as the alarm raises. |
| `escalation` | Levels, each with the channels it adds and the time after the delay at which it starts. Each level is told once. |
| `repeat` | While the alarm stays active and unacknowledged, tell every level reached again at this period (at least 1m). Without it, each level is told once. |
| `max_repeats` | Stop repeating after this many. 0 is no limit. |
| `notify_clear` | Tell everyone already told when the alarm clears. On by default. |
| `notify_ack` | Tell everyone already told when someone acknowledges it. Off by default. |

With the `critical` policy above, an alarm that raises at 09:00:00 and stays unacknowledged:

| Time | Message |
|---|---|
| 09:00:30 | `raise` to duty-email and nms |
| 09:15:30 | `escalate` to duty-sms, the second level |
| 09:30:30 | `repeat` to duty-email, nms and duty-sms |
| when acknowledged | `ack` to the same three; the repeats stop |
| when cleared | `clear` to the same three |

If the severity changes, those already told hear `escalate` (warning to critical) or `deescalate`. If another policy applies to the new severity, it starts from its first level after its own delay.

A shelved alarm sends nothing. When the shelving ends, the alarm starts again from the delay.

After a restart, dc-ems reads the notification log and carries on: an alarm already told is not told again, and the repeats keep their period.

The Notifications page lists the channels with their last result, the policies, the alarm schedules, every alarm being followed with the next message due, and the notification log.

## Alarm schedules

```yaml
alarm_schedules:
  - id: office-hours-doors
    name: Doors during office hours
    rules: ["zone*-door"]
    effect: ignore
    weekly: [{ days: [weekdays], from: "08:00", to: "19:00" }]
  - id: maintenance-ups-a
    name: UPS A maintenance
    points: ["ups-a/*"]
    effect: silence
    dates: [{ from: "2026-12-12T08:00", to: "2026-12-12T14:00" }]
```

- **`ignore`**: the selected alarms do not raise while the schedule is active. When it ends, an alarm whose condition still holds raises at the next sample. An alarm that was already active stays in the list.
- **`silence`**: the alarms raise and show as usual, but send no messages. A policy's delay counts from the end of the silence.

`rules` and `points` select the alarms, with patterns. `weekly` windows take `days` (`mon` to `sun`, `weekdays`, `weekends`, `daily`) and `from`/`to` times. A `to` earlier than `from` runs past midnight. `dates` are one-off periods, `2026-12-24` or `2026-12-24T08:00`. All times are in `site.timezone`.

## Timers

```yaml
timers:
  - id: fan-day
    name: Extract fan on in the morning
    at: "08:00"
    days: [weekdays]
    command: { action: io.set, target: sim-room, point: io.do2, value: true }
  - id: lights-christmas
    name: Lights off on Christmas Eve
    dates: ["2026-12-24T18:00"]
    command: { action: relay.set, target: relay-pdu-a, channel: 4, value: false }
```

A timer's command goes through the same checks as a user's. It runs with `role` `operator` (the default) or `maintenance`. The command log shows it as user `timer:<id>`. If the device does not communicate at that moment, the command is rejected and logged.

A timer that was due while dc-ems was stopped does not fire late: commands are never sent late. A restart within the same minute does not fire it twice. `disabled: true` keeps a timer in the file without running it. The IO tab of the dashboard lists the timers with their last and next run.
