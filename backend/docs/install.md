# Installation

This guide installs dc-ems on a Raspberry Pi 5 or an x86 thin client running Debian 12 or Raspberry Pi OS (64-bit). The steps are the same on both. Only the binary differs.

## What you need

- The board, on the plant LAN, with a fixed address.
- For Modbus RTU: a USB to RS-485 adapter.
- A computer to build the binary, with Go 1.26 or later. The board needs no Go.

## 1. Build

On the build computer, in `backend/`:

```sh
# Raspberry Pi 5
CGO_ENABLED=0 GOOS=linux GOARCH=arm64 go build -trimpath -ldflags "-s -w -X main.version=$(git describe --tags --always)" -o dc-ems ./cmd/dc-ems
# x86 thin client
CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build -trimpath -ldflags "-s -w" -o dc-ems ./cmd/dc-ems
# BeagleBone Black (32-bit ARM)
CGO_ENABLED=0 GOOS=linux GOARCH=arm GOARM=7 go build -trimpath -ldflags "-s -w" -o dc-ems ./cmd/dc-ems
```

The binary is static. It needs no libraries on the board. CI builds the same three binaries on every push.

Build the web apps too:

```sh
pnpm install && pnpm build          # in this repository: dist/
pnpm install && pnpm build          # in dc-microgrid-app: dist/
```

## 2. Install

Copy `dc-ems`, `deploy/`, and the two `dist/` folders to the board. Then, on the board:

```sh
sudo useradd --system --home /var/lib/dc-ems --shell /usr/sbin/nologin dc-ems
sudo install -m 755 dc-ems /usr/local/bin/dc-ems
sudo install -d -m 750 -o dc-ems -g dc-ems /etc/dc-ems /var/lib/dc-ems
sudo install -d /usr/share/dc-ems/web
sudo cp -r dist-data-centers /usr/share/dc-ems/web/data-centers
sudo cp -r dist-dc-microgrid /usr/share/dc-ems/web/dc-microgrid
sudo cp -r deploy/maps /etc/dc-ems/maps
sudo install -d /usr/share/dc-ems/mibs && sudo cp deploy/mibs/*.txt /usr/share/dc-ems/mibs/
sudo install -m 640 -o root -g dc-ems deploy/config.example.yaml /etc/dc-ems/config.yaml
sudo install -m 600 -o dc-ems -g dc-ems deploy/secrets.example.yaml /etc/dc-ems/secrets.yaml
sudo install -m 644 deploy/dc-ems.service /etc/systemd/system/dc-ems.service
```

## 3. Configure

1. Edit `/etc/dc-ems/config.yaml`. Set the site, the LAN interface, the devices and the alarms. The example explains each block. Then, as the site needs them: notifications and alarm schedules ([Notifications](notifications.md)), the SNMP agent and trap receiver ([SNMP](snmp.md)), time ([Time](time.md)), and the audit key.
2. Edit `/etc/dc-ems/secrets.yaml`. Put each relay's 8-digit passcode in quotes. Set a long first administrator password. Fill in, or delete, the other secrets the example lists: SNMP communities and passphrases, mail and SMS credentials, the webhook and audit keys. Keep a copy of the audit key offline.
3. Check the result:

```sh
sudo -u dc-ems dc-ems validate --config /etc/dc-ems/config.yaml
```

It lists every problem with its place in the file. Fix them until it prints `the configuration is valid`.

## Time

Before starting, make sure the board's clock is synchronized: dc-ems stamps every value and event with it, and serves it to the LAN.

```sh
timedatectl                                  # "System clock synchronized: yes"
sudo timedatectl set-ntp true                # systemd-timesyncd, or install chrony
```

Point it at the site's NTP server in `/etc/systemd/timesyncd.conf` (`NTP=192.0.2.1`) or in chrony's configuration. On a network with no time source, set the clock once with `sudo date -s` and let dc-ems serve it as a local clock (see [Time](time.md)).

## 4. Start

```sh
sudo systemctl daemon-reload
sudo systemctl enable --now dc-ems
journalctl -u dc-ems -f
```

The log shows the TLS certificate fingerprint (`sha256=...`). Compare it with what the browser shows the first time it warns about the certificate. Then accept the certificate on each operator device.

Open `https://<board address>:8443/`. Log in as the first administrator. You must choose a new password. Then remove `bootstrap_admin` from the secrets file and create the other users (Users page, or `dc-ems user add`).

## 5. Check

- `https://<address>:8443/health` answers `"status":"ok"` when every device communicates.
- The Devices page shows each device's state, last error and poll time.
- `curl -k https://<address>:8443/metrics` works from the board itself and from the networks in `server.metrics_allow`.
- The System page shows the clock synchronized, and the SNMP agent with its engine ID when it is configured. Give the NMS the MIB in `/usr/share/dc-ems/mibs`.
- On the Notifications page, send a test over each channel.

## Maintenance

- **Change the configuration:** edit, run `dc-ems validate`, then `sudo systemctl reload dc-ems`. A valid file restarts the service in place in well under a second. An invalid one is logged and ignored; the service keeps running.
- **Restart:** `sudo systemctl restart dc-ems`. Start-up takes under a second.
- **Back up:** `sqlite3 /var/lib/dc-ems/dc-ems.db ".backup '/media/usb/dc-ems.db'"` copies a consistent database while the service runs. Keep `/etc/dc-ems` too.
- **Update:** replace `/usr/local/bin/dc-ems` and restart. The database schema upgrades itself. An older binary refuses a newer database.
- **Disk:** a raw sample takes about 27 bytes (measured), so 100 points at 1 s for 7 days take about 1.6 GB. The one-minute tier takes about 2 GB per year for 100 points. Shorten `storage.retention` on small SD cards, or put the database on an SSD.
- **Backup tool:** `sudo apt install sqlite3` gives the `sqlite3` command used above.

## Ports below 1024

The SNMP agent (161), the trap receiver (162) and the SNTP server (123) need `CAP_NET_BIND_SERVICE`. The systemd unit grants that capability and no other. If the configuration uses none of these ports, empty `CapabilityBoundingSet=` and remove `AmbientCapabilities=` in the unit.

The Docker image runs as a non-root user, which cannot bind them: Docker gives no ambient capabilities. Run the container with `--user 0:0 --cap-drop ALL --cap-add NET_BIND_SERVICE`, or use the systemd installation for SNMP and SNTP on their standard ports.

## Memory

The unit limits the service to 300 MB (`MemoryMax`) and asks Go to stay under 200 MB (`GOMEMLIMIT`). With about 70 points it uses about 40 MB.

## Docker

The `Dockerfile` builds a multi-architecture image. Use host networking, so the service can bind the LAN address:

```sh
docker run -d --name dc-ems --network host --restart unless-stopped \
  -v /etc/dc-ems:/etc/dc-ems:ro -v dc-ems-data:/var/lib/dc-ems \
  --device /dev/ttyUSB0 dc-ems
```
