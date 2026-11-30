# Time

Alarms, events and trends are only as good as their time stamps. dc-ems never sets the host clock itself: the operating system does, with chrony or systemd-timesyncd. dc-ems serves that time to the plant LAN, checks it, and keeps the iON Smart Relays on it.

```yaml
sntp:
  server:
    listen: ["192.0.2.10:123"]
    allow: ["192.0.2.0/24"]
  monitor:
    servers: ["192.0.2.1"]   # the site's NTP server
    interval: 5m
  relays:
    servers: ["192.0.2.10"]  # what the relays are told to use
```

## The host clock

Point chrony or systemd-timesyncd at the site's NTP server, or at a GPS receiver. On a network with no time source at all, set the clock by hand once and let dc-ems serve it (below).

With `system.clock_sync_alarm: true`, the built-in alarm `ems-clock-sync` is active while the kernel reports the clock as not synchronized. It is off by default, since an isolated LAN may have no time source.

## The SNTP server

dc-ems answers SNTP and NTP client requests (RFC 4330), so relays, PDUs and controllers can all take their time from it.

| Host clock | Answer |
|---|---|
| Synchronized | Stratum `stratum`, or by default the upstream's stratum plus one (3 without a monitor). The reference is the upstream server's address when the monitor has one. |
| Not synchronized, `local_stratum` above 0 (default 10) | The host clock as an uncalibrated local clock: stratum 10, reference `LOCL`. On an isolated LAN this keeps every device on the EMS's time. |
| Not synchronized, `local_stratum: 0` | A "kiss" packet with code `INIT`: clients keep looking for another server. |

Each client may ask 4 times in a burst, then once every 2 seconds. Beyond that it gets a `RATE` kiss. Port 123 needs `CAP_NET_BIND_SERVICE`; the systemd unit grants it.

## The clock monitor

The monitor asks the `servers` every `interval` (at least 16 s) and publishes:

| Point | Meaning |
|---|---|
| `site/clock.offset` | The host clock's offset to the best server, ms (positive: the EMS is behind) |
| `site/clock.offset_abs` | Its magnitude |
| `site/clock.delay` | The round trip, ms |
| `site/clock.upstream_stratum`, `site/clock.source` | The server in use |
| `site/clock.upstream_reachable` | Whether any server answered |

The built-in alarm `ems-clock-offset` warns at `system.clock_warning` (2 s by default) and is critical at `system.clock_critical` (30 s). `ems-time-server` warns when no server has answered for two intervals.

## The iON Smart Relays

Two relay commands, for the maintenance role:

- **`relay.sntp`**, with `sntp.relays` configured, sets the relay's SNTP servers (`servers`, up to three; by default the SNTP server's own address) and its time zone. The time zone is a POSIX string, by default derived from `site.timezone`: `WET0WEST,M3.5.0/1,M10.5.0` for Europe/Lisbon, the firmware's own default. Set `tz` to override it.
- **`relay.sync_clock`** asks the relay to synchronize with its SNTP servers now.

With `sntp.relays`, every `check_every` (1 minute by default; `0s` turns it off), dc-ems reads each relay's clock and publishes `<relay>/clock.offset` (seconds, relay minus EMS), `<relay>/clock.offset_abs` and `<relay>/clock.synced`. The built-in alarm `clock-<relay id>` warns when the offset stays above `max_offset` (5 s) for two minutes.
