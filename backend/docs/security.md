# Security

dc-ems supervises equipment that can hurt people and damage plant. It is built for a closed plant network. It must never be reachable from the internet.

## Network

- The service binds only to the addresses in `server.listen`, or to the plant LAN interface in `server.interface`. It refuses `0.0.0.0` and `[::]` unless `allow_wildcard` is set.
- Put the devices and the service on a network segment of their own. Allow operator stations to reach port 8443 only.
- The service talks to the devices; the devices never need to reach it.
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

## Secrets

- Device passcodes and the first administrator's password live in the secrets file, outside the repository.
- dc-ems refuses a secrets file that other users can read.
- Configuration files hold no secrets. Example files use documentation addresses only.

## Devices

- iON Smart Relays get their passcode in the `X-API-Key` header on every request. The relay certificate is a `*.local` wildcard, so dc-ems checks it against a pinned CA (`ca_file`) instead of the host name. Without `ca_file`, a certificate is only accepted with `insecure_skip_verify`, which is for test benches.
- Modbus has no authentication. Protect it with network segmentation.

## What dc-ems does not do

- It does not replace the controllers' protection. Pre-charge, overcurrent and overvoltage protection run in the controllers.
- It sends no e-mail or SMS, and calls no cloud service.
- It does not check software updates. Install updates by hand.

## Reporting a problem

Report vulnerabilities privately to Semitrónica, not in a public issue.
