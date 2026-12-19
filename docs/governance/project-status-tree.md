# Project status tree — Nostek Panel

Updated 2026-12-06 (WIB).

```text
Nostek Panel
├── Governance
│   ├── GOV-00 repo polish, licence, brand kit ............ ✓ (BRAND-1 approved: teal)
│   └── GUIDE-01 change default user guide ................ ✓
├── Host (our VPS, details in project files only)
│   ├── HOST-01 own user + SSH port ........................ ✓ 2026-11-11 12:34 WIB
│   └── HOST-02 baseline + Docker + backup ................ ✓ done 2026-11-11
├── Panel
│   ├── PANEL-01 edge proxy + panel + 2FA ................. ✓ done 2026-11-11
│   ├── SITE-01 one-click WordPress (Apache/Nginx) ........ ✓ v1.2.0 2026-11-11
│   ├── UI-02 live progress, profile, colours ............. ✓ v1.3.0 2026-11-12
│   ├── STACK-01 per-site stack + container view ......... ✓ v1.4.0 2026-11-12
│   ├── SITE-02 file manager + DB admin ................... ✓ v1.5.0 2026-11-12
│   ├── WP-01 WordPress Tools (like WP Toolkit) ........... ✓ v1.6.0 2026-11-12
│   ├── BAK-01 backup / restore ........................... ✓ v1.7.0 2026-11-12
│   ├── APP-01 one-click apps: PHP + static ✓ v1.8.0 2026-11-12; Laravel ✓ v1.9.0/v1.9.1 2026-11-12; APP-02a Node.js ✓ v1.10.0 2026-11-12; APP-02b Go/Python/env ✱ now
│   ├── IMG-01 update image button ● LIVE v1.16.0 2026-11-14 22:29 WIB (PR #23)
│   ├── APP-03 ready-app catalogue: wave 1 Uptime Kuma + n8n ● LIVE v1.17.0 2026-11-16 01:38 WIB; wave 2 Ghost + own MySQL 8 ● LIVE v1.48.0 2026-11-27 13:34 WIB; wave 3 setup lock ● LIVE v1.49.0 2026-11-27 15:34 WIB
│   ├── RES-01 resource limits per website (RAM, PHP INI) ● LIVE v1.18.0 2026-11-16
│   ├── DISK-01 disk usage + disk analyzer ● LIVE v1.19.0 2026-11-16
│   ├── NATIVE-01 optional native site engine ● LIVE v1.20.0 2026-11-16
│   ├── MIG-01 WordPress migration (plugin + cPanel backup) ● LIVE v1.21.0 2026-11-19
│   ├── DOM-01 domains, redirects, DNS check ● LIVE v1.22.0 2026-11-20
│   ├── SEC-01 IP blocker, folder password, hotlink ● LIVE v1.23.0 2026-11-20 (wave 1); error pages, MIME ● LIVE v1.24.0 2026-11-21 (wave 2); malware scan, login attempts ● LIVE v1.25.0 2026-11-21 (wave 3a); WAF ● LIVE v1.26.0 2026-11-21 (wave 3b)
│   ├── EDITOR-1 code editor in the File Manager (CodeMirror 6) ● LIVE v1.24.0 2026-11-21
│   ├── SFTP-01 SFTP per website ● LIVE v1.27.0 2026-11-22 (port 2222)
│   ├── PHP-01 change PHP version, optimize website ● LIVE v1.28.0 2026-11-22
│   ├── OPS-01 logs, usage, cron, alerts, visitor stats .. ✓ wave 1 LIVE v1.29.0 2026-11-23 (statistics + cron); wave 2 LIVE v1.30.0 2026-11-26 (watchdog, alerts, login history, usage)
│   └── SITE-03 static releases, headers, visitor address from a proxy ● LIVE v1.31.0 2026-11-26 (+ result toasts)
└── Distribution
    ├── INST-01 public installer (+ preflight, RAYX-1) .... ● LIVE v1.32.0 2026-11-27 13:34 WIB
    └── after INST-01 (RAYX-1 = A, 2026-11-18)
        ├── API-01 open API with API keys ................ ● LIVE v1.33.0 2026-11-27 13:34 WIB
        ├── BAK-02 panel backup + restore to new VPS ..... ● LIVE v1.34.0 2026-11-27 13:34 WIB
        ├── CERT-01 wildcard + own certificate ........... ● LIVE v1.35.0 2026-11-27 13:34 WIB
        ├── DB-02 remote DB access per IP, table repair .. ● LIVE v1.36.0 2026-11-27 13:34 WIB
        └── AUTH-02 passkey login ........................ ● LIVE v1.37.0 2026-11-27 13:34 WIB
```

Parked after AUTH-02 (RAYX-2, 2026-11-26):

```text
after AUTH-02
├── UPD-01 ● LIVE v1.38.0 2026-11-27 13:34 WIB
├── SRV-01 ● LIVE v1.39.0 2026-11-27 13:34 WIB
├── SEC-02 ● LIVE v1.40.0 2026-11-27 13:34 WIB
├── BAK-03 ● LIVE v1.41.0 2026-11-27 13:34 WIB
├── OPS-02 ● LIVE v1.42.0 2026-11-27 13:34 WIB
├── REDIS-01 ● LIVE v1.43.0 2026-11-27 13:34 WIB
├── CERT-02 ● LIVE v1.44.0 2026-11-27 13:34 WIB
├── PHP-02 ● LIVE v1.45.0 2026-11-27 13:34 WIB
├── TERM-01 ● LIVE v1.46.0 2026-11-27 13:34 WIB
├── INST-02 ● LIVE v1.47.0 2026-11-27 13:34 WIB
├── HELP-01 changelog + guides in the panel ● LIVE v1.50.0 2026-11-27 16:49 WIB
├── WP-02 WordPress safe update + staging copy ● LIVE v1.51.0 + v1.52.0 2026-11-28 02:07 WIB
├── EXT-01 extension points (panel as a library, deny by default for other users) ● LIVE v1.53.0 2026-11-28 19:05 WIB
├── GRP-01 website groups (shared CPU, memory and process limits in one systemd slice) ● LIVE v1.54.0 2026-12-02 00:06 WIB
├── QUOTA-01 ext4 project quota on the root filesystem (host step, one reboot) ● LIVE 2026-12-02 20:22 WIB
├── HELP-02 guide with codes, id + en, search, error links (wave 1) ● LIVE v1.55.0 2026-12-02 00:06 WIB
├── GRP-02 disk limit per website group (ext4 project quota) ● LIVE v1.56.0 (with v1.62.0 2026-12-04 01:49 WIB)
├── ACT-01 act as another user (extension point, audited, one hour) ● LIVE v1.57.0 (with v1.62.0 2026-12-04 01:49 WIB)
├── GRP-03 CPU time per website group (extension point) ● LIVE v1.58.0 (with v1.62.0 2026-12-04 01:49 WIB)
├── DLG-01 own confirmation window instead of the browser box ● LIVE v1.60.0 (with v1.62.0 2026-12-04 01:49 WIB)
├── EXT-02 trash for programs built on the panel (extension point) ● LIVE v1.61.0 (with v1.62.0 2026-12-04 01:49 WIB)
├── DLG-02 fix: confirmation window centred from the first click (Firefox) ● LIVE v1.61.1 (with v1.62.0 2026-12-04 01:49 WIB)
├── PIMG-01 run a panel image built elsewhere (install option) ● LIVE v1.62.0 (with v1.62.0 2026-12-04 01:49 WIB)
├── PAGE-01 search and pages for long lists ● LIVE v1.63.0 (with v1.66.0 2026-12-04 17:04 WIB)
├── DASH-02 dashboard with modern charts (gauges, donuts, lines, fetch card, visitors by country, live) ● LIVE v1.64.0 (with v1.66.0 2026-12-04 17:04 WIB)
├── EXT-03 server machine id for programs built on the panel (extension point) ● LIVE v1.65.0 (with v1.66.0 2026-12-04 17:04 WIB)
├── REN-01 repository renamed to Nostek-Panel (update checks, scripts, links, Go modules) ● LIVE v1.66.0 (with v1.66.0 2026-12-04 17:04 WIB)
├── UPD-02 "update in progress" page instead of a certificate error; updates keep the edge up ● LIVE v1.67.0 (with v1.67.0 2026-12-04 18:40 WIB)
├── SHOW-PW-1 eye button on password and secret fields ● LIVE v1.67.0 (with v1.67.0 2026-12-04 18:40 WIB)
├── HELP-03 guide export (nostek-help/1) with a "Guide only" API key ● LIVE v1.68.0 (with v1.68.1 2026-12-04 23:20 WIB)
├── FORM-ROW-1 buttons line up with their field, wide key fields ● LIVE v1.68.1 (with v1.68.1 2026-12-04 23:20 WIB)
├── UPD-03 update waits until the panel image built elsewhere exists for the release ● LIVE v1.68.2 (with v1.68.2 2026-12-05 01:25 WIB)
├── GRP-04 disk speed and file count per website group (extension point) ● LIVE v1.69.0 (with v1.70.0 2026-12-06)
├── GRP-05 limit hits per website group (extension point) ● LIVE v1.70.0 (2026-12-06)
├── DASH-03 chart numbers at one size, none cut off ✓ BUILT v1.70.1 2026-12-06
├── UPD-04 a release whose panel image is not ready yet waits calmly as "being prepared" ● LIVE v1.70.2 (with v1.71.0 2026-12-06 22:21 WIB)
├── EXT-05 users looked after by other users (extension point) ● LIVE v1.71.0 (2026-12-06 22:21 WIB)
├── BAK-04 restore a server backup from the panel (upload or fetch from S3/SFTP, check, plain summary, restore) next to the terminal --restore ● LIVE v1.72.0 (2026-12-07 21:15 WIB)
├── EXT-06 program files in server backups (extension point) ● LIVE v1.73.0 (with v1.74.0 2026-12-12 01:02 WIB)
├── UI-03 buttons, text sizes and boxes tidied ● LIVE v1.73.1 (with v1.74.0 2026-12-12 01:02 WIB)
├── UPD-05 older release "included in" a ready newer one, not "being prepared" ● LIVE v1.73.2 (with v1.74.0 2026-12-12 01:02 WIB)
├── LIVE-01 website page no longer shown twice inside itself ● LIVE v1.73.3 (with v1.74.0 2026-12-12 01:02 WIB)
├── EXT-07 websites filled from an uploaded archive (cPanel backup, zip, tar) for programs built on the panel (extension point) ● LIVE v1.74.0 (2026-12-12 01:02 WIB)
├── CRON-02 cron jobs scheduled with plain choices (minutes, hours, daily, weekly, monthly, custom) and a plain-language preview in WIB ● LIVE v1.76.0 (with v1.77.0 2026-12-18 15:09 WIB)
├── EXT-08 DirectAdmin backups (.tar.gz, .tar.zst) in Migrate and in the archive import for programs built on the panel ● LIVE v1.77.0 (2026-12-18 15:09 WIB)
├── ENV-02 change an environment value in place (Change value button) and a tidy list on phones ● LIVE v1.78.0 (2026-12-18 18:33 WIB)
└── TBL-BTN-1 buttons in table rows small and on one line (Make live, Restore, Delete) ● LIVE v1.78.1 (2026-12-19 16:07 WIB)
```
