# Security

dc-ems supervises equipment that can hurt people and damage plant. It is built for a closed plant network. It must never be reachable from the internet.

## Network

- The service binds only to the addresses in `server.listen`, or to the plant LAN interface in `server.interface`. It refuses `0.0.0.0` and `[::]` unless `allow_wildcard` is set. The SNMP and SNTP listeners follow the same rule.
- Put the devices and the service on a network segment of their own. Open only what is used:

| Port | From | For |
|---|---|---|
| 8443/tcp | operator stations | HTTPS |
| 161/udp | the management system | the SNMP agent |
| 162/udp | UPSs, PDUs | SNMP traps |
| 123/udp | relays and controllers | SNTP |

- Each UDP service takes an `allow` list of networks and drops everything else. The SNMP agent answers each source at most 200 times a second, the SNTP server once every 2 seconds after a short burst.
- `/metrics` answers only loopback and the networks in `server.metrics_allow`.

## TLS

- HTTPS is on by default, with TLS 1.2 or later.
- `self_signed` mode creates an ECDSA P-256 certificate on first start. The log prints its SHA-256 fingerprint. Check it when a browser first meets the certificate.
- Prefer a certificate from the site's own CA (`mode: files`).
- `mode: off` is only for a TLS-terminating proxy on the same host.

## Users and sessions

- Local users only. Passwords are hashed with argon2id (19 MiB, 2 passes by default). A password needs at least 12 characters.
- New accounts must choose a new password at the first login.
- Sessions are 256-bit random tokens in an httpOnly, SameSite=Strict, Secure cookie. The database keeps only their SHA-256.
- Sessions end after 30 minutes idle and 12 hours in all. Disabling a user or resetting a password ends their sessions.
- Five failed logins in 15 minutes lock the user name and the client address for 1 minute, doubling up to 15 minutes. Failed logins are logged.
- The last active administrator cannot be removed, disabled or demoted.

## Requests

- Every request that changes something needs the session's CSRF token in `X-CSRF-Token`.
- Browser requests from other origins are refused. Only the server's own origin and `server.trusted_origins` pass. The WebSocket checks the origin too.
- Responses carry a strict Content Security Policy, `X-Frame-Options: DENY` and `nosniff`.
- Request bodies are limited to 1 MB. Unknown JSON fields are errors.

## Commands

- Each command needs a role, an explicit confirmation and a fresh device state.
- Sector commands go through the Table 9.1 checks. They cannot be sent straight to a device id.
- A command expires after 10 seconds. It is never queued for later and never retried after a communication loss.
- Every command, accepted or not, is in the command log.

## SNMP

- The agent is read-only. It refuses every SET.
- Use SNMPv3 with authentication and privacy (SHA-256 and AES). Each user needs both passphrases, at least 8 characters, in the secrets file.
- v2c communities cross the network in clear text, and anyone who sees one can read every point. Use them only on a closed segment, with `allow` set, or not at all.
- The trap receiver drops traps from outside `allow` and traps without a configured community or v3 user. Rules can also check each trap's `source`.

## Notifications

- E-mail uses STARTTLS or TLS, checked against the system's CAs or `ca_file`. Without them dc-ems sends nothing, unless the mail server runs on the same host (`security: none`).
- Webhooks can be signed (`X-DCEMS-Signature`, HMAC-SHA-256). Check the signature at the receiver.
- SMTP passwords, SMS tokens and signing keys live in the secrets file.

## Audit trail

- Every journal entry carries a hash of the previous entry's hash and its own content. Changing, removing or reordering a stored entry breaks the chain; `dc-ems audit verify` and the System page find where.
- With `audit.key_secret`, the hash is an HMAC with that key, so someone who can write the database but does not have the key cannot rebuild the chain. Keep a copy of the key offline: without it the chain cannot be verified.
- Without a key, the chain still shows any change made by someone who does not recompute the whole chain.
- Retention removes old entries; the chain then starts from the oldest one kept, which is recorded. A new key starts a new chain from that point.
- Record the head (`GET /api/v1/audit`, or `dcEmsAuditHead` over SNMP) outside the EMS now and then. A later verification that ends at the same hash proves the journal up to it was not changed.

## Secrets

- Device passcodes, SNMP communities and passphrases, notification credentials, the audit key and the first administrator's password live in the secrets file, outside the repository.
- dc-ems refuses a secrets file that other users can read.
- Configuration files hold no secrets. Example files use documentation addresses only.

## Devices

- iON Smart Relays get their passcode in the `X-API-Key` header on every request. The relay certificate is a `*.local` wildcard, so dc-ems checks it against a pinned CA (`ca_file`) instead of the host name. Without `ca_file`, a certificate is only accepted with `insecure_skip_verify`, which is for test benches.
- Modbus has no authentication. Protect it with network segmentation.

## The service

- It runs as its own user, with `NoNewPrivileges`, a read-only system, and only `CAP_NET_BIND_SERVICE`, for the SNMP and SNTP ports.
- It reads the kernel's clock state (`adjtimex`, read-only). Without `CAP_SYS_TIME` it cannot change the clock.

## What dc-ems does not do

- It does not replace the controllers' protection. Pre-charge, overcurrent and overvoltage protection run in the controllers.
- It calls no cloud service. It sends e-mail, SMS, webhooks and traps only to the servers its configuration names.
- It does not set the host clock. chrony or systemd-timesyncd does.
- It does not check software updates. Install updates by hand.

## Reporting a problem

Report vulnerabilities privately to Semitrónica, not in a public issue.
