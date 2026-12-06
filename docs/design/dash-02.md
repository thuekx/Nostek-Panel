# DASH-02 — Dashboard with modern charts

Status: BUILT v1.64.0 (2026-12-04), wave 2 (visitors by country, GEO-1 = A) included.

## What
The dashboard is redesigned from plain bars and tables into cards with charts, and the website pages get charts too.

- **Server card in the style of a "fetch" tool:** the Nostek mark next to the host name, operating system, kernel and
  architecture, CPU model and count, physical or virtual machine, memory and swap, disk, uptime, Docker version and
  image count, panel release and time zone.
- **Gauges** (half circles) for CPU, memory and disk, coloured by state (ok, attention, problem). A value that could
  not be read, or a CPU sample older than three sampling steps (15 minutes), is grey with "—" and never green.
  Under each gauge: CPU over 24 hours, memory cache and swap, free disk and Docker images.
- **CPU and memory** over 24 hours (5-minute points), 7 days (hourly) or 31 days (daily), as one chart with one
  axis: both in percent of the whole server. Pointing at the chart shows the time and both values.
- **Load** 1 / 5 / 15 minutes, the share of the CPUs busy, a 24-hour line and the running processes.
- **Network** in and out (bytes per second) over the same range: new samples from the agent.
- **Containers** as a donut (running, stopped, paused) and the last backup.
- **Visits to all websites, today:** requests, visitors, bandwidth and errors compared with yesterday, requests per
  hour over the last 24 hours, the busiest websites (top 5 + other) and answers by class (2xx-5xx) as donuts.
- **What fills the disk** as a donut (websites, Docker, trash, system and other, free), loaded after the page
  because the disk walk can take seconds.
- **Failed panel sign-ins** in the last 24 hours, per hour, from the fail2ban log (SRV-01).
- The live parts refresh every 15 seconds while the page is visible; the time stamp shows when the data was read
  (with its zone) and says so when a refresh fails.

Website pages:
- **Statistics:** requests and visitors per day (or requests per hour for one day) as an area chart, today per hour
  as a heat strip, answers by class and people against bots as donuts, CPU (percent of the server) and memory
  (against the limit) as line charts. Every chart keeps its numbers as a table under "Show as a table".
- **Stack card** on a website's page: CPU and memory of each container as rings, updated live as before.

## How
- `panel/internal/chart`: SVG drawn on the server (gauge, donut with legend, line / area with a hover column per
  point, sparkline, 24-hour strip). No new library and no script needed to see them; they pass the page's
  Content-Security-Policy (attributes and classes only, never a style attribute). Labels are escaped; numbers are
  formatted in Go. `app.js` only animates what is drawn (anime.js, off with "reduce motion").
- Colours: six series colours `--k1`..`--k6` per theme, checked for colour-blind separation and contrast against the
  card in light and dark; state colours (ok / warn / bad / unknown) stay reserved for state. Every chart with more
  than one series has a legend, so no value is told by colour alone.
- Chart engine choice: own SVG instead of a chart library (for example ECharts, about 1 MB): small, follows the
  theme and accent, no third-party licence in the repository. A world map is not part of it.
- Panel `sysinfo`: load 5 / 15, processes, swap, page cache, CPU model and the hypervisor flag from `/proc`;
  operating system, kernel, architecture, images and stopped / paused containers from Docker's `/info`.
- Agent: server samples get `rx`, `tx` (bytes per second since the previous sample, all interfaces but loopback,
  `docker*`, `br-*` and `veth*`) and `net` (measured); hourly points average them. New `GET /v1/traffic` sums the
  visit statistics of every website (24 hours by hour, today, yesterday, every website's today).
- Panel routes: `GET /` (the page; `?part=live` = only the live part, `?range=1|7|31`), `GET /dash/disk` (the disk
  donut). Both are admin pages like the dashboard (EXT-01: deny by default for other users).

## Wave 2: visitors by country (GEO-1 = A, 2026-12-04 00:48 WIB)
- Source: DB-IP "IP to Country Lite" (CC BY 4.0), the monthly MMDB file
  `https://download.db-ip.com/free/dbip-country-lite-YYYY-MM.mmdb.gz` (about 8 MB unpacked). Rejected: MaxMind
  GeoLite2 (B: needs an account and a licence key per installation), no countries (C).
- Agent (`agent/internal/sites/geo.go`): the file lives at `<data>/geo/country.mmdb`. The watch loop checks at start
  and once an hour whether the file of this month is in use; when not, it downloads this month's file (or last
  month's early in a month), at most one try every 6 hours, in the background. A download is limited to 128 MB, written
  to `country.mmdb.new` (0600), opened and accepted only when its type is a country database, then the old file is
  moved to `country.mmdb.prev` (never deleted) and the new one renamed into place. `state.json` keeps the last try
  and error. The reader reopens when the file changes. Library `github.com/oschwald/maxminddb-golang/v2` (ISC).
- Counting: each new visitor of the day (the same rule as "visitors") adds one to its country in the day's
  statistics (`c`, ISO code; `-` unknown). Bots, private, loopback and link-local addresses are not looked up. No
  address leaves the server. `GET /v1/sites/<id>/metrics` and `GET /v1/traffic` return `countries` (top list) and
  `geo` (`on`, `month`).
- Panel (`panel/internal/web/geo.go`): a donut of the five largest countries, "Other countries" and "Unknown" (grey),
  with flag emoji and country names in the page language (`golang.org/x/text/language/display`). No database =
  a plain note, never an empty green chart. The attribution "IP data by DB-IP.com (CC BY 4.0)" is shown under every
  country chart, as the licence asks.

## DASH-03: chart text size (v1.70.1, 2026-12-06)
A line chart is drawn in its own units (640 wide) and scaled to its card, so on a 1500 px card its 11-unit numbers
showed at about 25 px, and the y numbers (right-aligned in a 46-unit margin) were cut off when long ("488.3 KB/s").
Now: `app.js` sets `--k` (chart units per screen pixel) on every `svg.ch-line` on load, after a live refresh and on
resize, and the CSS draws axis text at `calc(11px * var(--k))`, so it shows at 11 px everywhere. The y numbers sit
inside the plot, above their grid line at the left edge, drawn after the lines with a halo in the card colour; every
second one is hidden on a phone, like the time labels. The scale top is four round steps (1, 1.5, 2, 2.5, 3, 4, 5, 6,
8 × 10^k; for bytes × 1024^k, `Line.Binary`), and the panel's axis numbers are short (`axisBytes`, `axisCount`).

## Tests
- `panel/internal/chart/chart_test.go`: gauge clamp and grey unknown, donut shares, gaps and escaping, line gaps,
  hover text, auto scale, sparkline, hour strip.
- `panel/internal/sysinfo/sysinfo_test.go` `TestHostDetails`: files in the format of a KVM guest's `/proc`.
- `agent/internal/sites/watchdog_test.go` `TestUsage`: network rate from `/proc/net/dev` (only the server's own
  interfaces). `stats_test.go` `TestMetrics`: `Traffic()`. `api_test.go`: `/v1/traffic`.
- `panel/internal/web/dash_test.go`: the dashboard with every part, stale and degraded states, the live part, the
  31-day range, the disk part (and without sign-in), the failed sign-ins, the website charts.
