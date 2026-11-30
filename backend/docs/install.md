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
sudo install -m 640 -o root -g dc-ems deploy/config.example.yaml /etc/dc-ems/config.yaml
sudo install -m 600 -o dc-ems -g dc-ems deploy/secrets.example.yaml /etc/dc-ems/secrets.yaml
sudo install -m 644 deploy/dc-ems.service /etc/systemd/system/dc-ems.service
```

## 3. Configure

1. Edit `/etc/dc-ems/config.yaml`. Set the site, the LAN interface, the devices and the alarms. The example explains each block.
2. Edit `/etc/dc-ems/secrets.yaml`. Put each relay's 8-digit passcode in quotes. Set a long first administrator password.
3. Check the result:

```sh
sudo -u dc-ems dc-ems validate --config /etc/dc-ems/config.yaml
```

It lists every problem with its place in the file. Fix them until it prints `the configuration is valid`.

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

## Maintenance

- **Change the configuration:** edit, run `dc-ems validate`, then `sudo systemctl reload dc-ems`. A valid file restarts the service in place in well under a second. An invalid one is logged and ignored; the service keeps running.
- **Restart:** `sudo systemctl restart dc-ems`. Start-up takes under a second.
- **Back up:** `sqlite3 /var/lib/dc-ems/dc-ems.db ".backup '/media/usb/dc-ems.db'"` copies a consistent database while the service runs. Keep `/etc/dc-ems` too.
- **Update:** replace `/usr/local/bin/dc-ems` and restart. The database schema upgrades itself. An older binary refuses a newer database.
- **Disk:** a raw sample takes about 27 bytes (measured), so 100 points at 1 s for 7 days take about 1.6 GB. The one-minute tier takes about 2 GB per year for 100 points. Shorten `storage.retention` on small SD cards, or put the database on an SSD.
- **Backup tool:** `sudo apt install sqlite3` gives the `sqlite3` command used above.

## Memory

The unit limits the service to 300 MB (`MemoryMax`) and asks Go to stay under 200 MB (`GOMEMLIMIT`). With about 70 points it uses about 40 MB.

## Docker

The `Dockerfile` builds a multi-architecture image. Use host networking, so the service can bind the LAN address:

```sh
docker run -d --name dc-ems --network host --restart unless-stopped \
  -v /etc/dc-ems:/etc/dc-ems:ro -v dc-ems-data:/var/lib/dc-ems \
  --device /dev/ttyUSB0 dc-ems
```
