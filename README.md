# EdgeTAK

A lightweight TAK server in a single Go binary. No Java, no PostgreSQL, no
Python runtime. Copy one file to a Raspberry Pi, a Linux server or a Windows PC,
run it, and ATAK, WinTAK, TAKX and iTAK can connect.

| | Official TAK Server | OpenTAKServer / FreeTAKServer | **EdgeTAK** |
|---|---|---|---|
| Runtime | Java 17 + PostgreSQL | Python + deps (+ RabbitMQ for OTS) | single static binary |
| Idle memory | ~4 GB recommended | hundreds of MB | a few MB |
| First run | install guide + cert scripts | install script | one installer command (creates CA, certs, admin) |

**Contents:** [At a glance](#at-a-glance) ·
[Install](#install) ·
[Connect devices](#connect-devices) ·
[First steps](#first-steps-in-the-admin-console) ·
Guide: [People](#people) · [Data and maps](#data-and-maps) · [Messages](#messages) · [Alerts](#alerts) · [Server](#server) ·
[Upgrading and compatibility](#upgrading-and-compatibility) ·
[Reference](#reference) ·
[Development](#development) ·
[License](#license)

## At a glance

**Connecting**
- CoT streaming over mutual TLS (`8089`) and plain TCP (`8087`), XML and TAK
  protobuf on the same server, group-scoped routing, the latest position of
  everyone a new client can see.
- Certificate enrollment on `8446` with the official `/Marti/api/tls` flow;
  **quick connect** with only an address, username and password when
  EdgeTAK serves a Let's Encrypt certificate.
- Verified with ATAK, WinTAK 5.6, TAKX-MIL 5.8 and iTAK 2.12, including Data
  Sync and channels between them.

**People and access**
- Users and groups with in/out directions and ATAK Channels; device
  profiles per group; self-registration with invite links or approval;
  **events** whose accounts expire on their own; disabling users.
- LDAP / Active Directory sign-in, two-factor login, login protection
  against password guessing, and an audit log of every admin change.

**Data and maps**
- Data packages, Data Sync missions, a live map beside every console page
  with ATAK-style base maps, weather radar and terrain, drawings that appear
  on devices, KML/KMZ/GeoJSON overlays sent to groups, map sources and
  offline MBTiles maps for ATAK, position history with replay and export.
- An ATAK update server for plugins and apps, with plugins from tak.gov.
- Video: MediaMTX built in, feeds for ATAK's Video Player, recording.

**Messages and alerts**
- Send chat and data packages to devices, now or on a schedule; the server
  as a direct-message contact; a searchable chat log; CoT history search
  with CSV, KML and ATAK data package export, and replay on the map; an XMPP chat server (Prosody)
  for the TAK Chat plugin; a Mumble voice server with a channel for each
  group; push-to-talk voice for the MeshRelay phone app, linked to TAK
  (MeshRelay Server, run by EdgeTAK).
- Emergency, lost contact and geofence alerts in the console, and webhooks
  to Discord, Slack, Microsoft Teams, ntfy or any URL.

**Running it**
- Federation with TAK Servers, OpenTAKServer and other EdgeTAKs.
- **Extensions:** server plugins in any language that receive and send CoT,
  read server data and add a page to the console.
- A **mesh bridge** between ATAK's multicast network (Wi-Fi or MANET
  radios) and EdgeTAK's groups.
- A **Meshtastic gateway**: a Meshtastic LoRa radio, on the network or USB,
  brings ATAK plugin users and other radios on its mesh onto the map, and
  carries chat, emergencies and positions back out.
- Health graphs, Prometheus metrics, certificate status, data retention,
  backup and restore, updates from the console, and a load-testing
  simulator.
- The admin console installs as an app on phones and desktops; its libraries
  are built in, so it works offline (only online base maps and weather need
  the internet).
- The console, account and sign-in pages and Help in English, Spanish,
  French, German and Italian.

## Install

Pick the setup that fits:

| | **A. Local network** | **B. Internet server with Let's Encrypt** |
|---|---|---|
| Typical host | Raspberry Pi, laptop, home or field server | Cloud VM (DigitalOcean, AWS, ...) |
| Clients connect with | a connection package (zip) from the admin console | just address, username and password |
| Needs | nothing extra | a domain name pointing at the server, and port 80 open |

Prefer containers? See [Option C: Docker](#option-c-docker).

### One-line install (Raspberry Pi OS and other systemd Linux)

On the device itself, run:

```sh
# A. Local network
curl -fsSL https://github.com/brandongotak/EdgeTAK/releases/latest/download/install.sh | sudo sh -s -- --public-host <device-ip>

# B. Internet server with Let's Encrypt (do the DNS and firewall steps below first)
curl -fsSL https://github.com/brandongotak/EdgeTAK/releases/latest/download/install.sh | sudo sh -s -- \
    --public-host tak.example.com --letsencrypt --no-plaintext
```

The script downloads the latest release's installer, verifies its SHA-256
checksum, and runs it. Run the same command again to upgrade. To install a
specific release, use `EDGETAK_VERSION=v0.2.0` (write it after `sudo`, as
`sudo EDGETAK_VERSION=v0.2.0 sh -s -- ...`). A copy of the installer stays
in `/usr/local/lib/edgetak/` for `--uninstall`.

The installer supports 64-bit and 32-bit Raspberry Pi OS (every Pi, including
Zero) and x86-64 Linux, and sets up a systemd service that starts at boot.
It is tested on Debian, Ubuntu, Raspberry Pi OS and Rocky Linux 9 (so RHEL 9
and AlmaLinux 9 as well); on RHEL-family systems it opens the ports in
firewalld. At the end it runs a setup check, which you can rerun any time:

```sh
sudo edgetak -data /var/lib/edgetak -check
```

It checks that EdgeTAK answers, that its ports listen and are open in ufw or
firewalld, that the public host resolves to this server, the certificate,
the clock and the disk space, and says what to fix. In Docker, run
`docker exec edgetak edgetak -check`.
Standalone binaries for Linux, Windows and macOS are attached to each
[release](https://github.com/brandongotak/EdgeTAK/releases).

**Offline or air-gapped devices:** download `edgetak-installer.sh` from a
release, or build it yourself (needs Go and `sh`; on Windows, use Git Bash)
with `sh packaging/rpi/build-installer.sh`. Then copy it over and run it as
shown below; it needs no internet access.

### Option A: local network (Raspberry Pi, Linux or Windows)

**Raspberry Pi or any systemd Linux:** use the [one-line install](#one-line-install-raspberry-pi-os-and-other-systemd-linux).
Without internet on the device, copy the installer over instead:

```sh
scp edgetak-installer.sh pi@<device-ip>:
ssh pi@<device-ip> sudo sh edgetak-installer.sh --public-host <device-ip>
```

- `--public-host` is the address phones use to reach the server. Leave it out
  to detect it automatically. A DHCP reservation in your router keeps the
  address stable.
- The installer creates an `edgetak` system user and `/var/lib/edgetak`, sets
  up a sandboxed service, opens the ports in ufw or firewalld, and prints the
  **admin login** at the end.
- From Windows PowerShell, give `scp` the full file name; Windows does not
  expand `*`.

Then open `https://<device-ip>:8443/admin/` and accept the browser's
certificate warning. The server uses its own CA, which browsers do not know.
Continue with [First steps](#first-steps-in-the-admin-console).

**Windows, or a quick test anywhere** (no service, runs in the foreground):
download the binary for your system from a
[release](https://github.com/brandongotak/EdgeTAK/releases), or build it
(`go build -o edgetak ./cmd/edgetak`), then:

```sh
./edgetak -data ./data        # edgetak.exe on Windows
```

The admin password is printed in the log and saved to
`data/initial-admin-password.txt`. On the same machine, the console is also at
`http://localhost:8080/admin/`. To keep it running on Windows, wrap it in a
service manager such as [NSSM](https://nssm.cc); EdgeTAK does not install a
Windows service itself.

### Option B: internet server with Let's Encrypt

Use this when clients connect over the internet. They add the server with only
its address, username and password, with no files to transfer.

**1. Before installing**

- **DNS:** create an `A` record such as `tak.example.com` pointing at the
  server's public IP, and wait until it resolves.
- **Firewall:** allow inbound **80** (Let's Encrypt), **8089** (CoT), **8443**
  (API and admin) and **8446** (enrollment), plus 22 for SSH. On cloud VMs,
  this usually means the provider's firewall as well as the VM's own.

**2. Install** on the server:

```sh
curl -fsSL https://github.com/brandongotak/EdgeTAK/releases/latest/download/install.sh | sudo sh -s -- \
    --public-host tak.example.com --letsencrypt --no-plaintext
```

- `--letsencrypt` serves a Let's Encrypt certificate on 8446. EdgeTAK
  requests and renews it itself, without certbot, cron or restarts. Port 80
  must stay reachable for renewal. An email address is optional
  (`--letsencrypt you@example.com`), since Let's Encrypt no longer sends
  expiry emails.
- `--no-plaintext` turns off the anonymous ports 8087 and 8080, which should
  not be open on the internet.
- Watch for `Let's Encrypt certificate ready` with `journalctl -u edgetak -f`.
  Until then, 8446 serves the EdgeTAK certificate, so quick connect starts
  working once the certificate is issued.
- Installed without it? Turn it on later under **Settings → Let's Encrypt**
  in the console: enter the domain, and EdgeTAK restarts with it. Running the
  install command again with `--letsencrypt` does the same.

**3. Log in**

Open **`https://tak.example.com:8446/admin/`**. It has a trusted certificate,
so there is no browser warning. Continue with [First steps](#first-steps-in-the-admin-console).

How it works (the same design as installTAK): only 8446 has the public
certificate. Enrollment hands each client the EdgeTAK CA, which it then uses
to trust 8089 and 8443. Connection packages work on this server too.

To use certificates you already have, for example from certbot, set
`"public_cert": {"mode": "files", "cert_file": "...", "key_file": "..."}` in
`/var/lib/edgetak/edgetak.json` and restart. The `edgetak` user must be able
to read both files, and EdgeTAK reloads them when they change.

### Option C: Docker

Each release publishes an image for amd64, arm64 and 32-bit ARM (armv7):
`ghcr.io/brandongotak/edgetak`. It is small (distroless, no shell), runs as
a non-root user, and includes MediaMTX for video. Download
[`docker-compose.yml`](docker-compose.yml), set `EDGETAK_PUBLIC_HOST`, and:

```sh
docker compose up -d
docker compose logs edgetak     # the first admin password
```

The compose file's settings apply on every start:

| Variable | Effect |
|---|---|
| `EDGETAK_PUBLIC_HOST` | the address devices use (an IP or a domain); **set this**, since the container cannot see the host's address |
| `EDGETAK_LETSENCRYPT` | `1` (or an email address) for Let's Encrypt on 8446; needs a domain and port 80 |
| `EDGETAK_NO_PLAINTEXT` | `1` turns off ports 8087 and 8080 |
| `EDGETAK_VIDEO` | video is on (the compose file maps 8554, 1935 and 8890/udp); `0` turns it off |
| `EDGETAK_SERVER_NAME`, `EDGETAK_LOG_LEVEL` | the server name; `debug` logging |

Everything else lives in the `edgetak-data` volume (`/data`): users, the CA,
packages, missions and `edgetak.json`. **Update** with
`docker compose pull && docker compose up -d`; the console's update card
does not apply in a container. MediaMTX updates from the Video tab do work,
and are kept in the volume. **Forgotten password** (or a lost two-factor
phone): `docker compose stop`, then
`docker compose run --rm edgetak -reset-password admin` (or `-reset-2fa admin`),
then `docker compose start`. A bind mount instead of the volume must be
writable by user 65532.

Through Docker's port mapping, the admin console's plain-HTTP port (8080) is
not considered local, so use `https://<host>:8443/admin/` (or 8446 with Let's
Encrypt). On Docker Desktop (Windows, macOS) every connection appears to come
from one address, so add it under [login protection](#login-protection)'s
**Never block**. Raspberry Pis with a 32-bit ARMv6 CPU (Pi Zero, Pi 1) are
not covered by the image; use the installer.

## Connect devices

On a local server, connection packages, QR codes and sign-up links point at
the address you opened the console with (as on OpenTAKServer), so a
Raspberry Pi whose IP address changes needs no setting: open the console at
its new address. With Let's Encrypt they use the server's domain.

There are two ways to connect, depending on the server:

- **Quick connect** (servers with Let's Encrypt): add a server in the client
  with the server's address, turn on **Use authentication** and **Enroll for
  client certificate**, then enter a username and password. This works in
  ATAK, WinTAK, TAKX and iTAK.
- **QR code** (ATAK, any server): on the **Connect** page, or with **QR**
  next to a user on the **Users** page, pick a user and scan the code with
  the phone's camera. You don't need their password: the code holds a
  one-time code that only sets up a device, works for 1 hour to 30 days,
  and with **One device only** stops 10 minutes after its first use. Codes
  are listed under the QR code, where you can revoke them, and are recorded
  in the audit log.
  - With Let's Encrypt, it's an ATAK quick-connect code: ATAK enrolls with
    the one-time code and connects.
  - Without it (a local server), ATAK can't trust the server's certificate
    yet, so the QR code makes ATAK download a connection package from the
    plain HTTP port (8080). The package holds the EdgeTAK CA and a client
    certificate issued for the user at download, and ATAK connects with it
    without enrolling. The certificate is listed on the **Certificates**
    tab, where it can be revoked. The package crosses the network
    unencrypted, so use these codes on networks you trust; with plain HTTP
    turned off, the QR code only works on phones that already imported a
    connection package from the server.
  - **iTAK:** choose **iTAK** under **App**. With Let's Encrypt, the QR code
    is iTAK's registration code (Settings → Network → Servers → + → Scan QR),
    holding the server and the one-time code, so iTAK enrolls by itself. On
    a local server it is a link the iPhone's camera opens to download the
    iTAK package (a certificate for the user), which you add in iTAK with
    **Upload Server Package**.
  - **Print a QR sheet…** (on the Connect page or above the Users list)
    makes a code for each chosen user, or a whole group, and opens a
    printable page of labelled QR cards to hand out.
  - The code list updates live and shows what each code set up: the
    certificate it issued and the device using it (callsign, online or not,
    or **never connected**: if a phone that was already connected to the
    server as someone else scanned it, restart ATAK). **Disconnect** revokes
    those certificates, cutting the devices off.
  - **New phone: replace their devices** makes a code for a lost or
    replaced phone: when it is scanned, the user's other devices are
    disconnected and their certificates revoked (after a confirmation when
    you make it; nothing changes until it is scanned). Users can do the same
    from their account page. Not for an event's shared account.
- **Connection package** (any server): on the **Connect** page (Server
  section), download a package and import it on the device. With a user
  picked, it includes a client certificate for them (ATAK, WinTAK, TAKX and
  iTAK alike), so the app connects without asking for a password, over any
  of the server's addresses: treat it like a password, make a new one per
  device, and revoke one on the **Certificates** tab. Without a user, the
  ATAK/WinTAK/TAKX package enrolls instead: the app asks for a username and
  password. Users' own packages (account page, after signing up) include
  their certificate too.

| Client | Quick connect | Package to import |
|---|---|---|
| ATAK (Android) | Settings → Network → servers → add | SSL package (import from the file manager or *Import → Local SD*) |
| WinTAK | Settings → network / server connections → add, with certificate enrollment | SSL package (import data package) |
| TAKX | add a TAK server with username and password | SSL package |
| iTAK | add a server with address, username and password | iTAK package (Settings → Network → upload server package) |

Users can also get their own packages and an ATAK QR code (for one device,
working for an hour) from their **account page** (see [Sign-in and the account page](#sign-in-and-the-account-page)).

**Channels:** devices enrolled on this server get ATAK's **Channels** button
automatically. ATAK devices enrolled before channels were added need **Settings →
Network Preferences → Network Connection Preferences → Apply TAK Server
profile updates** turned on, followed by a reconnect. Alternatively, import a
fresh SSL package.

**Plain TCP** (`8087`, local networks only): add the server as TCP with no
authentication. These clients are anonymous and only see `__ANON__`. Turn
the port off or on under **Settings → Plain TCP**, without a restart: off
closes it and disconnects those devices, and the choice is kept. A server
installed with `--no-plaintext` starts with it off; turning it on there opens
8087, which then also has to be opened in the firewall (for example `sudo ufw
allow 8087/tcp`), since that install left it closed.

## First steps in the admin console

The console's pages are grouped into sections in the top bar, with the
current section's pages in the row below (on phones, the account buttons fold
into the ☰ menu):

| Section | Pages |
|---|---|
| Dashboard | Dashboard, Health, MEDEVAC |
| People | Users, Groups, Events, Sign-ups, Certificates |
| Data | Data Packages, Missions, Reports, Maps, Elevation, Share map, Overlays, Plugins, Video, TerraTAK |
| Messages | Send, Chat log, CoT history, XMPP chat, Mumble voice, MeshRelay |
| Server | Connect, Federation, Settings, Webhooks, Audit log, Simulator |
| Help | A guide to every page, with search; opening it from a page shows that page's topic |

1. **Change the admin password**: on the **Users** page, click **Password**
   on `admin`. EdgeTAK then deletes the file holding the first-run password.
2. **Create groups** on the **Groups** page, for example `Cyan` and
   `Command`. Users without a group are in `__ANON__`, together with
   anonymous plaintext clients.
3. **Create users** on the **Users** page and pick their groups. Use the
   **Groups** button on a user to set directions:
   - **in + out**: the usual case.
   - **in**: receive only.
   - **out**: send only.

   Give each person or device its own user, so you can revoke one without
   affecting the rest. You can also let people create their own accounts;
   see [Self-registration](#self-registration).
4. Check that **Public host** on the **Dashboard** shows the address clients
   will use, then [connect a device](#connect-devices).

# Guide

## People

### Users and groups

Groups and channels work as on the official server. Memberships have a
direction: **in** (receive), **out** (send) or both. Changes apply to
connected devices immediately, and users can switch their groups on and off
from the client (ATAK, WinTAK and TAKX Channels).

**Disable a user** (Users page) instead of deleting them: they can't sign
in, their certificates stop working and their devices are disconnected at
once, while their account, groups and certificates are kept. **Enable**
brings everything back. You can't disable yourself.

**Last seen** (Users page): each user shows their last device connection or
enrollment and their last sign-in to the console or account page, with how
long ago and the address it came from.

**Device profiles** (Groups page): settings and files sent to TAK devices,
as on the official server.
- **Who gets one:** the members of its groups, the users it names (on any
  of their devices), and the devices it names by UID (whoever signs in on
  them). With none of these, every user gets it.
- **Contents:** ATAK settings (entered as key, type and value), `.pref`
  files, plugin APKs, map source XML, overlays, up to 512 MB per file.
- **When:** devices get them when they enroll, and each time they connect if
  a profile changed since their last sync. **Send now** reaches devices that
  are already connected.
- **Download** shows the exact package devices receive.
- **Preview a device:** choose a user, optionally one of their devices, and
  enrollment or first connection, to see every file the device gets from
  every source (Data Sync channels, plugin update server, elevation, map
  sources, profiles) with each `.pref` file's settings, and download that
  package.
- **Export / Import:** a profile and its files as a zip, to copy to another
  EdgeTAK. Imports start turned off; groups and users the server doesn't
  have are left out, and one aimed only at missing people is refused.

### Sign-in and the account page

One sign-in page at `https://<host>:8446/` serves everyone: administrators go
on to the admin console, users to their **account page**, where they get
their connection packages and an ATAK QR code, see their connected
devices and certificates (with expiry), revoke the certificate of a lost
device, and change their password. Share the link from the **Connect** page.

**Two-factor login** (optional, for every user):
- **Turning it on:** on the account page (or, for administrators, the
  **Users** page), click **Turn on two-factor login**. Scan the QR code with
  an authenticator app (Google or Microsoft Authenticator, Authy,
  1Password, ...) and save the 10 single-use recovery codes.
- **Effect:** signing in then asks for a code. TAK apps keep signing in with
  the password, since they can't ask for a code; for administrators, that
  password alone no longer opens the admin API.
- **Lost phone:** use a recovery code, ask an admin to click **Reset 2FA** on
  the Users page, or stop EdgeTAK and run
  `sudo -u edgetak /usr/local/bin/edgetak -data /var/lib/edgetak -reset-2fa USER`.

### Self-registration

The **Sign-ups** page lets people make their own accounts on the sign-up
page, `https://<public host>:8446/register`:

- **Invite links**: pick the groups, how many people may use the link
  (`0` = unlimited) and how long it lasts. Share the link or its QR code.
  Anyone with it gets an account right away, in those groups.
- **Sign-up without an invite**:
  - **Off** (the default): invite links only.
  - **Approval**: people request an account, and it appears under **Pending
    requests** for you to approve or reject.
  - **Open**: anyone who can reach the server gets an account.

  Approval and Open accounts go into the **groups for new accounts**.

After signing up, the page shows the server address, an ATAK QR code (for one
device, working for 24 hours), and connection packages for ATAK, WinTAK, TAKX
and iTAK. Sign-up only works over HTTPS, and attempts are rate-limited per
address. Use **Open** only on servers you are happy for anyone to join.

### Events

An **event** (People → Events) is a temporary operation with its own group
and Data Sync mission. People join by scanning one QR code (printable as a
join sheet): either each person signs up for their own account, or everyone
connects with one shared account (on servers without Let's Encrypt, the
shared QR code downloads a connection package, as above, until the event
ends). When the event ends, at the time you set,
every event account is erased (certificates revoked, devices disconnected)
and its group removed; the mission is kept for review. Extend or end it early
from the console.

### Directory sign-in (LDAP / Active Directory)

On the **Users** page, **Directory sign-in** lets people sign in with their
directory account: the console, the account page, and TAK app enrollment
all accept their directory username and password.

- **Settings:** the server (`ldaps://dc1.example.com:636`, or `ldap://` with
  StartTLS), the directory's CA certificate if it isn't from a public CA, a
  search account (bind DN and password; leave empty for anonymous search),
  where users are (base DN) and, if needed, a user filter (by default
  `uid`, `sAMAccountName` or `userPrincipalName` matches what was typed).
- **Groups:** a user's `memberOf` groups (Active Directory, OpenLDAP with
  memberOf), or the groups under **Groups are under** that list them as a
  member. Their names become EdgeTAK groups; **Use only these directory
  groups** keeps out the rest (Domain Users and the like). **Admins are
  members of** makes directory admins EdgeTAK admins; **Only members of
  this group may sign in** limits who can sign in.
- **Test these settings** checks the connection, the search account and a
  user's sign-in before saving, and shows the groups found.
- A directory user gets an EdgeTAK record on first sign-in (marked
  *directory* on the Users page), holding their certificates; groups are
  refreshed at each sign-in and every 30 minutes (needs the search
  account), so devices that only use their certificate follow directory
  changes. Users no longer found are marked *not in directory*; their
  certificates keep working until revoked.
- Directory users change their password in the directory. Local accounts,
  the admin included, keep working alongside, also when the directory is
  unreachable; a local account wins over a directory user with the same
  name.

### Certificates

The **Certificates** page lists every device certificate and can revoke
one. **Certificate status** shows when the CA, the server certificate, the
public certificate and every device certificate expire, with how each one
renews. Device certificates are flagged a set number of days before they
expire (30 by default), marked when a newer enrollment replaced them, and
show which device is connected with each one. Warnings appear on the
Dashboard, the Health page and in the system log. How long new device
certificates last is set on the same page.

## Data and maps

### Data packages and missions

- **Data packages** (Data → Data Packages): upload, search, download and
  delete, limited to the uploader's groups. **Show on map** draws a
  package's CoT markers, routes, polygons, rectangles and circles, and any
  KML, KMZ or GeoJSON in it, as its own layer.
- **Data Sync (missions)** (Data → Missions): subscriptions and roles, map
  items and files, the change feed, logs, invitations and export, with
  changes pushed live to subscribers. **Show on map** draws a mission's map
  items and the files in it the map can read as one layer. **Mission
  templates:** save a mission as a template (settings, groups, roles, files
  and map items) and make new missions from it; each gets its own copies of
  the map items (new UIDs, with routes still linked to their points), and
  devices in its groups can be invited straight away.
- **ATAK Reports plugin:** reports uploaded from the plugin are kept on the
  server (TAK Server's CITRAP API), and the plugin can search, download,
  update and delete them. Reports are shared with the uploader's groups.
  The console's **Reports** page lists every report with what was filled in,
  photos and other attachments, and a Reports layer on the map.

### The map

A live map sits beside every console page (full screen on phones), with base
maps like ATAK's: Streets, Satellite, Hybrid, Google Hybrid, Topo, USGS Topo,
USGS Imagery Topo and Dark, and layers for devices, callsigns and the server
contact.

- **Map sources:** add your own tile sources or import ATAK map source
  `.xml` files (**Map sources** on the map). Tick **Send to ATAK devices**
  on a source, or pick a built-in one such as Google Hybrid, and it is
  added to ATAK's map list on the devices in the chosen groups: straight
  away for connected devices, in their connection profile for the others.
- **Weather and terrain:** weather radar worldwide (RainViewer, coarse past
  zoom 7) and detailed over the US (NEXRAD, from the Iowa Environmental
  Mesonet), refreshed every 5 minutes with its age shown, and hillshade
  (Esri) to show the shape of the land on any base map.
- **3D view:** **3D** on the map tilts it over the terrain (MapLibre GL),
  showing the chosen base map and live devices; drag with the right mouse
  button or two fingers to tilt and turn. The terrain is drawn from the
  server's own DTED (Elevation, below), the most detailed level held for
  each place, so it works with no internet; places without tiles are at
  sea level. **Public (internet)** uses AWS Terrain Tiles instead. Height
  can be exaggerated up to 3×. Other layers, history and drawing stay on
  the flat map.
- **Drawings** (Data → Maps): draw markers (friendly, hostile, neutral,
  unknown, or a colored spot), routes, areas and circles on the map, and
  they appear on devices' maps like items a teammate placed, for every
  device or chosen groups. EdgeTAK sends them to each device as it connects,
  so phones that were off get them too; editing or deleting one updates
  devices. EdgeTAK's copy is the reference: changes made on a device are
  replaced the next time it connects.

**Elevation** (Data → Elevation): DTED tiles (.dt0, .dt1, .dt2, or zips
of them such as tak.gov's hemisphere downloads) for ATAK's line of sight,
height above ground and terrain tools; each tile is filed by its header.
ATAK's automatic level 0 downloads, normally from tak.gov, can come from
EdgeTAK instead (same paths, `/elevation/DTED/w078/n38.dt0.zip`): device
profiles point devices at it. That needs Let's Encrypt on the enrollment
port, since ATAK only trusts the phone's own CAs for it. Higher-resolution
tiles go to chosen groups as a data package ATAK imports as elevation,
optionally only for the area in the map view; it works on any server.

**Share map** (Data → Share map): a link to a live, read-only map for
someone without a TAK app, such as an incident commander or a partner
agency. It opens in any browser with no account, shows the chosen groups'
devices (callsigns and positions, or only dots) updated every 5 seconds,
and ends after the time you choose (1 hour to 30 days) or when you delete
it. The list shows how often each link was opened. Links use the
enrollment port, which has the trusted certificate when Let's Encrypt is
on.

### Aircraft and ships (ADS-B and AIS)

**Settings → Aircraft and ships** sends live aircraft and ships around an
area to devices as map markers (neutral civil or military aircraft and
helicopters, and ships by kind: cargo, tanker, passenger, fishing, pleasure
and so on), with callsign or name, course, speed, altitude and details in
the remarks. Markers go stale when a craft stops reporting.

- **Area:** a center (or **Use the map's center**), and for each feed its own
  radius, up to 250 nautical miles (by default 100 for aircraft, 25 for
  ships).
- **Aircraft** come from a free community ADS-B API, adsb.lol or adsb.fi
  (no account), polled every 10 seconds by default, or from a **Custom**
  URL: your own receiver (readsb, tar1090, dump1090-fa or piaware's
  `aircraft.json`, e.g. `http://192.168.1.20/tar1090/data/aircraft.json`) or
  another API in the readsb/dump1090 format, with `{lat}`, `{lon}` and
  `{radius}` filled in. Its **API key** goes in a header (`x-api-key`
  unless you name another, such as `api-auth`), or in the URL where you put
  `{key}`; it's never shown again or written to logs. Aircraft outside the
  radius are left out either way.
- **Ships** come from [aisstream.io](https://aisstream.io)'s live feed, with
  a free API key you create there.
- Each goes to chosen groups (none = every device), and both show on the
  console map as the **Aircraft** and **Ships** layers.

The server needs internet access. Neither feed is federated or recorded in
position history.

### Position history

Off by default: turn on recording under the map's **History** button and
choose how long to keep it (6 hours to 30 days). Positions are thinned (a
point when a device moves 5 m, or once a minute) and kept in `history/` in
the data directory.

- **Trails** show each device's path in its team colour over the last 15
  minutes to everything kept.
- **Replay this period** plays it back with a time slider, play/pause and
  speeds from 1× to 1200×.
- **Export trails** downloads the chosen devices' trails for a time range
  as KML (Google Earth, ATAK) or GPX (GIS and GPS tools), split where a
  device went quiet for over 5 minutes, or **adds them as an overlay** to
  send to devices (it isn't sent until you choose its groups and resume it).

### Offline maps

The **Maps** page serves maps from MBTiles files, so the console and ATAK
have maps where there is no internet.

1. **Make or get an MBTiles file** with raster tiles (PNG, JPEG or WebP):
   QGIS (*Generate XYZ tiles (MBTiles)*), MOBAC, TileMill, gdal2tiles,
   `gdal_translate -of MBTiles`, or downloads from map providers. Vector
   tiles (`pbf`) are not supported.
2. **Add it:** upload it on the Maps page, or copy large files straight into
   the server's `maps` folder (shown on the page, e.g.
   `/var/lib/edgetak/maps`; readable by the `edgetak` user) and click
   **Rescan the folder**.
3. **Console:** each map is a base map (or an overlay, if its metadata says
   so) named "... (offline)" in the map's layer list; **Show on map** zooms
   to it.
4. **Devices** get each map as an ATAK map source in their device profile
   when they enroll or connect (turn it off per map). ATAK loads the tiles
   from EdgeTAK's HTTPS port with its certificate, and caches what it has
   seen. The map is in ATAK's map layers under its name.

Maps are left out of backups unless **Offline maps** is ticked, since they
can be large and usually can be made again.

### Overlays

The **Overlays** page sends map overlays (boundaries, search sectors,
routes, points) to devices without passing data packages around by hand:

1. **Import** a KML, KMZ or GeoJSON file, name it, and pick the groups
   whose devices get it (none = every device). GeoJSON, which ATAK doesn't
   read, is converted to KML, keeping names, descriptions (or the other
   properties) and [simplestyle](https://github.com/mapbox/simplestyle-spec)
   colors.
2. EdgeTAK offers it to the connected devices in those groups as a data
   package, which ATAK imports as one overlay to show or hide in its Overlay
   Manager. Devices that were off get it when they next connect (once
   they've sent their position); each device is sent each version once.
3. **Replace file** (or a rename) makes a new version: devices get it again
   and it replaces the old one. **Edit** changes the name and groups; newly
   included devices get it straight away. **Send again** re-offers it to
   every connected device that should have it; **Stop sending** pauses it.

**Show on map** draws it on the console map. ATAK has no way to be told to
remove an overlay, so **Delete** only stops EdgeTAK sending it; people
remove it on their device in ATAK's Overlay Manager or Data Packages.

### Plugins

The **Plugins** page is an update server for ATAK, like the one ATAK's
**Plugins** screen reads from tak.gov:

1. **Upload** plugin or app APKs (several at once). EdgeTAK reads each one's
   name, version, description, icon, minimum Android version and, for
   plugins, the ATAK version it is built for (its plugin API).
2. **Devices** find it at `https://<server>:8443/update`. With **Point
   devices at this update server** on (the default), their device profile
   turns ATAK's update server on with that address when they enroll or
   connect. To set it by hand: in ATAK's **Plugins** screen, open the
   settings, turn on **Update Server** and enter the address.
3. **Installing:** ATAK lists the plugins and apps, and installs or updates
   them over the device's own connection (its certificate, or a username and
   password, which ATAK asks for).

An APK is offered as a **plugin** when its manifest declares ATAK's plugin
API, and as an **app** otherwise. Some standalone apps declare it anyway
(apps built from ATAK's plugin template), so ATAK lists them as plugins:
**Treat as app** (or **Treat as plugin**) on the Plugins page overrides
the detection, and ATAK picks it up the next time it refreshes the list.

ATAK loads plugins built for its own version or an older one (from 4.10),
never for a newer one, and asks for its own version's list first. Each
device is offered, per plugin, the build for the nearest ATAK version at or
below its own: a device on ATAK 5.7.0 gets a plugin's 5.7.0 build if there
is one, else its 5.6.0 build. Builds for several ATAK versions can be
uploaded side by side; a newer build for the same ATAK version replaces the
old one.

ATAK lists only one build of each plugin or app. To hold devices on a build
other than the one they'd get (say ATAK 5.7.0.18 while 5.8 is also
uploaded), open its row and press **Offer only this build**: every device
that can use it is offered that build, and a newer upload for the same ATAK
version takes over the choice. **Offer the newest build** goes back.

**Let devices choose an ATAK version** (off by default) turns on the
"update server 2.0" format that TAK Server and OpenTAKServer use: EdgeTAK
serves `repositories.inf`, the ATAK versions the plugins here are built for,
and the **Check Versions** button in ATAK's Plugins screen lets a device pick
one at or above its own. It then sees that version's list (ATAK 5.8 and its
plugins, say, before upgrading). Off, ATAK reports that the 2.0 format isn't
found and each device gets the list for its own version.

Icons come from the APK: pictures (PNG, JPEG, WebP), and icons Android draws
from XML (vector drawables, adaptive icons, layer lists, shapes), which
EdgeTAK draws itself. Gradients are not drawn, and an icon EdgeTAK cannot
draw shows as a plain placeholder. **Change icon** uploads your own (PNG,
JPEG or WebP); a newer build without a readable icon keeps the icon of the
build it replaces.

**Plugins from tak.gov:** link a tak.gov account to add the plugins tak.gov
publishes without downloading and uploading them by hand.

1. **Link tak.gov account** shows a code. **Open tak.gov**, sign in and
   confirm the code; the console notices within a few seconds. EdgeTAK never
   sees the password: it keeps only tak.gov's sign-in (refresh) token, which
   tak.gov replaces each time it is used.
2. Pick the **product** (ATAK-CIV, or another your account can see) and
   **ATAK version** from the list, and **Show plugins**. Plugins already on
   this server are marked.
3. **Add** downloads the plugin from tak.gov, checks it against the hash
   tak.gov lists, and adds it to the update server like an upload.

**Plugin updates:** while an account is linked, EdgeTAK compares the update
server's APKs with tak.gov once a day (and on **Check now**). Each plugin is
checked against tak.gov's list for the ATAK version it was built for, and the
Dashboard lists newer versions with an **Update** button, which adds the new
version to the update server like **Add**. A dot on the Dashboard tab shows
that updates are waiting. **Check against ATAK** can instead name the ATAK
version (and CIV, MIL or GOV) your devices run: every APK is then checked
against tak.gov's list for that version, and a plugin built for another ATAK
version is offered tak.gov's build for yours.

**Unlink** forgets the token (and signs it out at tak.gov); plugins already
added stay. The server needs to reach `tak.gov` and `auth.tak.gov` over
HTTPS. If the account is unused for long enough that tak.gov ends the
sign-in, the console asks to link again.

### Video

Video feeds for ATAK's and WinTAK's Video Player, limited by group, with
camera markers on devices. Video is on by default. The installer downloads
[MediaMTX](https://github.com/bluenviron/mediamtx), checks it against a pinned
checksum, and puts it in EdgeTAK's data directory; the Docker image has it
built in. EdgeTAK runs MediaMTX itself (and restarts it if it stops), writes
its configuration, and approves every publish and view, so there are no
separate video accounts.

- **No video:** install with `--no-video` (remembered for later updates), or
  set `EDGETAK_VIDEO: "0"` in Docker.
- **Offline devices:** if MediaMTX cannot be downloaded, the install goes on
  without video and the next update tries again. To add it offline, use
  `--video-tarball mediamtx_v1.21.1_linux_<arch>.tar.gz`. `--video` makes a
  failed download stop the install instead.
- **Adding video later:** on a server set up without video, **Install
  MediaMTX** on the Video page downloads the same pinned version from GitHub,
  checks it, turns video on and restarts EdgeTAK. Under the Linux installer it
  also opens the video ports (RTSP 8554, RTMP 1935, SRT 8890/udp, RTSPS
  8322, RTMPS 1936) through a small root helper, and the installer's later runs and updates keep the
  choice (until `--video` or `--no-video` is given again). Elsewhere (Windows,
  macOS, a manual run), open the ports yourself and restart EdgeTAK if it
  doesn't run as a service. **Remove MediaMTX** on the MediaMTX card does the
  reverse; saved feeds, external feeds and recordings are kept.

**Updating MediaMTX.** The **MediaMTX** card on the Video page shows the
running version and checks GitHub for newer releases. **Update** downloads the
release for this device, verifies it against the release's SHA-256 checksums
and checks it is built for this processor, keeps the current version, and
restarts. If the new version does not start, EdgeTAK goes back to the old one
automatically. **Roll back** returns to the previous version, and the card
also shows MediaMTX's log and has a **Restart** button. Live streams drop for a
few seconds during a restart. The server needs internet access to reach
github.com for updates.

**Publishing.** Use any EdgeTAK username and password, and any stream name:

| Protocol | Address |
|---|---|
| RTSP | `rtsp://USER:PASSWORD@<host>:8554/NAME` |
| RTMP (DJI, ATAK UAS tool) | `rtmp://<host>:1935/NAME?user=USER&pass=PASSWORD` |
| SRT | `srt://<host>:8890?streamid=publish:NAME:USER:PASSWORD` |
| RTSPS (encrypted) | `rtsps://USER:PASSWORD@<host>:8322/NAME` |
| RTMPS (encrypted) | `rtmps://<host>:1936/NAME?user=USER&pass=PASSWORD` |

**Encrypted streaming.** MediaMTX also accepts RTSPS (8322) and RTMPS
(1936), next to the plain ports. They use the server's public certificate
when it has one (Let's Encrypt or your own files), which phones and cameras
trust; otherwise EdgeTAK's own certificate, which apps that check
certificates must be told to trust. EdgeTAK rewrites the certificate for
MediaMTX when it renews. In TAK ICU, turn on **Use SSL** and set the port to
8322. If another program holds one of these ports, EdgeTAK leaves that
encryption off and says so on the Video page; set `rtsps_port` or
`rtmps_port` in the `video` section of the config to another port, or to -1
to turn one off.

**Apps that cannot log in** (TAK ICU, simple cameras): on the Video page, set
**Publishing without a login** to *Only to feeds marked…*. Then add a feed
with a stream name, its groups, and **Allow publishing without a login**
ticked. The app publishes to `rtsp://<host>:8554/NAME` with no username or
password, and only those stream names accept that. *Any stream name* is
also available, but it lets anyone who can reach the server publish.
Watching always needs a login or a device's personal link.
The card lists the addresses that currently accept a stream without a
login. When a stream is refused, the **Server log** says why (no login
sent, no saved feed with that stream name, a wrong password); RTSP and RTMP
apps that are only being asked for their login aren't logged.

A live stream appears on the **Video** page right away, visible to the
publisher's groups. **Save as feed** gives it a name, chooses who can watch,
and can give it a position. MPEG-TS sent inside RTSP, which UAS and ISR
cameras use, is unpacked automatically.

**Watching.**
- **ATAK and WinTAK:** open **Video Player** and import from the server.
  Feeds with a position also appear as camera markers; tap one to play it.
  Each user's links carry a personal read-only token, never their password.
  Deleting the user revokes the token.
- **Admin console:** click **Watch** on the Video page, or on a camera marker
  on the map. The video is relayed over the console's HTTPS port with a few
  seconds of delay. Browsers play H.264, not H.265.

**Recording** (Video page, off by default):
- **What gets recorded:** *Saved feeds marked Record this stream*, or *Every
  stream*. Streams are recorded while they are live, into
  `<data>/recordings/<stream>/` in 10-minute parts.
- **How long they're kept:** a number of days you set (7 by default; 0 keeps
  them until deleted). The media server deletes older recordings itself.
- **In the console:** the **Recordings** card lists each stream's recordings
  with their start time, length and size. **Play** plays a recording part by
  part, with seeking; **Download** saves it as one MP4; **Delete** removes it.
- **Full disk:** recording pauses by itself when the disk is 95% full, shown
  on the Video and Health pages, and resumes below 90%. On a Raspberry Pi,
  1080p at about 4 Mbit/s fills roughly 1.8 GB per hour per stream.

External cameras or media servers can be added with their own URL (`rtsp://`,
`rtmp://`, `srt://`, `http(s)://`). Devices can watch those, but the console
cannot play them. Bandwidth is the main limit: every viewer receives a full
copy of the stream, about 2 to 4 Mbit/s for 1080p.

### TerraTAK

[TerraTAK](https://tak.gov/products/terratak), the TAK Product Center's tile
server, makes map tilesets from your own imagery (GeoTIFF, NITF, CADRG,
MrSID), terrain (DTED, SRTM) and vector data (KML, GeoPackage, Shapefile,
OpenStreetMap). EdgeTAK can run it next to the server. It comes as a
container image from tak.gov, which EdgeTAK doesn't redistribute: download
`terratak-<version>-amd64.tar` (most PCs and servers) or
`terratak-<version>-arm64.tar` (Raspberry Pi) there.

- **From the console:** on **Data → TerraTAK**, click **Install Docker** if
  the server doesn't have it (`docker.io` from the system's packages, or
  Podman on Red Hat-type systems), then upload the image. EdgeTAK loads it,
  starts TerraTAK and restarts itself.
- **With the installer:** add `--terratak terratak-<version>-<arch>.tar`.
  Without Docker, the installer asks whether to install it; `--install-docker`
  installs it without asking (for scripts). `--no-terratak` removes TerraTAK.

TerraTAK has no login of its own, so it only listens on localhost. EdgeTAK
serves its app on port **8447** to signed-in administrators (sign in to the
console first; **Open TerraTAK** links there), rewrites the tile addresses
TerraTAK hands out to HTTPS, and refuses changes from other sites. Its memory
use is about 0.5 to 1 GB, so on a Raspberry Pi use a Pi 5 or a Pi 4 with 4 GB
or more.

**Tilesets on devices.** The TerraTAK page lists the tilesets. Tick **as an
ATAK map source** next to an imagery tileset and devices get it in their
device profile when they enroll or connect, like offline maps; they load its
tiles from `https://<host>:8443/terratak/tiles/...` with their certificate.
**Show on map** shows it on the console map.

**Updating and removing.** Upload a newer image under **Update TerraTAK** (or
rerun the installer with it). **Remove** deletes the container and image;
tilesets and source data stay in the `edgetak-terratak` Docker volume for
when you load TerraTAK again, until `--uninstall --purge`. TerraTAK's log:
`journalctl -u edgetak-terratak-app -f`.

**EdgeTAK in Docker:** run TerraTAK as a second container and set
`EDGETAK_TERRATAK_URL` (see `docker-compose.yml`).

## Messages

**Send** (Messages → Send): send a chat message or offer a data package
(including settings `.pref` packages) to everyone, chosen groups or chosen
devices, with a history of what was sent.

- **Direct messages:** the server can appear on devices as an HQ contact.
  Its messages open as a private conversation, users can reply, and replies
  show up in the console's Inbox.
- **Scheduled sends:** a message or data package at a set time, once or on
  a repeat (every few hours, every day, weekdays, chosen days), to everyone
  or chosen groups, with an optional end date. Times follow the server's
  time zone; a run missed while EdgeTAK was off is skipped rather than sent
  late. **Send now**, pause and resume; each run is in the Sent list and the
  audit log.

**Chat log** (optional, off by default): records GeoChat messages sent
through the server (All Chat Rooms, team and group chats, one-to-one
messages and the console's own), with search, filters by conversation,
sender and time, and CSV or JSON export for after-action reviews. How long
messages are kept is a data retention rule.

**CoT history** (optional, off by default): records every event that passes
through the server (markers, shapes, routes, chat, alerts, video and
deletions, from devices, federated servers, the mesh bridge and
extensions) for a set number of days (7 by default). Devices' own position
reports are kept about once a minute; ADS-B and AIS feeds aren't recorded.
Search by type or type prefix, time, text and the map view, see each
event's XML, plot the results on the map, and export them as CSV, KML, JSON
or an ATAK data package with the last version of each marker, shape and
route.

**Replay on map** plays the search results back over their time range (up
to 31 days at a time, 50,000 events): devices move along their position
reports, markers, shapes and routes appear, change and disappear as they
were made, edited and deleted, and chat and alerts scroll past under the
map. Items already on the map when the range starts (made up to 7 days
before) are shown from the start. The search's filters apply, so you can
replay one callsign, one area or only hostiles. This needs CoT history
recording; *Replay this period* under the map's History button replays
position history instead.

**XMPP chat** (optional, Linux): an XMPP server for the TAK Chat plugin
and other XMPP apps, with one-to-one and group chat, photos and files, and
message history on the server. **Install Prosody** on the XMPP chat page
installs the system's `prosody` package through a root helper (Debian,
Ubuntu, Raspberry Pi OS, Fedora; on RHEL, Rocky and AlmaLinux from EPEL,
which it turns on); EdgeTAK then runs Prosody itself, from
`/var/lib/edgetak/xmpp`, with EdgeTAK's server certificate. People sign in
with their EdgeTAK username (in lower case) and password (TAK Chat's *Use
TAK Server Credentials* reuses the ones ATAK keeps for EdgeTAK); a phone
set up from a quick-connect QR code signs in with that code, which ATAK
keeps as its password, until the code is deleted from the QR code list.
Other XMPP apps can also use the device's EdgeTAK certificate. The same
checks and login protection apply, revoked certificates are refused, and
disabled users are disconnected; the
members of their groups are their contacts. Rooms made on the page are
persistent and can be limited to groups. The page sets the domain (the
server's address by default), the chat port (5222) and file port (5281),
the file size limit and how long files and messages are kept, and shows
who is online and Prosody's log. In TAK Chat, turn on *Use TAK Server
Credentials* and *Use TAK Server TrustStore*.

**Mumble voice** (optional, Linux): a Mumble voice server for the Mumla
app on Android and the Mumble app on computers. **Install the Mumble
server** on the Mumble voice page installs the system's `mumble-server`
package and Python's Ice (`python3-zeroc-ice`, `zeroc-ice-slice`) through a
root helper (Debian 12 and 13, Raspberry Pi OS; Ubuntu 22.04's Python Ice
doesn't work); EdgeTAK then runs the Mumble server itself, from
`/var/lib/edgetak/mumble`, with EdgeTAK's server certificate, and a small
Python program it writes links the two over Mumble's Ice interface on
localhost. People sign in with their EdgeTAK username and password, or in
Mumla with a device's EdgeTAK certificate; the same checks apply, revoked
certificates are refused, disabled users are disconnected, and a server
password nobody is told keeps everyone else out. Each group gets a channel
only its members (and admins) can enter; channels follow the groups, and
group changes apply to people while they're connected. The page sets the
server name, port (64738, TCP and UDP; the root helper opens it in ufw or
firewalld while Mumble is on), how many people at once, the voice quality
and the welcome message, and shows the channels, who is connected and the
Mumble server's log, with the certificate fingerprint people check when
the app first asks to trust it.

**MeshRelay** (optional, Linux on 64-bit Intel/AMD or ARM): push-to-talk
voice for the MeshRelay phone app, with talk groups, text, emergencies and
a dispatch console in the browser, from
[MeshRelay Server](https://github.com/RyanR3/MeshRelayServer) (AGPL-3.0, by
R3 Systems; not part of EdgeTAK). **Download MeshRelay** on the MeshRelay
page fetches the release EdgeTAK was tested with (v4.17.0) from GitHub and
checks it against its published SHA-256; EdgeTAK then runs it itself, in
MeshRelay's managed mode (its own updater off), with its data in
`/var/lib/edgetak/meshrelay`. EdgeTAK links it to itself as a TAK client:
it makes a TAK user for it (`meshrelay`, in the groups chosen on the page),
gives MeshRelay a one-time password to enroll with through MeshRelay's
provisioning API, then throws the password away and revokes the account's
older certificates, so the certificate MeshRelay holds is its only
credential. Dispatch then sees TAK users on its map, and GeoChat and
emergency alerts go both ways. MeshRelay's dashboard listens on localhost
only; EdgeTAK serves it on the web port (8770) with the enrollment port's
certificate, and never passes on requests for the provisioning API. Phones
use the phone port (5000/udp). A root helper opens both ports in ufw or
firewalld when MeshRelay is turned on. Sign in to the dashboard as `admin`
with the one-time password the page shows, then add people, agencies and
phones there. Backups include its accounts and settings, and its radio
recordings (`/var/lib/edgetak/meshrelay-recordings`) only when recordings
are included.

## Alerts

**MEDEVAC board** (Overview → MEDEVAC): 9-line MEDEVAC requests from
ATAK's MedLine tool (CoT `b-r-f-h-c` with a `_medevac_` detail) are kept
and shown newest first, with every line decoded (precedence, equipment,
patient type, security, marking, nationality, terrain), the pick-up site in
MGRS, each patient's ZMIST, remarks and history. The console tracks a
status per request (requested, acknowledged, en route, complete,
cancelled), shows active ones on the map's MEDEVAC layer and a count on the
tab, and raises a `medevac` webhook alert for each new request. Requests
deleted on the device are marked; the board keeps the last 500.

**Emergency alerts:** when someone presses ATAK's emergency button (911
Alert, Ring The Bell, In Contact, Geo-fence Breached, custom), every open
console shows a red banner and sounds an alarm until an admin acknowledges
it, with desktop notifications if allowed. The device is marked on the map
and the Dashboard. The alert stays until the device cancels it or an admin
dismisses it, even if the device goes offline. The log is on the Settings
page.

**Lost contact alerts** (Settings page): an amber alert with the last known
position when a device stops reporting. EdgeTAK tells a deliberate sign-off
from lost contact by how the connection ends: turning the server connection
off in ATAK, quitting ATAK or shutting the phone down closes it cleanly, and
is only listed under **Devices offline**; a connection that goes silent or is
cut (out of coverage, flat battery, crashed app) raises the alert after a
grace period (5 minutes by default), unless the device is back first, as when
a phone switches networks. A device that stays connected without sending a
position (10 minutes by default) alerts too. Alerts end by themselves when
the device is back; they can be limited to chosen groups. A device whose user
quits ATAK on purpose because something is wrong looks like a sign-off.
Untick **Alert when contact is lost** to turn them off; open ones end.

**Geofences** (Settings page): draw an area (corner by corner) or a circle
on the console map, and get an amber alert with the device's position when a
device enters it, leaves it, or both, for every device or chosen groups. The
alert ends by itself when the device crosses back. A device's first position
only notes where it is, so drawing an area doesn't alert for everyone already
in it. Areas can also be drawn on devices' maps (as ATAK shapes), and show on
the console map as the **Geofences** layer.

### Webhooks

**Server → Webhooks** sends alerts where people already look, so they hear
about them with the console closed. Setting one up (the Webhooks page has
the same steps):

- **Discord**: on the channel, the gear (Edit Channel) → Integrations →
  Webhooks → New Webhook (needs the Manage Webhooks permission) → Copy
  Webhook URL.
- **Slack**: at api.slack.com/apps, Create New App → From scratch; turn on
  Incoming Webhooks; Add New Webhook to Workspace, pick the channel, Allow;
  copy the `https://hooks.slack.com/services/…` URL.
- **Microsoft Teams**: on the channel, ⋯ → Workflows → "Post to a channel
  when a webhook request is received" → name it, choose the team and
  channel, Add workflow; copy the URL it shows. (Microsoft is retiring the
  old Incoming Webhook connector.)
- **ntfy** (phone notifications): install the ntfy app, subscribe to a topic
  nobody could guess (anyone who knows a topic on ntfy.sh can read it), and
  use `https://ntfy.sh/<topic>` (or your own server,
  `https://user:password@host/topic` if it needs a login). Emergencies
  arrive at priority 5.
- **Any URL**: EdgeTAK posts JSON: `event` (emergency, geofence,
  lost_contact, ended, signup, admin, server, security or test), `title`,
  `callsign`, `username`, `text`, `lat`, `lon`, `map_url`, `time`,
  `server`. With a signing secret, `X-EdgeTAK-Signature` is `sha256=` and
  the hex HMAC-SHA256 of the body. Answer with a 2xx; 429 and 5xx are
  retried.

Then **Add webhook**, choose the service, paste the URL, choose the alerts,
save and press **Send test**.

Each webhook chooses its alerts (emergencies, geofence alerts, lost
contact, alerts ending, sign-ups, admin changes, server health, blocked
sign-ins) and, optionally, groups: then it only hears about devices of users
in those groups (and gets no sign-ups, admin changes, server health or
blocked sign-ins).

**Server health** alerts are about the server itself: the issues on the
Health page (disk, memory, temperature, CPU, dropped messages, certificates
expiring), plus a federation link down for over 5 minutes, an automatic
backup failing and a new EdgeTAK version (checked daily when the server can
reach GitHub). Each is sent when it starts, again once a day while it lasts,
and when it is resolved.

Messages include the callsign, user, position with a map link, time and
server; ntfy delivers emergencies at top priority. Delivery is retried, and
each webhook gets at most 20 messages a minute; more are counted in the next
one. The console shows only each URL's host, since chat services put their
token in the URL.

## Server

### Federation

EdgeTAK federates with TAK Servers and other EdgeTAKs using TAK Server
Federation v2 (gRPC, the same protocol TAK Servers use with each other). To
the other server, EdgeTAK looks like another TAK Server.

- **What crosses:** positions, markers, shapes, chat and direct messages.
  Contacts are kept in sync, so direct messages to the other side's users
  arrive. Data Sync missions stay on each server for now.
- **Data packages:** a file uploaded on one server is copied to the other
  (as TAK Servers do, for the groups shared with the federate), and a
  package sent to a user on the other server reaches them: their server
  offers its own copy, so they download it from the server they are
  connected to. Files over 64 MB stay local. Turn it off per federate with
  the **Data packages** box.
- **What each side gets:** per federate, share everything EdgeTAK's devices
  send, or only what is sent to chosen groups. Choose which groups receive
  what the other server sends (none selected = every device).

**Connect to a server** (Federation page) is a step-by-step wizard for a TAK
Server, another EdgeTAK, OpenTAKServer, or a server that connects here:
1. **Address and trust:** enter the address (and port, if not the standard
   one) and click **Check the server**. EdgeTAK tests the federation ports
   (9001, 9002) and the TAK Server web port (8446), says why a closed one
   failed (refused, no answer, name doesn't resolve), and shows the CA
   certificate the federation port presents, to compare with the other
   admin. Only that CA is trusted, never a web port's public CA.
2. **Access:** certificate or token for a TAK Server (with the admin-login
   helpers below); for another EdgeTAK, the fingerprint its admin should see
   under **Waiting for approval**; for OpenTAKServer, its plugin's trust.
3. **Sharing,** then **Connect:** the last step follows the connection until
   it is up and says what to check if it isn't.

For an inbound link, the wizard turns on the listener, shows what to give
the other admin (address, port, EdgeTAK's CA and fingerprint), waits for the
server to try, and approves it. **Advanced** opens the full form described
below, which **Edit** also uses.

**Connections map:** the Federation page draws this server with its
federates around it. Arrows point from the server that connects to the one
it connects to; colour and label show the state (connected, connecting,
disconnected, disabled, waiting for approval) with message counts in and
out. Click a server to jump to its details or approve it.

**Connecting to a TAK Server with the full form** (**Advanced**):
1. **Address and sign-in:** enter its address and choose how EdgeTAK signs
   in.
   - **Certificate (port 9001):** the standard way, and works with any TAK
     Server. The TAK Server must trust EdgeTAK's CA: open **Set up with a TAK
     Server admin login**, enter an admin's username and password, and click
     **Make the TAK Server trust EdgeTAK**. EdgeTAK uploads its CA as a
     federate CA, with the TAK Server groups you list. Or upload
     **Download EdgeTAK CA** in the TAK Server's Federation Manager yourself.
   - **Federation token (port 9002, TAK Server 5.6+):** paste a token, or
     click **Get a token** with an admin login. The TAK Server's token
     federation must be turned on in its CoreConfig.xml.
2. **Its CA:** click **Get it from the server**, check the fingerprint with
   the TAK Server's admin, and trust it. Or paste its `ca.pem`.
3. **Save:** EdgeTAK connects and reconnects by itself, and the list shows
   the connection's state, message counts, errors and recent messages.

**Letting servers connect to EdgeTAK:**
1. Turn on **Let other servers connect on port 9001**.
2. Open the port: reinstall or update with `--federation`, or with Docker,
   uncomment the `9001` line in `docker-compose.yml`.
3. A server that connects is turned away and listed under **Waiting for
   approval**. Compare its fingerprint with its admin, then **Approve** it.

The other server needs EdgeTAK's CA or certificate fingerprint, both shown
under **This server**. Two EdgeTAKs federate the same way: one connects out,
the other approves it.

**Groups on the TAK Server side.** A TAK Server only passes traffic between a
federate and its users through groups they share, in both directions. With
LDAP, `__ANON__` is usually not one of them: give EdgeTAK's federate one of
your users' LDAP groups. List it under **TAK Server groups for EdgeTAK**, or
set it in the TAK Server's Federation Manager. The TAK Server applies a
federate's groups when it connects, so disable and enable the federate in
EdgeTAK afterwards.

**OpenTAKServer** federates through its federation plugin
(OTS-Federation-Plugin). **Make the TAK Server trust EdgeTAK** works there
too, with an OpenTAKServer administrator login (without two-factor login): it
adds EdgeTAK on the plugin's page. For EdgeTAK to connect, turn on the
plugin's federation listener (port 9001). For OpenTAKServer to connect to
EdgeTAK, use the address its certificate names, or set the plugin's **TLS
server name**: unlike TAK Server, the plugin checks it.

### Health

The **Health** page graphs the last hour to 24 hours: CPU, memory, disk,
network, temperature (Raspberry Pi), connected devices, CoT messages and
video bandwidth, with warnings for a full disk, overheating or dropped
messages. A device table lists each device's battery (with history and drain
rate), last report, GPS fix and connection, worst problems first. System
figures need Linux; elsewhere only EdgeTAK's own are shown.

**Prometheus metrics** are at `/metrics` on the console port, for
Prometheus and Grafana: connected clients, CoT received, sent and dropped,
video traffic, users, certificates (and those expiring within 30 days),
data packages, missions, reports, open alerts by kind, federation links by
state, position and CoT history size, and EdgeTAK's and the machine's CPU,
memory and disk. Scraping needs an administrator's API key (read-only is
enough); **Server → API keys** shows a ready scrape job:

```yaml
scrape_configs:
  - job_name: edgetak
    scheme: https
    authorization:
      credentials: etk_...        # a read-only key for an administrator
    tls_config:
      ca_file: edgetak-ca.pem     # API keys → Download CA certificate
    static_configs:
      - targets: ['tak.example.com:8443']
```

### Settings: data retention and backups

**Data retention** (Settings page): how long to keep data packages, idle
missions, Inbox messages, pending sign-ups, old invites, expired certificate
records, the chat log and the audit log. Rules run hourly, show what they
would remove before you save, and never remove files a mission uses or
records of certificates that are still valid.

**Backups** are on the same page; see [Back up and restore](#back-up-and-restore).

### Mesh bridge (ATAK multicast)

Without a server, ATAK and WinTAK devices on one network (Wi-Fi, or MANET
radios such as goTenna, Silvus, MPU5 or Doodle Labs) share positions over
multicast (`239.2.3.1:6969`) and chat (`224.10.10.1:17012`): their mesh.
**Mesh bridge** on the Settings page joins that network from the server,
so radio teams and server users see each other.

1. Tick the network interface the radios or their Wi-Fi are on. With none
   ticked, the bridge uses every interface that can multicast.
2. Choose the group that what's heard on the mesh goes to, and the groups
   whose traffic is sent back to the mesh. Both default to `__ANON__`.
3. Choose what to send to the mesh: positions and markers, chat,
   emergencies, drawings and routes, or everything. Each item's position
   goes out at most every 10 seconds (adjustable), and the total is
   capped, because radios are slow.

How it behaves:

- **Formats:** the bridge reads XML and TAK Protocol. It sends TAK
  Protocol, or XML while a device that only reads XML is about, as ATAK
  does.
- **No loops:** nothing it brings in goes back out. Its own datagrams,
  heard back, are dropped. A device that is on the mesh and connected to
  EdgeTAK at the same time isn't doubled.
- **Late joiners:** devices connecting to the server later get the mesh
  devices' latest positions.
- **Direct messages:** relayed server users appear on the mesh with the
  bridge's address. Radios can send them direct chat, which the bridge
  receives on port 4242 (TCP and UDP).
- **Who can join:** mesh traffic is neither encrypted nor signed, and
  anyone on that network can send to it. Give it a group of its own if
  that matters.
- **Mesh keys:** encrypted mesh (a mesh key set in ATAK) isn't supported.

The card shows the interfaces, what crossed the bridge in each direction
and the devices heard in the last two minutes. Open UDP 6969, 17012 and
4242 and TCP 4242 if the server has a firewall. In Docker, multicast only
reaches the container with `network_mode: host`.

### Meshtastic gateway (LoRa)

[Meshtastic](https://meshtastic.org) radios form a LoRa mesh that carries
positions and short messages for kilometres without cell coverage; the
Meshtastic ATAK plugin puts ATAK on it. **Meshtastic gateway** on the
Settings page connects one Meshtastic radio to EdgeTAK, so the people on
its mesh and server users see each other.

1. Connect the radio: over **Wi-Fi or Ethernet**, enter its address (the
   client API, port 4403, must be on: Meshtastic's network settings); or
   on **USB** (Linux), choose its device, such as `/dev/ttyUSB0` or one
   under `/dev/serial/by-id`. The installer lets EdgeTAK's service open USB
   serial ports (the `dialout` group).
2. Choose the radio channel (0 is the primary), the group what's heard
   goes to, and the groups whose traffic goes out. Both default to
   `__ANON__`.
3. Choose what goes out: chat for ATAK users (as TAK packets), chat as
   plain Meshtastic text (shown in the Meshtastic apps), emergencies, and
   the positions of devices connected to EdgeTAK.

How it behaves:

- **Coming in:** positions, GeoChat and emergencies from the ATAK plugin
  and TAK-role radios, in TAK v1 (port 72) and v2 (port 78, compressed
  with Meshtastic's dictionaries, which EdgeTAK includes). Radios without
  ATAK appear as markers named after the radio (unless **Show radios
  without ATAK on the map** is off), and their channel text arrives as
  chat in All Chat Rooms. Other kinds of TAK packet (drawings, markers,
  routes) aren't carried yet.
- **Going out:** in TAK v2 to radios on firmware 2.8 or later, otherwise
  v1. Positions only of devices connected to EdgeTAK, each at most every
  300 seconds (adjustable), within an overall budget; an emergency once a
  minute however often ATAK repeats it.
- **Direct messages:** server users can message a radio directly. A plain
  radio gets them as Meshtastic text, and its answer comes back to the
  sender. Direct messages between server users never go out over the
  radio. The radio log says when one wasn't delivered.
- **No loops:** nothing that came from the mesh goes back out, and
  duplicates (relayed, or over MQTT too) are dropped. A device on the mesh
  and connected to EdgeTAK at the same time isn't doubled.
- **Who can join:** anyone with the channel's key can send to it. Give the
  gateway a group of its own if that matters.

The card shows the radio, its firmware, what crossed in each direction,
the radios heard in the last 24 hours and the radio's log. EdgeTAK only
connects out to the radio; no port needs opening. In Docker, a radio on
Wi-Fi needs nothing; for one on USB, pass the device in (`devices` and
`group_add` in `docker-compose.yml`).

### ZeroTier

**Server → Settings → ZeroTier** puts the server on a
[ZeroTier](https://www.zerotier.com) network, so devices anywhere reach it
without opening ports on your router (handy for a Raspberry Pi behind a home
or mobile connection). Devices need the ZeroTier app, joined to the same
network.

1. **Install ZeroTier** (servers set up with the Linux installer). A
   root-owned helper the installer adds, like the one for updates, installs
   `zerotier-one` from ZeroTier's apt or RPM repository, which apt or dnf
   verifies against ZeroTier's release signing key pinned in EdgeTAK
   (fingerprint `74A5 E9C4 58E1 A431 F1DA 57A7 1657 1988 23E5 2A61`); no
   script is downloaded and run. It works on Debian, Ubuntu, Raspberry Pi
   OS, RHEL, Rocky and AlmaLinux 8 and 9, and Fedora. Elsewhere, install
   ZeroTier yourself; if it's already installed, the same button connects
   EdgeTAK to it.
2. **Join** your network by its 16-character ID, then authorize this
   server's node in ZeroTier Central (the card shows the node ID).
3. The card lists the server's ZeroTier address. **Use for devices** makes
   the Connect page's packages and QR codes point devices at it; **open
   console** opens the console there instead (this computer must be on the
   network). EdgeTAK adds a new address to its certificate when it starts;
   the card offers **Restart EdgeTAK** until it has.

Managing the network itself (its members, rules) stays in ZeroTier Central
or your own controller. With Docker, install ZeroTier on the host.

### Remote access (FRP)

**Server → Settings → Remote access (FRP)** makes a server behind a router
or a mobile connection reachable from anywhere without opening ports:
EdgeTAK runs the [FRP](https://github.com/fatedier/frp) client (frpc), which
connects out to an FRP server (frps) you run on a VPS, or a relay service,
and that server forwards its ports back to EdgeTAK. Devices connect to the
FRP server's address and need nothing extra (unlike ZeroTier).

1. **Set up remote access:** paste or load an `frpc.toml`, or **Start from
   a template** (EdgeTAK's streaming, API and enrollment ports, forwarded to
   the same numbers) and fill in your FRP server's address, port and token.
   EdgeTAK checks it with frpc before saving. The config isn't shown again,
   since it holds the token.
2. **Connect.** EdgeTAK downloads frpc v0.71.1 from FRP's GitHub release,
   checks it against the SHA-256 checksums pinned in EdgeTAK, and keeps it
   running (and running after restarts). The card shows whether frpc is
   logged in to the FRP server, each forwarded port as open or failed (with
   the FRP server's reason), and frpc's log.
3. **Use for devices** points the Connect page's packages and QR codes at
   the FRP server. EdgeTAK adds the FRP server's address to its certificate
   when it starts; the card offers **Restart EdgeTAK** until it has.

The FRP server must allow the forwarded ports (`allowPorts`) and open them
in its firewall. Backups keep the config but not frpc, which is downloaded
again.

frpc tells EdgeTAK each remote client's real address (the PROXY protocol),
so login protection and address rules work for clients that come through
FRP instead of seeing them all as this machine. EdgeTAK turns this on in
the copy of the config frpc runs with (`frpc.run.toml`), for the tunnels
to EdgeTAK's own ports; your saved config isn't changed, and a tunnel that
sets its transport options as a `[proxies.transport]` table is left as it
is.

### Login protection

**Server → Settings → Login protection** (on by default): an address that
fails to sign in with a password 10 times in 15 minutes is blocked from
password sign-ins for 30 minutes. That covers the console and account page,
device enrollment and other username/password requests to the device API
(the update server, for one), ATAK's username sign-in and video sign-ins
(RTSP, RTMP, SRT); wrong two-factor codes count too. Devices connected with
their certificate and people already signed in carry on, so one person
mistyping on a shared network doesn't cut off a team's devices. The numbers
are adjustable.

- **Never block**: addresses or ranges (`192.168.0.0/16`) that are never
  blocked; one click adds your own address or all private networks. This
  machine is never blocked.
- **Always refuse**: addresses or ranges refused everything, the streaming
  ports included.
- **Blocked now** and **recent failed sign-ins**, with **Unblock**. Each
  block is in the audit log, and a webhook with **Blocked sign-ins** ticked
  hears about it.

If every connection reaches EdgeTAK from one address (Docker Desktop's port
forwarding on Windows and macOS, or a reverse proxy in front of it), add
that address to **Never block**, or one person's typos block everyone's
password sign-ins.

Passwords are only accepted over TLS (or from the server itself): the plain
HTTP port refuses them from other machines.

### Audit log

**Server → Audit log** records every change an administrator makes, in the
console or through the admin API: who, from which address, what, to what
(named even after it was deleted), the settings it changed and whether it
worked (refused changes are kept, marked). Sign-ins, failed sign-ins,
blocked addresses and device enrollments are recorded too. Passwords, tokens,
keys and webhook addresses never are. Search it, show failures only, page
back through it and download it as CSV. It is kept in `audit/` in the data
directory, one file per month, for as long as **Settings → Data retention**
says (forever by default). A webhook with **Admin changes** ticked hears
about each change as it happens. **Clear log…** deletes every entry after a
confirmation; the clearing itself is recorded as the first entry of the new
log (with how many entries were removed) and sent to those webhooks, so it
can't go unnoticed.

### Simulator (load testing)

Simulated TAK devices show how the server copes with many users. Each one
connects to the TLS streaming port like ATAK, walks around a point sending
position reports (and chat, if chosen), and reads everything the server
relays. One device's reports carry a timestamp, so the others measure the
**relay time**: how long the server takes to pass a position on.

- **Console** (Server → Simulator): choose how many devices (up to 5,000),
  how fast they join, how often they report, chat and how long to run, and
  watch connections, events per second, relay times and the server's CPU
  and memory live. The devices sign in as a temporary account in the
  **Simulator** group (or another you name), so real devices don't see
  them; the account and its certificate are removed when the run ends.
  They run inside EdgeTAK, sharing the machine's CPU.
- **Another computer**: `edgetak sim` runs the same simulator over the
  network. Create an account in a test group, then:

  ```
  edgetak sim -server tak.example.org -user loadtest -lat 39.74 -lon -104.99 -devices 500 -duration 5m
  ```

  The password comes from `-password` or `EDGETAK_SIM_PASSWORD`. It prints
  statistics every few seconds and a summary at the end (exit status 1 if
  any connection failed or dropped). Add `-insecure` when the enrollment
  port uses EdgeTAK's own certificate, `-tcp` for the plain TCP port, and
  see `edgetak sim -h` for the rest. It works against any TAK server.

Every device in a group receives every other device's reports, so traffic
grows with the square of the devices: 300 devices reporting every 2 seconds
is about 150 reports a second in and 45,000 events a second out. Turn
position history off first if you don't want the simulated devices recorded.

### AI: situation summaries and a chat bot

Server → AI connects a language model: **Claude** (an Anthropic API key from
console.anthropic.com; the server must reach `api.anthropic.com`), or **any
server with an OpenAI-style API** on your own network, such as Ollama
(`http://<host>:11434/v1`), llama.cpp or LM Studio. Nothing is sent to a
model until you choose one. With Claude, the records a summary or answer
needs (callsigns, positions, chat, MEDEVAC requests) go to Anthropic; a local
model keeps everything on your network and works best on a computer with a
GPU, with a model that can use tools (llama3.1, qwen2.5, qwen3).

- **Situation summaries:** a plain-language summary of the last hour to 48
  hours for a shift handover or after-action review: devices connected and
  offline, emergencies, MEDEVAC requests, field reports, map events,
  movements and chat. They use CoT history and the chat log when those are
  on. Summaries can also be written on a schedule (every 1 to 24 hours) and
  sent to webhooks with **AI summaries** ticked. The last 100 are kept.
- **Chat bot:** a contact on devices' maps that users message in GeoChat
  ("who's closest to me?", "where is BRAVO-2?", "any open MEDEVACs?"). It
  looks up connected devices with distance and bearing from the person
  asking, emergencies, MEDEVAC requests and recent activity, seeing only
  what the asking user's groups can see, and can't send messages to others
  or change anything. Choose which groups see it and a limit of questions
  per user an hour; the page lists recent questions and answers.
- **Local model on this server:** EdgeTAK can run a GGUF model itself. It
  downloads llama.cpp's ready-made `llama-server` (build b12774, about
  20 MB, checked against its published SHA-256) into `<data>/llm`, keeps the
  models you upload or download from a link (Hugging Face `…/resolve/main/…`
  links work) and runs the one you choose on 127.0.0.1 behind a random key,
  restarting it if it stops and giving up with a plain explanation after
  repeated crashes. Space is checked first (2 GB always stays free).
  **Be careful on small servers:** the model takes about its file's size in
  memory for as long as it's on, and most of the CPU while it answers (every
  core but one, or half on four cores or fewer; EdgeTAK lowers its priority
  where the system allows), so EdgeTAK can slow
  down, and if memory runs out the system may stop the model or EdgeTAK. Use
  a 1–4B model (Q4, 1–3 GB), watch Health, and expect answers to take tens of
  seconds to minutes on a Raspberry Pi; summaries are shortened to fit the
  model's context. The builds need 64-bit Linux with glibc (Debian 13,
  Raspberry Pi OS 13 or Ubuntu 24.04 on ARM64; Debian 12 or newer on x64),
  Windows or macOS; not 32-bit Raspberry Pi OS or the Docker image (the
  installer adds `libgomp1`, which they need). To protect the server,
  EdgeTAK won't start a model that doesn't fit in the free memory (on Linux),
  stops it if llama.cpp reports it doesn't fit, sets its `oom_score_adj` to
  1000 so the kernel stops it first if memory runs out, and doesn't start it
  again by itself after EdgeTAK or the server stopped while it was running.

### Install the console as an app

The console installs on phones and desktops (**Install app** in the top bar
on Chrome/Edge; Share → Add to Home Screen on iPhone). It needs a trusted
certificate, so use port 8446 with Let's Encrypt.

### Extensions (server plugins)

Extensions add features to EdgeTAK without changing it: a bridge from
trackers or radios, an export, an integration. An extension is a program in
any language, packaged as a zip with a `plugin.json`, that EdgeTAK runs and
keeps running.

1. On **Server → Extensions**, choose **Install extension…** and pick the
   zip. Installing a newer version updates the extension and keeps its data.
2. Check what it asks to do: receive CoT, send CoT, read server data
   (groups, devices, missions, position history), or show a page.
3. Choose the groups it receives CoT from and sends CoT to. They work like
   a user's groups.
4. Press **Start**. EdgeTAK restarts the extension if it stops, and starts it
   again when EdgeTAK starts.

**Open page** shows the extension's own page inside the console, and
**Log** shows what it printed. Positions an extension sends are replayed to
devices that connect later, as devices' own positions are. Backups include
extensions and their data.

An extension runs on the server like any other program, so install only
extensions you trust. Its permissions limit what EdgeTAK's API lets it do,
not what the program can do.

To write one, see [docs/extensions.md](docs/extensions.md) and start from
a template:

- [Python](examples/extensions/template-python);
- [Go](examples/extensions/template-go), one binary per platform.

Each has an API client, a settings page, and a script that packages the
extension and installs it on a server in one step. The
[Hello example](examples/extensions/hello) is a short demo of the whole API.

### Logo

**Logo** on the Settings page puts your organization's logo in place of
the ◆ mark: in the console, on the sign-in, sign-up and account pages and
on printed QR sheets. EdgeTAK also makes the browser tab icon and the
installed app's icons from it. Upload a PNG, JPEG or WebP image (up to
5 MB); EdgeTAK stores it as a PNG up to 512 pixels. A square logo, or a wide
one with a transparent background, works best; on the square app icons a
wide logo comes out small. **Remove** brings back the default. Backups keep
the logo.

### Languages

The console, the account, sign-in and sign-up pages and Help come in
English, Spanish (ES), French (FR), German (DE) and Italian (IT). They
follow the browser's language;
the language menu (top bar in the console, at the foot of the sign-in
pages) changes it for that browser. Text a translation doesn't cover stays
in English, as do names from the TAK apps (ATAK's menus are in English) and
what people type, such as names and messages. Webhook alerts, the audit
log's details and the server's own log are in English.

# Running EdgeTAK

## Upgrading and compatibility

### What upgrades keep

EdgeTAK makes these promises, and its release workflow tests them before
every release: the oldest release (v0.2.0), filled with data, is upgraded to
the new one, and a backup made by the first release with backups (v0.9.0) is
restored into it.

- **Upgrading keeps everything.** From any earlier release to a newer one,
  in place, a server keeps its users, groups, passwords, certificates, data
  packages, missions and settings. The CA doesn't change, so **enrolled
  devices keep working without enrolling again**.
- **Backups restore forward.** A backup restores into the same or any
  later release, as the same server: same CA, same accounts.
- **Nothing breaks without warning.** From 1.0.0, versions follow
  [Semantic Versioning](https://semver.org/): 1.x releases add features
  (minor) and fixes (patch) without breaking a working setup. Anything that
  would (a removed setting, a changed port, devices having to re-enroll)
  waits for 2.0 and comes with upgrade notes. Until 1.0, such a change
  bumps the minor number and has an **Upgrading** section in the
  [changelog](CHANGELOG.md).
- **Going back isn't promised.** An older release isn't guaranteed to read
  data a newer one wrote; to go back, restore a backup made before the
  upgrade.

### How to upgrade

- **From the console:** the **EdgeTAK updates** card on the Dashboard
  checks GitHub for new releases and shows the release notes. **Update**
  installs one: a small root updater, set up by the installer, downloads that
  release's installer, verifies it against the release's checksums, and
  reruns it with this server's options. EdgeTAK restarts, and the page reloads
  when it is back. Servers installed before v0.2.15 need one manual upgrade
  (below) to get this.
- **Pre-releases:** release candidates (`v1.0.0-rc.1`) are for testing
  before a release. They aren't offered as updates unless **Include
  pre-releases** is ticked on the update card; to install one by hand, run
  the one-line install with `sudo EDGETAK_VERSION=v1.0.0-rc.1 sh`, or use
  the image tag of the same name. A server on a release candidate is offered
  the release when it is out.
- **By hand:** rerun the one-line install (or a newer installer file). The
  installer remembers the options from the last install in
  `/etc/edgetak/install.conf`, so flags can be left out; flags you give
  override them. Reload the admin console with Ctrl+F5 afterwards.
- **Docker:** `docker compose pull && docker compose up -d`.
- **Windows or a manual run:** stop EdgeTAK, replace the binary, start it
  with the same `-data` folder.

### Back up and restore

**Settings → Backup and restore.** A backup is one `.tar.gz` file with
everything needed to bring the server back: users, groups, the CA and
certificates, settings, device profiles, federation, data packages,
missions, plugins, overlays, the chat log and the audit log, plus the
configuration; position and CoT history, video recordings, and offline maps
with elevation tiles are optional. `certs/ca-key.pem` is the key every enrolled device trusts, so a
restored server is the same server to them: devices reconnect without
enrolling again. The backup holds that key and password hashes: keep it as
safe as the server, and somewhere else.

- **Download a backup** any time, or turn on **automatic backups** (daily,
  kept on the server in `backups/`, the newest 7 by default). A failing
  automatic backup is a server health alert.
- **Restore** an uploaded backup or a kept one: EdgeTAK checks it, restarts
  and puts it in place before opening its data. What it replaced is kept in
  `.pre-restore` in the data folder until the next restore. Sign in with the
  restored server's admin password (`-reset-password` if it is lost).
- **From the command line:** `edgetak -data /var/lib/edgetak -backup FILE`
  (EdgeTAK may be running), and `-restore FILE` with EdgeTAK stopped, as the
  `edgetak` user (`sudo -u edgetak`).

### Other tasks

- **Move a manual install into the service:** `--import-data <old data dir>`.
- **Uninstall:** `sudo sh /usr/local/lib/edgetak/edgetak-installer.sh --uninstall`
  keeps the data; add `--purge` to delete it and the `edgetak` user. If you
  installed from a copied file, run that file with `--uninstall` instead.
- **Forgotten password:** stop EdgeTAK, then
  `sudo -u edgetak /usr/local/bin/edgetak -data /var/lib/edgetak -reset-password admin`
  (manual run: `./edgetak -data ./data -reset-password admin`), then start it
  again.

## Reference

### Ports

| Port | Purpose |
|---|---|
| 8089 | CoT streaming, TLS with client certificate |
| 8443 | Marti API and admin console (client certificate or password) |
| 8446 | Certificate enrollment; with Let's Encrypt also the trusted admin console |
| 80 | Let's Encrypt challenges (only with `--letsencrypt`) |
| 9001 | Federation: other servers connecting here (only when turned on, firewall with `--federation`) |
| 8087 | CoT streaming, plain TCP, anonymous (off with `--no-plaintext`) |
| 8080 | Marti API, plaintext, for 8087 clients; admin console from localhost only (off with `--no-plaintext`) |
| 8554 | Video: RTSP (not with `--no-video`) |
| 1935 | Video: RTMP (not with `--no-video`) |
| 8890/udp | Video: SRT (not with `--no-video`) |
| 8447 | TerraTAK's web app, for administrators (only with TerraTAK) |
| 64738 | Mumble voice, TCP and UDP (only with Mumble voice) |
| 8770 | MeshRelay's dashboard and dispatch console (only with MeshRelay) |
| 5000/udp | MeshRelay: the phones' push-to-talk voice (only with MeshRelay) |

With video on, MediaMTX's API (9997), its HLS server (8888) and EdgeTAK's
video auth endpoint (8099) listen on localhost only. `video.bind_host` in the
config limits the stream ports to one address, such as a VPN interface.

### Configuration

The config is `/var/lib/edgetak/edgetak.json` (installer) or
`data/edgetak.json` (manual run). It is written with defaults on first run;
restart after editing. Set any listener address (`tcp_addr`, `tls_addr`,
`https_addr`, `enroll_addr`, `http_addr`) to `""` to turn it off.

| Key | Default | Notes |
|---|---|---|
| `public_host` | first LAN IPv4 | address clients use; goes into packages and the server certificate |
| `hostnames` | `[]` | extra DNS names or IPs for the server certificate |
| `public_cert` | off | `mode`: `letsencrypt` or `files`; also `email`, `domains`, `cert_file`, `key_file`, `listeners` (default `["enroll"]`) |
| `anonymous_group` | `__ANON__` | group for ungrouped users and plaintext clients |
| `allow_anonymous_http` | `true` | plaintext Marti API without login |
| `cert_validity_days` | `365` | client certificates; an admin can change it on the Certificates page, which then takes precedence |
| `truststore_password` | `atakatak` | password of the `.p12` files handed to clients |
| `send_latest_sa` | `true` | send peers' latest positions to new clients |
| `idle_timeout_seconds` | `180` | disconnect silent stream clients |
| `max_upload_mb` | `500` | data package size limit |
| `log_level` | `info` | `debug` logs every request and traces failed TLS handshakes |

Most other settings (sign-ups, video, federation, retention, webhooks and
the rest) are made in the console and kept in the database.

### Troubleshooting

- **See what a client is doing:** set `"log_level": "debug"` and restart, then
  run `journalctl -u edgetak -f`. Every HTTP request is logged with its path,
  status and client, and failed TLS handshakes are traced step by step. Set it
  back to `info` afterwards, especially on internet servers.
- **Packages point at the wrong address:** on a local server (no Let's
  Encrypt), packages, QR codes and sign-up links use the address you opened
  the console or account page at, so open it at the address devices use (not
  `localhost`); it follows the server when its IP address changes. With
  Let's Encrypt they use **Public host** (on the Dashboard). The address
  field on the Connect page overrides both. The server warns at startup when
  `public_host` is neither a local address nor a resolvable name.
- **Let's Encrypt is stuck on "pending":** the domain must resolve to this
  server and port 80 must be reachable from the internet. The log explains
  why issuance failed.
- **Certificates rejected after a reboot (Raspberry Pi):** the Pi has no
  battery-backed clock. Make sure NTP has synchronised the time.
- **Admin console shows an AVG/Avast certificate on the server's own PC:** that
  antivirus intercepts local HTTPS. Browse from another device, or exclude the
  server's address. Phones are not affected.
- **Everyone suddenly can't sign in with a password:** check **Settings →
  Login protection → Blocked now**. Behind Docker Desktop or a reverse proxy
  every connection shares one address; add it under **Never block**.

## Development

```sh
go test ./...                                                     # unit and end-to-end tests
go test -tags upgradetest -count=1 ./internal/upgradetest         # upgrade tests (downloads old releases)
go install github.com/brandongotak/EdgeTAK/cmd/edgetak@latest     # needs the Go version in go.mod
```

**Releases:** pushing a version tag (`git tag v0.2.0 && git push origin
v0.2.0`) runs the tests and the upgrade tests and publishes a GitHub release
(see `.github/workflows/release.yml`). The release carries `install.sh`,
`edgetak-installer.sh` (which the one-line install fetches), a versioned copy
of the installer, standalone binaries and `SHA256SUMS`, and the container
image goes to `ghcr.io/brandongotak/edgetak`. Each release has a section in
[CHANGELOG.md](CHANGELOG.md), which becomes its release notes. Before a
major release, also run the [device checklist](docs/device-checklist.md) on
real phones.

The end-to-end tests use an in-memory network instead of real sockets,
because some desktop antivirus products intercept local TLS and break mutual
TLS.

```
cmd/edgetak/          entry point, flags, edgetak sim
internal/cot/         CoT event model, XML <-> TAK protobuf codec, stream framing
internal/router/      client registry, group routing (IN/OUT, live changes), hooks
internal/stream/      TCP/TLS stream sessions and protocol negotiation
internal/web/         Marti API, enrollment, OAuth, groups/channels, admin console (embedded)
internal/mission/     Data Sync missions: roles, contents, change feed, notifications
internal/federation/  TAK Server Federation v2 (gRPC): federates, listener, CoT and contacts
internal/apps/        ATAK update server: APK reading, product.inf(z) indexes
internal/maps/        offline maps: MBTiles reading and tiles
internal/overlay/     map overlays: KML/KMZ checks, GeoJSON to KML, data packages
internal/history/     position history, KML/GPX export
internal/audit/       the audit log: monthly JSON-lines files, search
internal/backup/      backup files, checking, staged restore
internal/sim/         simulated devices for load testing (console and edgetak sim)
internal/publiccert/  Let's Encrypt / file-based public certificate for enrollment
internal/pki/         CA, CSR signing, PKCS#12
internal/store/       JSON-file store for users, groups, certificates, packages and settings
internal/tlstrace/    TLS handshake tracing for debugging clients
internal/app/         wiring, listeners, end-to-end tests
internal/upgradetest/ upgrade tests against old releases (build tag upgradetest)
packaging/rpi/        self-extracting installer, systemd service and updater
```

`router.Router.AddHook(func(src *router.Client, ev *cot.Event) bool)` runs
before every routing decision. A hook can inspect events, change them (call
`ev.Changed()` afterwards), or drop them by returning `false`.
`Router.Inject(ev, groups)` sends events generated by the server. These are
the starting points for the planned plugin API.

### Roadmap

- Plugin API (out-of-process plugins on top of the hooks)
- Data Sync missions over federation
- OIDC sign-in (Keycloak, Entra, Authentik)
- API keys for scripts and automations
- Integrations: Meshtastic, ADS-B, APRS, ATAK's multicast SA
- Packaging: deb/rpm, Windows service

## License

Copyright (C) 2026 the EdgeTAK contributors.

EdgeTAK is free software: you can redistribute it and/or modify it under the
terms of the [GNU Affero General Public License](LICENSE) as published by the
Free Software Foundation, version 3 of the License. It is distributed in the
hope that it will be useful, but WITHOUT ANY WARRANTY; without even the
implied warranty of MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE. See
the license for details.

**Running a modified EdgeTAK for others:** the AGPL's section 13 requires
offering your modified source code to the people who use it over the network.
The admin console and sign-up page link to the source; if you run a fork,
point those links (in `internal/web/static/index.html` and `register.html`)
at your fork's source.

EdgeTAK includes or uses these third-party components under their own
licenses, all compatible with the AGPL:

| Component | Use | License |
|---|---|---|
| [golang.org/x/crypto](https://pkg.go.dev/golang.org/x/crypto), x/net, x/text | password hashing, ACME, TLS | BSD-3-Clause |
| [google.golang.org/protobuf](https://pkg.go.dev/google.golang.org/protobuf) | TAK protobuf | BSD-3-Clause |
| [grpc-go](https://pkg.go.dev/google.golang.org/grpc), genproto | federation | Apache-2.0 |
| [go-pkcs12](https://pkg.go.dev/software.sslmate.com/src/go-pkcs12) | client certificates | BSD-3-Clause |
| [androidbinary](https://github.com/shogo82148/androidbinary) | reading APKs (Plugins) | MIT |
| [go-ldap](https://github.com/go-ldap/ldap) | directory sign-in | MIT |
| [modernc.org/sqlite](https://pkg.go.dev/modernc.org/sqlite) | reading MBTiles maps | BSD-3-Clause |
| [golang.org/x/image](https://pkg.go.dev/golang.org/x/image) | WebP plugin icons | BSD-3-Clause |
| [Leaflet](https://leafletjs.com/) 1.9.4 | console map | BSD-2-Clause |
| [milsymbol](https://github.com/spatialillusions/milsymbol) 2.2.0 | MIL-STD-2525 symbols | MIT |
| [MapLibre GL JS](https://maplibre.org/) 4.7.1 | console 3D map | BSD-3-Clause |
| [JSZip](https://stuk.github.io/jszip/) 3.10.1 | reading data packages | MIT (dual MIT/GPLv3) |
| [toGeoJSON](https://github.com/mapbox/togeojson) 0.16.0 | KML on the map | BSD-2-Clause |
| [qrcodejs](https://github.com/davidshimjs/qrcodejs) 1.0.0 | QR codes | MIT |
| [hls.js](https://github.com/video-dev/hls.js) 1.7.2 | console video player | Apache-2.0 |
| [MediaMTX](https://github.com/bluenviron/mediamtx) | media server: downloaded by the installer, included in the Docker image | MIT |

The bundled libraries' license texts are in
[`internal/web/static/vendor/`](internal/web/static/vendor/).
