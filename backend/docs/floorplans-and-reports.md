# Floor plans and reports

## Floor plans

A floor plan is a drawing of a room or a site with live markers on it.

```yaml
floorplans:
  - id: room1
    name: Room 1
    image: floorplans/room1.svg   # SVG, PNG, JPEG or WebP, relative to config.yaml, at most 10 MiB
    width: 1200                   # the image's coordinates: the SVG viewBox,
    height: 700                   # or a picture's pixels
    markers:
      - { x: 300, y: 230, label: Cold aisle A, points: [env-a/inlet_temp, env-a/humidity] }
      - { x: 700, y: 145, label: UPS A, device: ups-a, points: [ups-a/ups.battery.charge] }
```

A marker shows its first point's value, and every point in its tooltip.
It is red for an open critical alarm on one of its points (or on its
device), amber for a warning, grey when a value is stale or missing or
the device does not answer, green otherwise.

The image is read once at start and served from memory. An SVG is served
with a content security policy that forbids scripts and outside loads,
even when it is opened on its own; `demo-site.svg` in `deploy/floorplans`
is an example. On the Floor plan page, maintenance users can click the
plan to place markers: the page writes them as YAML to paste into the
configuration, since the plan's markers are part of config.yaml.

## Site report

The site report is a PDF for a period, in the site's time zone:

- **Energy**: each meter's energy, return energy and grid cost, the share
  of slots stored, and a chart by hour, day or month;
- **Environment**: each zone's temperature and humidity, minimum, mean
  and maximum, and the minutes above the warning limit of a high alarm on
  the point; the PUE;
- **Communication availability**: the share of the recorded minutes in
  which each device answered, and the share of the period dc-ems was
  recording;
- **Alarms**, **notifications** and **commands**: counts, and the first
  300, 100 and 200 entries.

Everything comes from the database: the energy slots, the historian's
one-minute tier and the logs. It is drawn with go-pdf/fpdf (MIT) in the
Go fonts (BSD), so names in any Latin script print as written.

Download it from the Reports page, or `GET /api/v1/reports/site.pdf?from=…&to=…`
(any role, at most 366 days). At most two reports are made at once.

### Schedules

```yaml
reports:
  archive_dir: /var/lib/dc-ems/reports   # keep every scheduled report; optional
  keep: 1095d                            # default 3 years
  schedules:
    - { id: daily, name: Daily site report, period: day, at: "06:00", channels: [duty-email] }
    - { id: monthly, name: Monthly site report, period: month, at: "07:00", channels: [duty-email, manager-email] }
```

`period` is `day`, `week` (Monday to Sunday) or `month`. The report for a
period is made at `at` on the first day after it, kept in `archive_dir`
as `<site>-<schedule>-<period>.pdf` (written to a temporary file and
renamed, mode 0640), and sent as an attachment over the `channels`, which
must be e-mail channels. Messages go through the channel's queue, with
its retries, its dry run and the notification log. A report missed while
dc-ems was stopped is made when it starts, the latest period only; a new
schedule starts with the period in progress. A failed report is tried
again 15 minutes later. The systemd unit lets the service write only
under `/var/lib/dc-ems`, so keep the archive there.

The Reports page lists the schedules and the archive, and maintenance
users can make a schedule's latest report at once ("Make now").
