# Changelog

What changed in each EdgeTAK release. The release workflow publishes each
version's section as its GitHub release notes, and the console's update card
shows them, so add a section here before tagging a release.

From v0.3.0, versions follow [Semantic Versioning](https://semver.org/):
new features bump the minor number, fixes the patch number, and while below
1.0, changes that need attention when upgrading bump the minor number too,
with an **Upgrading** section. Releases up to v0.2.24 bumped only the patch
number.

## v1.24.0-rc.5 (2026-12-23)

A pre-release. Also in this pre-release: everything in rc.4, rc.3, rc.2
and rc.1 below.

**Replay CoT history on the map.** Messages → CoT history has a new
**▶ Replay on map** button that plays the search results back over their
time range: devices move along their position reports, markers, shapes and
routes appear, change and disappear as they were made, edited and deleted,
and chat and alerts scroll past in a feed under the map. Items already on
the map when the range starts (made up to 7 days before) are shown from the
first frame. The search's filters apply, so you can replay one callsign, one
area or only hostiles; a delete still shows when the item it removes is in
the replay. Up to 31 days or 50,000 events at a time. It shares the player
(slider, speed, ✕ back to live) with History → Replay this period, which
replays position history, and both gain a 3600× speed. This needs CoT
history recording turned on.

## v1.24.0-rc.4 (2026-12-21)

A pre-release. Also in this pre-release: everything in rc.3, rc.2 and rc.1
below.

**Install MediaMTX from the Video page.** On a server set up without video
(`--no-video`, or a download that failed), **Install MediaMTX** downloads
the same pinned MediaMTX the installer uses, checks it, turns video on and
restarts EdgeTAK. Under the Linux installer a small root helper opens the
video ports, and the installer's later runs and updates keep the choice
until `--video` or `--no-video` is given again. **Remove MediaMTX** does the
reverse; saved feeds, external feeds and recordings are kept. On Windows,
macOS or a manual run, open the ports yourself and restart EdgeTAK if it
doesn't run as a service. In Docker, video stays an `EDGETAK_VIDEO`
setting.

**Encrypted streaming.** MediaMTX also accepts RTSPS (8322) and RTMPS
(1936) next to the plain ports, with the server's public certificate (Let's
Encrypt or your own files) when it has one, otherwise EdgeTAK's own.
Renewed certificates reach MediaMTX without a restart. In TAK ICU, turn on
**Use SSL** and set the port to 8322. If another program holds one of the
ports, only that encryption stays off and the Video page says why. The
installer, the firewall helper and the Docker files include the new ports.

**Why a stream was refused.** A refused stream now appears in the Server
log with the stream name and a plain reason, such as no login sent and no
saved feed with that stream name. Each refusal is logged at most once a
minute, and apps that are only being asked for their login aren't logged.

**A tidier Video page.** The MediaMTX card is now part of the Media server
card, Feeds come right after it, and **Publishing without a login** shows
which addresses accept a stream without a login right now, or warns that
none do yet.

**Fixed:**
- Two saved feeds could have the same stream name, which made it unclear
  who may publish to or watch it.
- `--no-video` turned video off but left its firewall ports open.
- Started with a relative data folder (`-data ./data`), EdgeTAK couldn't
  start MediaMTX. Installer and Docker setups weren't affected.

## v1.24.0-rc.3 (2026-12-17)

A pre-release. Also in this pre-release: everything in rc.2 and rc.1 below.

**Device profiles for users and devices** (Groups → Device profiles). A
profile can now go to named users (on any of their devices) and to named
devices by UID (whoever signs in on them), as well as to its groups; with
none of these it still goes to every user. The device suggestions list
devices that enrolled or are connected now. **Preview a device** picks a
user, optionally one of their devices, and enrollment or first connection,
and lists every file that device gets from every source (Data Sync
channels, plugin update server, elevation, map sources, profiles) with each
`.pref` file's settings, and can download that package. **Export** saves a
profile and its files as a zip and **Import** loads one into another
EdgeTAK: imports start turned off, groups and users the server doesn't have
are left out and listed, and a profile aimed only at missing people is
refused.

**Federation connections map.** The Federation page draws this server with
its federates around it. Arrows point from the server that connects to the
one it connects to; colour and label show the state with message counts.
Click a server to jump to its details, or to approve one that's waiting.

**Connect to a server wizard.** **Connect to a server** (Federation) now
walks through connecting to a TAK Server, another EdgeTAK, OpenTAKServer,
or a server that connects here. **Check the server** tests the federation
ports and the TAK Server web port, says in plain words why a closed port
failed, and shows the CA the federation port presents, to compare with the
other admin; only that CA is trusted, never a web port's public CA. The
last step follows the connection until it is up. For an inbound link it
turns on the listener, shows what to give the other admin, waits for the
server to try and approves it. The full form is still there as
**Advanced**, and **Edit** uses it.

**Last seen** (Users). Each user shows their last device connection or
enrollment and their last sign-in to the console or account page, with how
long ago and the address it came from.

**Setup check.** `edgetak -check` (in Docker, `docker exec edgetak edgetak
-check`) checks that EdgeTAK answers, that its ports listen and are open in
ufw or firewalld, that the public host resolves to this server, the
certificate, the clock and the disk space, and says what to fix. The
installer runs it at the end.

**RHEL, Rocky and AlmaLinux 9.** The installer and the optional features'
root helpers now work with dnf and firewalld as well as apt and ufw, and
the llama.cpp missing-library message gives the dnf package too.

**Fixed:** the installer said "closeed" when closing firewall ports.

## v1.24.0-rc.2 (2026-12-16)

A pre-release. Also in this pre-release: everything in rc.1 below.

**Changing who sees whom.** The Who sees whom diagram (Groups) can now
change it. Click an empty square to let that row see that column, or a dot
to stop it; in a person's lists, **Stop**, **Make two-way**, **Let … see
them** and **Let them see …** do the same. EdgeTAK offers the ways to do
it (who receives or sends to which group) and, because groups are shared,
lists every other link the change would make or break before you
**Apply**. Directory and event accounts, the anonymous devices and locked
groups can't be changed there, and the bridges keep their own settings.
Turning a direction on also undoes switching it off in ATAK's Channels.
Changes are recorded in the audit log.

**When a member leaves.** The ⏱ on a member in the Groups table sets the
day they leave that group, for example a visitor until Friday. They are
removed at the end of that day and the audit log records it; **No end
date** takes it off. A group's own membership length still applies when it
comes first, and the ⏱ shows whichever end comes first. Like the group
policies, it applies to local users.

## v1.24.0-rc.1 (2026-12-16)

A pre-release.

**Who sees whom** (Groups → Who sees whom). Shows who receives whose
positions, chat (direct messages too), markers and drawings: one person
sees another when the other sends to a group the first receives, and
administrators' devices follow the same rule. A table has a row and column
for each user, the anonymous devices and the bridges that are on (ATAK
mesh, Meshtastic radio, UDP CoT input, running extensions); a dot means
the row sees the column, and hovering it names the groups. **Show for** a
person (or clicking a row) lists what they receive and send to, who they
see and who sees them, through which groups, marks links that are **one
way**, and names the memberships they switched off on their device.
Disabled users are left out unless you include them. The table shows up
to 60 members; past that, choose a person.

## v1.23.0 (2026-12-16)

Everything from the v1.23.0 pre-releases, and two new features.

**Meshtastic gateway** (Settings → Meshtastic gateway). Connects a
Meshtastic LoRa radio, over Wi-Fi or Ethernet (port 4403) or USB on Linux,
and brings the people on its mesh onto the map: ATAK users with the
Meshtastic plugin (positions, GeoChat and emergencies, in the original TAK
format and the TAK v2 format of firmware 2.8 and later), and, if ticked,
radios without ATAK as markers with their channel messages as chat. Chat,
emergencies and the positions of devices connected to EdgeTAK go out over
the radio from the groups you choose, rationed to what a LoRa channel
carries. Direct messages go over the air only to a radio on the mesh. The
card shows the radio, the radios heard and the radio's log. The gateway
includes Meshtastic's TAKPacket compression dictionaries (GPL-3.0; see
`internal/meshtastic/dict/NOTICE.md`).

**Mumble voice** (Messages → Mumble voice). A Mumble voice server for
EdgeTAK's users, for Mumla on Android and Mumble on computers, installed
from the page on Debian, Ubuntu and Raspberry Pi OS. People sign in with
their EdgeTAK username and password, or in Mumla with a device's EdgeTAK
certificate; each group gets a channel only its members and admins can
enter, following group changes live. An option lets anyone in as a guest,
with any name and no password, in the top channel only. The page sets the
name, port (64738), size, voice quality and welcome message, and shows the
channels, who is connected and the server's log. Works with Mumble 1.5 and
1.3; Ubuntu 22.04's Python Ice package is broken, and the page says so.

**Removing extras.** XMPP chat, Mumble voice and ZeroTier each have a
Remove button that stops the feature, deletes EdgeTAK's data for it,
closes its ports and uninstalls its packages (keeping any that other
software still needs).

**Network page** (Overview → Network). Every connected device, sorted by
the network it connects from: name your radio networks' address ranges
and their devices are shown there. Connections that carry other devices'
positions (radio gateways, phones relaying a mesh) are shown as gateways
with those devices inside. Each device shows when it was last heard and,
on Linux, its round-trip time; **Ping** checks one device or a whole
network, and **Disconnect** closes a connection. The **Federation** switch
adds each federation partner with the people heard from it in the last
24 hours, and **Compact** suits big networks. Ping uses the system's
unprivileged ping, which Linux allows by default on systemd distributions
(`net.ipv4.ping_group_range`).

**Server log** (Server → Server log). EdgeTAK's last 5,000 log lines in
the console: errors, warnings or everything, searchable and downloadable,
with the last 24 hours' errors and warnings counted.

**Group policies** (Groups → Policies). For each group: how new members
join (in + out, in or out); **auto-join** for new users, with **Add every
user now**; **members leave** a number of days after joining, recorded in
the audit log; and **Locked**, so nobody changes its members, renames or
deletes it by hand. They apply to local users, not directory (LDAP) or
event accounts.

**Read-only administrators** (new since rc.5). Users → Role has a third
choice, **Read-only administrator**: they sign in to the admin console and
see every page, marked **Read-only**, but can't change anything. They
can't download backups (which hold the server's keys) or make connection
packages (which issue certificates), but can ping devices on the Network
page and set up two-factor login for their own account. Their devices are
an ordinary user's. The Make admin / Revoke admin button is replaced by
the Role menu.

**UDP CoT input** (new since rc.5; Settings → UDP CoT input). Receives CoT
sent to a UDP port (8087, like TAK Server's `stdudp` input), one event per
datagram as XML or TAK Protocol, from sensors, scripts and radio gateways
that can't keep a TCP connection. Choose the group it goes to and the
addresses or ranges allowed to send. It is off by default: UDP has no
login and a sender's address can be faked. Each sender is rate-limited,
and a datagram can't stand in for a connected device. The card lists the
senders, and the Network page shows what they sent in the network of the
sender's address. Open the port in the firewall (`sudo ufw allow
8087/udp`); in Docker, publish `8087:8087/udp` (commented in
`docker-compose.yml`).

**Fixes.**
- On the Groups page, the Description, Rename, Delete and remove-member (×)
  buttons did nothing.
- A translated console page could freeze when a label's translation was
  the same as the English.
- Installing or removing XMPP, Mumble or ZeroTier while another install
  was running could fail on the system's package lock.

**Upgrading.** Run the installer again (updating from the console does
this). It adds the Mumble helper and lets the helpers uninstall packages.
The service no longer uses `PrivateDevices=yes`: it allows USB serial
ports only (`DevicePolicy=closed`, `/dev/ttyUSB*` and `/dev/ttyACM*`) and
adds the `dialout` group where it exists, for the Meshtastic radio. In
Docker, pass a radio in with the commented `devices` and `group_add` lines
in `docker-compose.yml`.

## v1.23.0-rc.5 (2026-12-16)

A pre-release. Also in this pre-release: everything in rc.4, rc.3, rc.2 and
rc.1 below.

**Network page** (Overview → Network). Every connected device, sorted by the
network it connects from. Name the address ranges your radio networks use
(such as `10.20.0.0/16`) and devices connecting from them are shown in that
network; the rest are under Internet & cellular, Other local addresses or On
this server (the Meshtastic radio, the ATAK mesh bridge, extensions). A
connection that carries other devices' positions, such as a radio gateway or
a phone relaying a mesh, is shown as a gateway with those devices inside it.
Each device shows when it was last heard and, on Linux servers, its
connection's round-trip time; **Ping** sends an ICMP ping to one device or a
whole network, for checking radios, and **Disconnect** closes a connection.
The **Federation** switch adds each federation partner with the people heard
from it in the last 24 hours, and **Compact** shows devices as dots for big
networks. Ping uses the system's unprivileged ping, which Linux allows by
default on systemd distributions (`net.ipv4.ping_group_range`).

**Server log** (Server → Server log). EdgeTAK's recent log lines in the
console: errors, warnings or everything, searchable, and downloadable as a
text file, with the last 24 hours' errors and warnings counted. It keeps the
last 5,000 lines since EdgeTAK started.

**Group policies** (Groups → Policies). For each group: how new members join
(in + out, in or out); **auto-join**, so new users join it, with **Add every
user now** for the users already there; **members leave** a number of days
after joining, each removal recorded in the audit log; and **Locked**, so
nobody can change its members, rename it or delete it by hand while
auto-join and the membership length keep working. They apply to local
users; directory (LDAP) users get their groups from the directory and event
accounts from their event.

**Fixes.**
- On the Groups page, the Description, Rename, Delete and remove-member (×)
  buttons did nothing.
- A translated console page could freeze when a label's translation was the
  same as the English.

## v1.23.0-rc.4 (2026-12-16)

A pre-release. Also in this pre-release: everything in rc.3, rc.2 and rc.1
below.

**Removing XMPP chat, Mumble voice and ZeroTier.** Each now has a Remove
button. **Remove XMPP chat** stops Prosody and deletes its rooms, chat
history, shared files and settings, closes the chat ports and uninstalls
`prosody`. **Remove Mumble voice** stops the Mumble server and deletes its
channels and settings, closes the voice port and uninstalls `mumble-server`,
`python3-zeroc-ice` and `zeroc-ice-slice`. **Remove ZeroTier** (Settings)
leaves every network and uninstalls `zerotier-one`, with the package source
EdgeTAK added for it. A package that other software on the system still
needs is kept, and the page says which. Libraries the packages brought in
stay; `sudo apt autoremove` clears them. Each feature can be installed again
later.

EdgeTAK now writes Prosody's and the Mumble server's files only while the
feature is on.

**Fixes.** Installing or removing one of these while another install was
running could fail on the system's package lock; the installer's helpers now
wait for it.

**Upgrading.** Rerun the installer (updating from the console does this)
so its helpers can uninstall packages. Until then, Remove still turns the
feature off and deletes EdgeTAK's data for it.

## v1.23.0-rc.3 (2026-12-16)

A pre-release. Also in this pre-release: everything in rc.2 and rc.1 below.

**Mumble guests.** Messages → Mumble voice has a new option, **Let anyone
in as a guest, with any name and no password**, for visitors or a quick
test. Guests can't use an EdgeTAK user's name (in any letter case): that
still needs the user's password or device certificate. Guests stay in the
top channel and can't enter the group channels, and the connected list
marks them as guests. With the option on, anyone who can reach the voice
port can join and listen in the top channel. Turning it on or off restarts
the Mumble server, so connected apps reconnect.

## v1.23.0-rc.2 (2026-12-15)

A pre-release. Also in this pre-release: everything in rc.1 below.

**Mumble voice.** Messages → Mumble voice runs a Mumble voice server for
EdgeTAK's users, for the Mumla app on Android and the Mumble app on
computers. **Install the Mumble server** installs the system's
`mumble-server` and Python Ice packages through a new root helper (Debian,
Ubuntu, Raspberry Pi OS); EdgeTAK then runs the server itself, with its own
certificate, and links to it over Mumble's Ice interface on localhost.
- People sign in with their EdgeTAK username and password, or in Mumla with
  a device's EdgeTAK certificate. Disabled users and revoked certificates
  are refused, and a server password nobody is told keeps everyone else
  out: there are no guests.
- Each group gets a channel only its members, and admins, can enter.
  Channels follow the groups, group changes apply while people are
  connected, and disabling a user disconnects them.
- The page sets the server name, port (64738, TCP and UDP; opened in ufw
  or firewalld while Mumble is on), the number of people at once, voice
  quality and the welcome message, and shows the channels, who is
  connected, the server's log and its certificate fingerprint.
- Works with Mumble 1.5 (Debian 13) and 1.3 (Debian 12, Raspberry Pi OS).
  Ubuntu 22.04's Python Ice package is broken, and the page says so.

**Upgrading:** run the installer again to get the Mumble helper.

## v1.23.0-rc.1 (2026-12-10)

A pre-release.

**Meshtastic gateway.** Settings → Meshtastic gateway connects a
Meshtastic LoRa radio, over Wi-Fi or Ethernet (its address, port 4403) or
USB when EdgeTAK runs on Linux, and brings the people on its mesh onto the
map:
- ATAK users with the Meshtastic plugin: positions, GeoChat and
  emergencies, in both the original TAK format and the compressed TAK v2
  format that firmware 2.8 and later use.
- Radios without ATAK, if ticked, as markers under their radio name, with
  their channel messages in All Chat Rooms.

Going out over the radio, from the groups you choose:
- Chat, as ATAK chat and as plain Meshtastic text for the Meshtastic apps.
- Emergencies, at most once a minute each.
- The positions of devices connected to EdgeTAK, each at most every five
  minutes by default, within an overall airtime limit.
- Direct messages only when addressed to a radio on the mesh; messages
  between server users never go over the air.

The card shows the radio, its firmware, the radios heard in the last
24 hours and the radio's log, which says when a direct message wasn't
delivered. Drawings, markers and routes from the plugin, and fragmented
messages, aren't carried yet.

The gateway includes Meshtastic's TAKPacket compression dictionaries
(GPL-3.0; see `internal/meshtastic/dict/NOTICE.md`).

**Upgrading:** the installer's service no longer uses
`PrivateDevices=yes`; it allows USB serial ports only
(`DevicePolicy=closed`, `/dev/ttyUSB*` and `/dev/ttyACM*`) and adds the
`dialout` group where it exists. Run the installer again to get it. In
Docker, pass the radio in with the commented `devices` and `group_add`
lines in `docker-compose.yml`.

## v1.22.0 (2026-12-09)

Includes everything from the v1.21.0 pre-releases, which had no final
release of their own.

**MeshRelay push-to-talk.** Messages → MeshRelay runs
[MeshRelay Server](https://github.com/RyanR3/MeshRelayServer) alongside
EdgeTAK, for voice over the MeshRelay phone app. **Download MeshRelay**
fetches a pinned release (v4.17.0) and checks it against the published
SHA-256 sums. EdgeTAK then runs it and restarts it if it crashes.

EdgeTAK also links MeshRelay to itself:
- It makes a TAK user `meshrelay` in the groups you choose and enrolls
  MeshRelay with a one-time password, which is thrown away afterwards.
- It revokes that user's older certificates, so MeshRelay's own
  certificate is its only login.
- Group changes apply at once. A new dispatch callsign, or **Link again**,
  links it again.

Ports: MeshRelay's dashboard and dispatch console are on port 8770, served
with the enrollment port's certificate (Let's Encrypt when that is on).
Phones use UDP 5000. A small root helper opens both ports in ufw or
firewalld.

The page shows the one-time MeshRelay admin password, the link state and
MeshRelay's log. **Remove MeshRelay** stops it and deletes it with its
accounts and settings and its TAK user. It also closes the ports and asks
whether to delete the radio recordings.

MeshRelay runs on Linux only (64-bit Intel/AMD and ARM). In Docker,
publish 8770 and 5000/udp yourself; the lines are in docker-compose.yml,
commented out.

Backups include MeshRelay's accounts and settings, and its recordings when
recordings are backed up.

**3D map.** **3D** on the console map tilts it over the terrain, with the
chosen base map and live devices on it.
- The terrain comes from the server's own DTED (Data → Elevation), so it
  works with no internet; places without tiles are at sea level.
- **Public (internet)** uses AWS Terrain Tiles for areas with no DTED.
- Height can be exaggerated up to 3×, and hillshade turned on or off.
- Other layers, history and drawing stay on the flat map.

**Show password.** Every password or API key box in the console has an eye
button to show what you typed.

**Fixes.**
- In Spanish, French, German and Italian, choosing a base map from the
  map's list, a built-in map under Map sources, or a report filter didn't
  work.

**Upgrading.** The systemd unit gains `SystemCallErrorNumber=EPERM`, so a
system call the sandbox blocks fails with an error instead of killing the
process. The installer applies this when the server updates.

## v1.22.0-rc.2 (2026-12-09)

**Remove MeshRelay.** Messages → MeshRelay has a **Remove MeshRelay**
button. It stops MeshRelay; deletes its program, its dashboard accounts and
settings; deletes the TAK user EdgeTAK made for it (revoking its
certificate); closes the firewall ports it opened; and asks whether to
delete its radio recordings too. Afterwards it can be downloaded and set up
again. Closing the ports needs the updated firewall helper, which the
installer puts in place when the server updates.

Help now says to reload MeshRelay's dashboard after changing its first
password: until then MeshRelay doesn't load its QR code library, so making
a person there fails with "QRCode is not defined".

A pre-release. Also in this pre-release: everything in rc.1 below.

## v1.22.0-rc.1 (2026-12-08)

**MeshRelay push-to-talk.** Messages → MeshRelay runs
[MeshRelay Server](https://github.com/RyanR3/MeshRelayServer) alongside
EdgeTAK, for voice over the MeshRelay phone app. **Download MeshRelay**
fetches a pinned release (v4.17.0) from its GitHub releases and checks it
against the published SHA-256 sums; EdgeTAK then starts it, restarts it if
it crashes, and links it to itself. It makes a TAK user `meshrelay` in the
groups you choose, enrolls MeshRelay with a one-time password that is thrown
away afterwards, and revokes that user's older certificates, so MeshRelay's
own certificate is its only login. Changing the groups applies at once; a
new dispatch callsign or **Link again** re-links. MeshRelay's dashboard and
dispatch console are served on port 8770 with the enrollment port's
certificate (Let's Encrypt when that is on); phones use UDP 5000. A small
root helper opens both ports in ufw or firewalld. The page shows the
one-time MeshRelay admin password, the link state and MeshRelay's log.
Linux only (64-bit Intel/AMD and ARM); in Docker, publish 8770 and 5000/udp
yourself (the lines are in docker-compose.yml, commented out).

Backups include MeshRelay's accounts and settings; its radio recordings
follow the recordings option. The program itself is downloaded again
rather than backed up.

The systemd unit gains `SystemCallErrorNumber=EPERM`, so a system call the
sandbox blocks fails with an error instead of killing the process
(MeshRelay's speech-to-text lowers its own priority). It reaches existing
servers when they update.

A pre-release. Also in this pre-release: everything in v1.21.0-rc.2 and
rc.1 below.

## v1.21.0-rc.2 (2026-12-08)

**Show password in the console.** The password box under People → Users →
Add user, and every other password or API key box in the console, has an
eye button to show what you typed and hide it again, as the sign-in and
account pages already did.

A pre-release. Also in this pre-release: everything in rc.1 below.

## v1.21.0-rc.1 (2026-12-06)

**3D map.** **3D** on the console map tilts it over the terrain, with the
chosen base map and live devices on it. The terrain is drawn from the
server's own DTED (Data → Elevation), so it works with no internet; places
without tiles are at sea level. **Public (internet)** uses AWS Terrain Tiles
instead, for areas with no DTED loaded. Height can be exaggerated up to 3×,
and hillshade turned on or off. Other layers, history and drawing stay on
the flat map. The 3D library (MapLibre GL) loads only when 3D is first
opened.

**Fixes.** In Spanish, French, German and Italian, choosing a base map from
the map's list, a built-in map under Map sources, or a report filter didn't
work, because the translated name was taken for the map's own name.

A pre-release.

## v1.20.0 (2026-12-03)

**AI.** Server → AI connects a language model: Claude (with an Anthropic
API key), any server with an OpenAI-style API on your own network (Ollama,
llama.cpp, LM Studio), or a **local model on this server**, which EdgeTAK
runs itself with llama.cpp so nothing leaves the server. It writes
plain-language **situation summaries** of the last hour to 48 hours (also
on a schedule, sent to webhooks), and a **chat bot** contact answers
GeoChat questions such as "who's closest to me?" or "any open MEDEVACs?",
seeing only what the asking user's groups can see. A local model won't
start if it doesn't fit in the free memory and isn't restarted by itself
after a crash, so it can't freeze a small server.

**Remember me.** The sign-in page has a **Remember me** box that keeps that
browser signed in for 30 days, through restarts and updates.

**Plugins.** Data → Plugins shows one compact row per plugin or app with
all its builds. **Offer only this build** holds devices on a chosen build
(ATAK 5.7.0.18 while 5.8 is also uploaded, say), and the optional **Let
devices choose an ATAK version** setting serves update server 2.0's
`repositories.inf`, so ATAK's **Check Versions** button can list the ATAK
versions your plugins are built for.

**Security fixes.** From a review of the server's code:

- Missions can no longer be used to see another group's devices or files:
  a user can only add a map item or file they can already see, and a map
  item in a mission can only be changed by events sent within the
  mission's groups or by someone who may edit the mission. Before, any
  connection, including anonymous plain TCP, could replace one.
- A device can't take over the UID of a device another user is connected
  with, and mission traffic and roles go only to the user who subscribed
  with a UID.
- A CoT message with anything after its event is refused, so a second
  event can't slip past the server's checks (emergencies, geofences, logs,
  mission permissions).
- Streaming connections can't run the server out of memory: a message's
  claimed size isn't reserved before it arrives, a client that falls
  behind is sent fewer large events, and connections are limited to 200
  from one address and 5,000 in all.
- Admin API requests signed in with a client certificate or a password
  must now send the console's `X-EdgeTAK` header or a JSON body when they
  POST, so another website can't make an admin's browser act with an
  installed certificate. Scripts that POST forms with a password or
  certificate need to add `X-EdgeTAK: 1`; API keys are unaffected.
- Behind remote access (FRP), EdgeTAK now sees each client's real address
  (frpc sends it with the PROXY protocol), so login protection and address
  rules work for remote clients, who all looked like this machine before.
- Federation: servers that aren't approved are turned away before anything
  they send is read, the list waiting for approval is capped, federated
  mission messages only reach missions in their groups, and **map remote
  groups** only maps to groups that exist here, never the anonymous group.
- Report attachments and mission downloads can't exhaust memory: an
  attachment is capped at 100 MB and mission archives are streamed, with
  file names cleaned of path separators.
- TAK API responses opened in a browser can't run script on the console's
  address.

## v1.20.0-rc.3 (2026-11-30)

**A local model can't freeze the server any more.** On a small server, a
model that didn't fit in memory could make the system swap until nothing
responded, and rc.2 started it again on every boot. Now EdgeTAK won't start
a model that doesn't fit in the free memory (on Linux; the page says how
much it needs and how much is free), stops it as soon as llama.cpp reports
it doesn't fit, makes it the first thing the system stops if memory runs
out anyway, and doesn't retry after running out of memory until you press
**Try again**. If EdgeTAK or the server stopped while the model was running
(a crash, a freeze, a power cut), the model isn't started again by itself;
normal restarts and updates aren't affected. On four CPU cores or fewer the
model uses half of them, the installer adds `libgomp1`, which llama.cpp
needs, and the page's "fits" / "too big" labels use the same estimate as
the server and follow the context size you choose.

**Choose which build devices are offered.** ATAK lists only one build of
each plugin or app, and EdgeTAK offers the newest one a device can use. To
hold devices on another build (ATAK 5.7.0.18 while 5.8 is also uploaded,
say), open its row on Data → Plugins and press **Offer only this build**;
**Offer the newest build** goes back. A newer upload for the same ATAK
version takes over the choice. An APK set to **Treat as app** is now picked
by its version number alone, not by the ATAK version it declares.

**Update server 2.0 (optional).** A new setting on Data → Plugins, **Let
devices choose an ATAK version**, serves `repositories.inf` like TAK Server
and OpenTAKServer do: the **Check Versions** button in ATAK's Plugins
screen then lists the ATAK versions your plugins are built for, and a
device can pick one at or above its own to see its builds, for example
ATAK 5.8 and its plugins before upgrading. It's off by default, and each
device gets the list for its own version as before.

A pre-release. Also in this pre-release: everything in rc.2 below.

## v1.20.0-rc.2 (2026-11-29)

**A local model on this server.** Server → AI has a new provider, **Local
model on this server**: EdgeTAK downloads llama.cpp's ready-made
`llama-server` (about 20 MB, checked against its published checksum), keeps
GGUF models you upload or download from a link (Hugging Face links work;
three small models are suggested), and runs the one you choose on
127.0.0.1 behind a random key. Nothing leaves the server. A warning on the
page explains the cost first: the model takes about its file's size in
memory while it's on and every CPU core but one while it answers, so
EdgeTAK can slow down, and if memory runs out the system may stop the model
or EdgeTAK. Each model shows whether it fits this server's memory, uploads
and downloads keep 2 GB of disk free, turning it on asks for confirmation,
and if llama.cpp keeps stopping EdgeTAK stops retrying and says why in plain
words (for example `sudo apt install libgomp1`). Summaries are shortened to
fit the model. llama.cpp's builds need 64-bit Linux with a recent glibc
(Debian 13, Raspberry Pi OS 13 or Ubuntu 24.04 on ARM64; Debian 12 or newer
on x64), Windows or macOS; not 32-bit Raspberry Pi OS or the Docker image.

**Remember me.** The sign-in page has a **Remember me** box: that browser
stays signed in for 30 days, even when EdgeTAK restarts or updates
(sign-ins used to end with every restart). Only a hash of the cookie is
saved. Signing out, changing your password, or an admin disabling or
deleting the user ends remembered sign-ins.

**Easier plugin list.** Data → Plugins shows one compact row per plugin or
app with all its builds (versions, ATAK versions, total size); click a row
for each build's details and buttons. Sort by name, upload date, number of
builds or size, expand or collapse all, and the search bar stays in view as
you scroll.

A pre-release. Also in this pre-release: everything in rc.1 below.

## v1.20.0-rc.1 (2026-11-29)

**AI.** Server → AI connects a language model: Claude (with an Anthropic
API key) or any server with an OpenAI-style API on your own network, such
as Ollama, llama.cpp or LM Studio. Nothing is sent to a model until you
choose one; with Claude, the records a summary or answer needs (callsigns,
positions, chat, MEDEVAC requests) go to Anthropic.

**Situation summaries.** A plain-language summary of the last hour to 48
hours for a shift handover or after-action review: devices connected and
offline, emergencies, MEDEVAC requests, field reports, map events,
movements and chat (with CoT history and the chat log on), written in the
console's language. Summaries can also be written every 1 to 24 hours and
sent to webhooks with the new **AI summaries** alert ticked.

**Chat bot.** A contact on devices' maps that users message in GeoChat:
"who's closest to me?", "where is BRAVO-2?", "any open MEDEVACs?". It
looks up connected devices (distance and bearing from the person asking,
MGRS), emergencies, MEDEVAC requests and recent activity, seeing only what
the asking user's groups can see, and can't send messages to others or
change anything. Choose which groups see it and how many questions each
user may ask an hour; the page lists recent questions and answers.

A pre-release.

## v1.19.0 (2026-11-28)

**Share map.** Data → Share map makes a link to a live, read-only map for
someone without a TAK app: an incident commander, a partner agency,
family. It opens in any browser with no account, shows the chosen groups'
devices (callsigns and positions, or only dots) updated every 5 seconds,
and ends after the time you choose (1 hour to 30 days) or when you delete
it. The list shows how often each link was opened. Links use the
enrollment port, so with Let's Encrypt on they open without a warning.

**Elevation.** Data → Elevation keeps DTED tiles (.dt0, .dt1, .dt2, or
zips of them such as tak.gov's hemisphere downloads) for ATAK's line of
sight, height above ground and terrain tools. ATAK's automatic elevation
downloads, normally from tak.gov, can come from EdgeTAK instead (device
profiles point devices at it; needs Let's Encrypt, as ATAK only trusts the
phone's own CAs for them), and higher-resolution tiles go to chosen groups
as a data package ATAK imports as elevation. Backups include tiles with
the offline maps option.

**Mission templates.** Save a mission as a template (its settings, groups,
roles, files and map items) and make new missions from it on the Missions
page. Each new mission gets its own copies of the map items, with routes
still linked to their points, and can invite the devices in its groups
straight away.

**MEDEVAC board.** Overview → MEDEVAC lists the 9-line MEDEVAC requests
ATAK users send with MedLine, with every line decoded, the pick-up site in
MGRS, each patient's ZMIST and the remarks. Track each request's status
(requested, acknowledged, en route, complete, cancelled); active requests
show on the map's MEDEVAC layer and as a count on the tab, and each new
request raises a new MEDEVAC webhook alert.

**Plugin updates from tak.gov.** With a tak.gov account linked (Data →
Plugins), the Dashboard lists plugins tak.gov has newer versions of, with
the version on this server and on tak.gov. EdgeTAK checks once a day and on
**Check now**; **Update** (or **Update all**) downloads the new version,
checks it against tak.gov's hash and adds it to the update server, and a
dot on the Dashboard tab shows updates are waiting. By default each plugin
is checked against tak.gov's list for the ATAK version it was built for;
**Check against ATAK** can instead name the ATAK version and product (CIV,
MIL, GOV) your devices run, and then a plugin built for another ATAK
version or product is offered tak.gov's build for yours. The card says
what each check read, including when tak.gov lists no plugins for the
linked account.

**Fixes.** Group names that are English words (a group called "Search")
were translated in group pickers and pills; they're shown as written now.

## v1.19.0-rc.3 (2026-11-28)

**Fixed:** checking plugin updates against ATAK MIL or GOV found nothing
new for plugins built as CIV. A MIL or GOV build tak.gov lists is now
offered when its file differs from the one on the update server (builds
are matched by tak.gov's hash, since a CIV and a MIL build can share a
version). The card also says what each check read, for example "Compared
4 of this server's APKs with tak.gov's list for ATAK MIL 5.6.0 (23
plugins)", or that tak.gov lists no plugins there for the linked account,
and no longer says "up to date" after an empty list. A pre-release.

Also in this pre-release: everything in rc.2 and rc.1 below.

## v1.19.0-rc.2 (2026-11-28)

**Plugin updates from tak.gov.** With a tak.gov account linked (Data →
Plugins), the Dashboard lists plugins tak.gov has newer versions of, with
the version on this server and on tak.gov. EdgeTAK checks once a day and on
**Check now**; **Update** (or **Update all**) downloads the new version,
checks it against tak.gov's hash and adds it to the update server, and a
dot on the Dashboard tab shows updates are waiting. By default each plugin
is checked against tak.gov's list for the ATAK version it was built for;
**Check against ATAK** can instead name the ATAK version and product (CIV,
MIL, GOV) your devices run, and a plugin built for another ATAK version is
then offered tak.gov's build for yours.

Also in this pre-release: everything in rc.1 below.

## v1.19.0-rc.1 (2026-11-27)

**Share map.** Data → Share map makes a link to a live, read-only map for
someone without a TAK app: an incident commander, a partner agency,
family. It opens in any browser with no account, shows the chosen groups'
devices (callsigns and positions, or only dots) updated every 5 seconds,
and ends after the time you choose (1 hour to 30 days) or when you delete
it. The list shows how often each link was opened. Links use the
enrollment port, so with Let's Encrypt on they open without a warning.

**Elevation.** Data → Elevation keeps DTED tiles (.dt0, .dt1, .dt2, or
zips of them such as tak.gov's hemisphere downloads) for ATAK's line of
sight, height above ground and terrain tools. ATAK's automatic elevation
downloads, normally from tak.gov, can come from EdgeTAK instead (device
profiles point devices at it; needs Let's Encrypt, as ATAK only trusts the
phone's own CAs for them), and higher-resolution tiles go to chosen groups
as a data package ATAK imports as elevation. Backups include tiles with
the offline maps option.

**Mission templates.** Save a mission as a template (its settings, groups,
roles, files and map items) and make new missions from it on the Missions
page. Each new mission gets its own copies of the map items, with routes
still linked to their points, and can invite the devices in its groups
straight away.

**MEDEVAC board.** Overview → MEDEVAC lists the 9-line MEDEVAC requests
ATAK users send with MedLine, with every line decoded, the pick-up site in
MGRS, each patient's ZMIST and the remarks. Track each request's status
(requested, acknowledged, en route, complete, cancelled); active requests
show on the map's MEDEVAC layer and as a count on the tab, and each new
request raises a new MEDEVAC webhook alert.

**Fixes.** Group names that are English words (a group called "Search")
were translated in group pickers and pills; they're shown as written now.

## v1.18.0 (2026-11-26)

**XMPP chat for TAK Chat.** Messages → XMPP chat installs Prosody (on
Debian, Ubuntu and Raspberry Pi OS) and runs it as an XMPP chat server for
the TAK Chat plugin and other XMPP apps: one-to-one and group chat with
photos and files, and message history on the server. EdgeTAK's
certificate means devices already trust it, and members of a user's groups
are their contacts. Rooms made on the page are permanent and can be
limited to groups. The page sets the domain, ports (5222 for chat, 5281
for files), the file size limit and how long files and messages are kept,
and shows who is online and Prosody's log. Not available in the Docker
image.

**Signing in.** In TAK Chat, turn on *Use TAK Server Credentials* and *Use
TAK Server TrustStore*: TAK Chat reuses the username and password ATAK
keeps for EdgeTAK, or, on a phone set up from a quick-connect QR code, the
code. A code that set up a device signs its user in to chat (only chat)
and stays in the QR code list until an admin deletes it. Other XMPP apps
can sign in with the device's EdgeTAK certificate. EdgeTAK's sign-in rules
apply, including LDAP and login protection; revoked certificates are
refused and disabled users are disconnected.

## v1.18.0-rc.3 (2026-11-26)

**TAK Chat on phones set up from a QR code.** TAK Chat's *Use TAK Server
Credentials* signs in with the username and password ATAK keeps for
EdgeTAK, and a quick-connect QR code leaves ATAK with the code as that
password. XMPP chat now accepts a QR code that has set up one of the
user's devices (for chat only), so those phones connect without typing a
password. Such codes now stay in the QR code list until an admin deletes
them; deleting one ends that chat sign-in, and the phone's connection to
EdgeTAK keeps working. Phones enrolled with a username and password
already worked. (Certificate sign-in, added in rc.2, isn't what TAK Chat
uses; other XMPP apps can.)

## v1.18.0-rc.2 (2026-11-26)

**Fix: TAK Chat stayed on "Waiting to connect" with Use TAK Server
Credentials.** With that setting TAK Chat signs in with the device's
EdgeTAK certificate rather than a password, which Prosody didn't offer, so
TAK Chat gave up after connecting. XMPP chat now accepts the device
certificate: EdgeTAK checks it as it does on the streaming port (signed by
its CA, not revoked, an enabled user). Typing the username and password
into TAK Chat keeps working.

## v1.18.0-rc.1 (2026-11-26)

**XMPP chat for TAK Chat.** Messages → XMPP chat installs Prosody (on
Debian, Ubuntu and Raspberry Pi OS) and runs it as an XMPP chat server for
the TAK Chat plugin and other XMPP apps: one-to-one and group chat with
photos and files, and message history on the server. People sign in with
their EdgeTAK username (in lower case) and password, and EdgeTAK's sign-in
rules apply, including LDAP and login protection; disabled users are
disconnected. Members of their groups are their contacts, and EdgeTAK's
certificate means devices already trust the server. Rooms made on the page
are permanent and can be limited to groups. The page sets the domain,
ports (5222 for chat, 5281 for files), the file size limit and how long
files and messages are kept, and shows who is online and Prosody's log. In
TAK Chat, turn on *Use TAK Server Credentials* and *Use TAK Server
TrustStore*. Not available in the Docker image.

## v1.17.0 (2026-11-26)

**Reports page.** Data → Reports lists every report from the ATAK Reports
plugin: search, filter by type and status, and open one to see what was
filled in, its photos and other attachments. Show a report on the map
(there's a Reports layer too), download its zip, or delete it.

**CoT history search.** Messages → CoT history records every event that
passes through EdgeTAK (markers, shapes, routes, chat, alerts, video and
deletions, from devices, federated servers, the mesh bridge and
extensions) for the number of days you choose (7 by default). It's off
until you tick *Record events*. Devices' own position reports are kept
about once a minute, and ADS-B and AIS feed tracks aren't recorded. Search
by text, type or type prefix, time, and the area on the map; see each
event's XML; plot the results on the map; and export them as CSV, KML,
JSON or an ATAK data package with the last version of each marker, shape
and route. Backups include it when *Position and CoT history* is ticked.

**Prometheus metrics.** `/metrics` on the console port reports connected
clients, CoT traffic, users, certificates, data packages, missions,
reports, open alerts, federation, history sizes, and EdgeTAK's and the
machine's CPU, memory and disk, for Prometheus and Grafana. Scraping needs
an administrator's API key (read-only is enough); Server → API keys has a
ready scrape job and the CA certificate to download.

## v1.16.1 (2026-11-25)

**Fix: quitting ATAK raised a lost contact alert.** Quitting ATAK can reset
its connection instead of closing it, and EdgeTAK took the reset for lost
contact. A reset now counts as signing off, like turning the connection
off. A phone that loses its network goes silent rather than resetting, so
that still raises the alert after the grace period. To turn lost contact
alerts off altogether, untick *Alert when contact is lost* under
Settings → Lost contact alerts.

## v1.16.0 (2026-11-25)

**ATAK Reports plugin.** EdgeTAK now has the report API the Reports plugin
uses on TAK Server (CITRAP). Reports uploaded from the plugin, with their
attachments, are kept on the server, and the plugin can search them by
keyword, map area, time, type and callsign, download, update, add
attachments and delete. Reports are shared with the uploader's groups.

**Find a plugin.** The plugins and apps on **Data → Plugins** have a filter
row: search by name, package, description or version, show only plugins or
only apps, and pick the ATAK version they're built for.

**ATAK 5.9.** **Plugins from tak.gov** can show the plugins tak.gov publishes
for ATAK 5.9.0.

**No more 404 when updating a plugin.** When you add a newer build of a
plugin, the build it replaces stays downloadable for 7 days, so devices that
haven't synced their plugin list since still get it.

## v1.16.0-rc.4 (2026-11-25)

**ATAK Reports plugin.** EdgeTAK now has the report API the Reports plugin
uses on TAK Server (CITRAP). Reports uploaded from the plugin, with their
attachments, are kept on the server, and the plugin can search them by
keyword, map area, time, type and callsign, download, update, add
attachments and delete. Reports are shared with the uploader's groups.

## v1.16.0-rc.3 (2026-11-24)

**No more 404 when updating a plugin.** When you add a newer build of a
plugin, the build it replaces stays downloadable for 7 days. ATAK keeps the
plugin list it last fetched, so until it syncs again it asks for the old
build, which used to give a 404.

## v1.16.0-rc.2 (2026-11-24)

**ATAK 5.9.** **Plugins from tak.gov** can show the plugins tak.gov publishes
for ATAK 5.9.0.

## v1.16.0-rc.1 (2026-11-24)

**Find a plugin.** The plugins and apps on **Data → Plugins** have a filter
row: search by name, package, description or version, show only plugins or
only apps, and pick the ATAK version they're built for. A count shows how many
match.

## v1.15.0 (2026-11-23)

**TerraTAK.** EdgeTAK can run [TerraTAK](https://tak.gov/products/terratak),
the TAK Product Center's tile server, next to it. TerraTAK makes map tilesets
from your own imagery (GeoTIFF, NITF, CADRG, MrSID), terrain (DTED, SRTM) and
vector data (KML, GeoPackage, Shapefile, OpenStreetMap). It comes as a
container image from tak.gov, which EdgeTAK doesn't redistribute: you load
the one you downloaded.

- **Setting it up:** on the new **Data → TerraTAK** page, **Install Docker**
  (if the server doesn't have it), then upload the image. Or install with
  `--terratak terratak-<version>-<arch>.tar`; without Docker, the installer
  asks whether to install it (`--install-docker` installs it without asking).
  `--no-terratak` removes TerraTAK; its tilesets are kept.
- **Using it:** TerraTAK has no login of its own, so it only listens on
  localhost. EdgeTAK serves its app on port **8447** to signed-in
  administrators (**Open TerraTAK**).
- **Devices:** tick **as an ATAK map source** next to an imagery tileset, and
  devices get it in their device profile, like offline maps, loading the tiles
  from this server with their certificate. **Show on map** shows it on the
  console map.
- **Docker:** run TerraTAK as a second container and set
  `EDGETAK_TERRATAK_URL` (see `docker-compose.yml`).

**A tidier console.** Tables fit beside the map, the stat tiles sit on one
row, your account has its own button in the header, and long Settings pages
have jump links at the top.

## v1.15.0-rc.1 (2026-11-23)

**TerraTAK.** EdgeTAK can run [TerraTAK](https://tak.gov/products/terratak),
the TAK Product Center's tile server, next to it. TerraTAK makes map tilesets
from your own imagery (GeoTIFF, NITF, CADRG, MrSID), terrain (DTED, SRTM) and
vector data (KML, GeoPackage, Shapefile, OpenStreetMap). It comes as a
container image from tak.gov, which EdgeTAK doesn't redistribute: you load
the one you downloaded.

- **Setting it up:** on the new **Data → TerraTAK** page, **Install Docker**
  (if the server doesn't have it), then upload the image. Or install with
  `--terratak terratak-<version>-<arch>.tar`; without Docker, the installer
  asks whether to install it (`--install-docker` installs it without asking).
  `--no-terratak` removes TerraTAK; its tilesets are kept.
- **Using it:** TerraTAK has no login of its own, so it only listens on
  localhost. EdgeTAK serves its app on port **8447** to signed-in
  administrators (**Open TerraTAK**).
- **Devices:** tick **as an ATAK map source** next to an imagery tileset, and
  devices get it in their device profile, like offline maps, loading the tiles
  from this server with their certificate. **Show on map** shows it on the
  console map.
- **Docker:** run TerraTAK as a second container and set
  `EDGETAK_TERRATAK_URL` (see `docker-compose.yml`).

Also in this release: the tidier console from v1.14.2-rc.1 (tables that fit
beside the map, one-row stat tiles, the account button, Settings jump links).

## v1.14.2-rc.1 (2026-11-23)

A tidier console.

- **Tables fit beside the map.** Users, Groups, Certificates and the other
  tables no longer scroll sideways with their buttons cut off: longer text
  wraps in its cell, row buttons wrap onto a second line, and short values
  such as dates and states stay on one line.
- **Stat tiles in one row.** The Dashboard and Certificates tiles fit in a
  single row instead of wrapping to a half-empty second one.
- **Account button.** The header shows your username as one button to your
  account page, in place of "My account" next to a separate name.
- **Settings jump links.** A row of links at the top of Settings goes to
  each of its sections.

## v1.14.1 (2026-11-04)

**Fixed:** TAKX set up from a connection package couldn't load contacts,
groups or missions ("Failed to query Contact List"). It asks for a sign-in
token without a password; EdgeTAK now gives it one for the user its client
certificate belongs to. Such requests no longer count as failed sign-ins,
which could have blocked TAKX's address.

## v1.14.1-rc.1 (2026-11-04)

The first release candidate for v1.14.1: TAKX with a connection package
loads contacts, groups and missions. A pre-release.

## v1.14.0 (2026-11-02)

**Show password.** Password boxes on the sign-in page, the account page
(change password, confirm) and the sign-up page have an eye button that
shows the password as typed, and hides it again.

## v1.13.0 (2026-11-02)

**Let's Encrypt from the console.** A **Let's Encrypt** card on the
Settings page turns the public certificate on or off after install, as the
installer's `--letsencrypt` does. Enter the domain (and optionally an email
address); EdgeTAK checks that the domain resolves and that it can open port
80, saves the setting and restarts. The domain becomes the server's public
host. The card shows whether the certificate is being requested, who issued
it and when it expires.

**API keys.** An **API keys** page under Server makes tokens for scripts
and automations to use the REST API, sent as `Authorization: Bearer etk_…`
over HTTPS. Each key acts as a user you choose, without their password or
two-factor login; it can be read-only and can expire. The key is shown once
and only its hash is kept. The list shows when and from where each key was
last used, and the audit log names the key behind each change. Keys stop
working when deleted, when they expire, or when their user is deleted or
disabled. Only an administrator signed in to the console can make one.

**Fixed:** on the Plugins page, the **Add** button for each tak.gov plugin
is under its name, with its version and size, so the list fits beside the
map without scrolling sideways. Its **Product** is a MIL, CIV or GOV
dropdown instead of a box to type in.

## v1.13.0-rc.3 (2026-10-29)

API keys: an **API keys** page under Server makes tokens for scripts and
automations to use the REST API. A pre-release.

## v1.13.0-rc.2 (2026-10-29)

The tak.gov plugin list's **Product** is a MIL, CIV or GOV dropdown instead
of a box to type in. A pre-release.

## v1.13.0-rc.1 (2026-10-29)

The first release candidate for v1.13.0: Let's Encrypt from the console,
and the tak.gov plugin list fitting beside the map. A pre-release.

## v1.12.0 (2026-10-27)

**Mesh bridge.** A **Mesh bridge** card on the Settings page connects
ATAK's mesh to EdgeTAK. The mesh is devices sharing positions and chat over
multicast, on Wi-Fi or MANET radios, without a server. With the bridge on,
radio teams and server users see each other.

- **Setup:** choose the network interfaces, the group that mesh traffic
  goes to, the groups sent back, and what to send (positions, chat,
  emergencies, drawings). Positions are rate-limited, and the total is
  capped, for slow radios.
- **Formats:** it reads XML and TAK Protocol. It sends TAK Protocol, or
  XML while a device that only reads XML is about, as ATAK does.
- **No loops:** nothing it brings in goes back out, and its own datagrams
  are dropped when heard back. Devices on both the mesh and the server
  aren't doubled.
- **Late joiners:** devices joining the server later get the mesh devices'
  latest positions.
- **Direct chat:** radios can send direct chat to server users. The bridge
  receives it on port 4242 and delivers it to that user only.
- **Status:** the card shows the interfaces, traffic each way, and the
  devices heard lately.

**Data package groups.** Choose which groups a data package is for. On
the Data Packages page, **Groups** on each package changes them, and the
upload form has **Available to** to choose them when uploading (none
chosen keeps the uploader's groups, as before). Devices that already
downloaded a package keep their copy. A package's buttons are now under
its name, so the list fits beside the map.

**German and Italian.** The console, the account, sign-in and sign-up
pages and Help are also in German and Italian. They are picked from the
browser's language, or from the language menu (DE, IT).

**Enrollment closer to other TAK servers.** While looking into TROP (an
iOS TAK client that enrolls but doesn't connect yet), EdgeTAK's enrollment
now matches TAK Server, OpenTAKServer and FreeTAKServer more closely:

- The certificate settings reply (`tls/config`) carries only the name
  entries, without the certificate validity, which no client reads.
- Device certificates list the user name first in the subject, and carry
  basic constraints and a key identifier.

**Fixed: TAK Aware enrollment.** iOS clients are now recognised by Apple's
networking stack (CFNetwork, Darwin) as well as by name, so TAK Aware gets
the CA twice (`ca0` and `ca1`) as iTAK does. iOS clients get the
certificates in 64-character lines again, as OpenTAKServer sends them:
TAK Aware rejects one long line.

**Fixed: ATAK enrollment.** ATAK and WinTAK get the XML reply they ask
for again. Their enrollment sends no User-Agent, like TROP, and got the
JSON meant for TROP, so they showed "TAK Server registration failed".

**Fixed:** on the Plugins page, the buttons for each plugin (Treat as
app or plugin, Change icon, Download, Delete) are under its name, so the
list fits beside the map without scrolling sideways.

## v1.12.0-rc.7 (2026-10-27)

The seventh release candidate for v1.12.0: fixes ATAK enrollment ("TAK
Server registration failed"), and ATAK can enroll on 8443 again. A
pre-release.

## v1.12.0-rc.6 (2026-10-27)

The sixth release candidate for v1.12.0: choosing which groups a data
package is for. A pre-release.

## v1.12.0-rc.5 (2026-10-27)

The fifth release candidate for v1.12.0: enrollment replies and device
certificates laid out as FreeTAKServer's, for TROP. A pre-release.

## v1.12.0-rc.4 (2026-10-27)

The fourth release candidate for v1.12.0: TROP and TAK Aware enrollment
fixes. A pre-release.

## v1.12.0-rc.3 (2026-10-26)

The third release candidate for v1.12.0: German and Italian. A
pre-release.

## v1.12.0-rc.2 (2026-10-26)

The second release candidate for v1.12.0: the Plugins page fits beside
the map. A pre-release.

## v1.12.0-rc.1 (2026-10-26)

A release candidate for v1.12.0 (above), to try the mesh bridge with ATAK
devices and radios. A pre-release: servers only get it with **Include
pre-releases** ticked on the update card.

## v1.11.0 (2026-10-26)

**Extensions: server plugins.** A new **Extensions** page (Server section)
installs and runs server plugins. They add features to EdgeTAK without
changing it: tracker and radio bridges, exports, integrations. An extension
is a program in any language, uploaded as a zip with a `plugin.json`.

- EdgeTAK runs each extension, restarts it if it stops, and shows its
  state, CoT counts and log. Updating keeps the extension's data, and
  backups include extensions.
- Extensions use a local API with a token made for each run:
  - receive the CoT of the groups the admin gives them, as a stream;
  - send CoT to those groups;
  - read groups, connected devices, missions and position history.

  Each needs its permission in `plugin.json`, shown to the admin before the
  extension is started.
- Positions an extension sends (trackers, aircraft, radios) are replayed to
  devices that connect later.
- An extension can send each event to some of its groups (each tracker to
  its team, say). A delete event takes an item off the map, and out of the
  replay, in the groups it is sent to.
- An extension can serve a page, which the console shows behind the admin
  login, for its settings.
- The guide is [docs/extensions.md](docs/extensions.md).
- Templates to start from are in
  [Python](examples/extensions/template-python) and
  [Go](examples/extensions/template-go). Each has an API client, a
  settings page, and a script that packages the extension and installs it
  on a server in one command.
- The [Hello example](examples/extensions/hello) is in Python.

## v1.11.0-rc.2 (2026-10-26)

The second release candidate for v1.11.0. Extensions can send to some of
their groups, and delete events update the replay. A pre-release.

## v1.11.0-rc.1 (2026-10-26)

A release candidate for v1.11.0 (above), to try extensions. A
pre-release: servers only get it with **Include pre-releases** ticked on
the update card.

## v1.10.0 (2026-10-25)

**Your own logo.** A **Logo** card on the Settings page puts your
organization's logo in place of the ◆ mark in the console, on the sign-in,
sign-up and account pages and on printed QR sheets, and makes the browser
tab and installed-app icons from it.

- Upload a PNG, JPEG or WebP image up to 5 MB. EdgeTAK stores it as a PNG
  (scaled to 512 pixels at most), so the file it serves is always a plain
  image.
- The square icons put a dark logo on white and a light one on dark where
  iOS and Android need a solid background.
- **Remove** brings back the default. Backups keep the logo, and changes are
  in the audit log.

## v1.10.0-rc.1 (2026-10-25)

A release candidate for v1.10.0 (above), to try a custom logo. A
pre-release: servers only get it with **Include pre-releases** ticked on
the update card.

## v1.9.0 (2026-10-25)

**Remote access through FRP.** A **Remote access (FRP)** card on the
Settings page makes a server behind a router or a mobile connection
reachable from anywhere, without opening ports: EdgeTAK runs the FRP client
(frpc), which connects out to an FRP server (frps) on a VPS or a relay
service that forwards its ports back. Devices connect to the FRP server's
address and need nothing extra.

- Paste or load an `frpc.toml`, or start from a template forwarding
  EdgeTAK's device ports; frpc checks it before it's saved. It's never shown
  again (it holds the FRP server's token).
- **Connect** downloads frpc v0.71.1 from FRP's GitHub release, checked
  against SHA-256 checksums pinned in EdgeTAK, and keeps it running, across
  restarts too.
- The card shows the connection to the FRP server, each forwarded port as
  open or failed with the reason, and frpc's log. **Use for devices** points
  packages and QR codes at the FRP server, and **Restart EdgeTAK** adds its
  address to the server certificate.
- Backups keep the config, not frpc (downloaded again).

**Spanish and French.** The console, the account, sign-in and sign-up pages
and Help are translated into Spanish and French, including the server's
messages they show (audit actions, certificate and health notices, errors).
The language follows the browser; a language menu in the top bar (and at
the foot of the sign-in pages) changes it. Untranslated text stays in
English.

**Fixed:** the Health page showed an error for the first few seconds after
EdgeTAK started, before its first sample.

## v1.9.0-rc.2 (2026-10-25)

A second release candidate for v1.9.0 (above), adding Spanish and French.
A pre-release: servers only get it with **Include pre-releases** ticked on
the update card.

## v1.9.0-rc.1 (2026-10-24)

A release candidate for v1.9.0 (above), to try remote access through a
real FRP server. A pre-release: servers only get it with **Include
pre-releases** ticked on the update card.

## v1.8.0 (2026-10-24)

**Custom ADS-B source.** The aircraft feed's **Source** now has **Custom**:
any URL answering ADS-B JSON in the readsb/dump1090 format, such as your
own receiver (readsb, tar1090, dump1090-fa or piaware's `aircraft.json`,
older dump1090 field names included) or another API in that format.
`{lat}`, `{lon}` and `{radius}` in the URL are filled in from the feed's
area. An **API key** field sends the source's key in a header (`x-api-key`
unless you name another) or in the URL where it says `{key}`; the key is
kept like the AIS key, never shown again, and kept out of error messages
and logs. Aircraft outside the radius are left out whatever the source
sends. A source's refusal or error shows under the feed.

**Dark mode toggle.** A theme button in the top bar switches the console
between **Auto** (the device's light or dark setting, as before),
**Light** and **Dark**. The choice is kept in the browser, and the account,
sign-in and sign-up pages follow it.

**Fix: the Streets and Dark maps.** The console's **Streets** map showed
"Access blocked": OpenStreetMap's tile servers refuse requests without a
Referer, which the console doesn't send since the security review. Streets
is now Esri's World Street Map, and **Dark** Esri's Dark Gray map (CARTO's,
used before, now wants an API key).

## v1.8.0-rc.2 (2026-10-24)

The second release candidate for v1.8.0: rc.1 with an **API key** field for
the custom ADS-B source (in a header or the URL). See v1.8.0 above. A
pre-release: servers only get it with **Include pre-releases** ticked.

## v1.8.0-rc.1 (2026-10-24)

A release candidate for v1.8.0 (above), to try a custom ADS-B source (your
own receiver or another API), the theme button and the new Streets and Dark
maps. A pre-release: servers only get it with **Include pre-releases**
ticked on the update card.

## v1.7.0 (2026-10-23)

**Aircraft and ships on devices' maps.** A new **Aircraft and ships** card
on the Settings page sends live ADS-B aircraft and AIS ships around a
center, each feed within its own radius (up to 250 nautical miles), to
devices as map markers, to the groups you choose:

- **Aircraft** from a free community ADS-B API (adsb.lol or adsb.fi, no
  account), as civil or military aircraft and helicopters, with callsign,
  type, registration, altitude, speed, squawk and emergencies.
- **Ships** from aisstream.io's live feed (free API key), by kind (cargo,
  tanker, passenger, fishing, pleasure craft...), with name, speed,
  heading, destination and status.
- Both show on the console map as the **Aircraft** and **Ships** layers.
  They aren't federated or kept in position history.

## v1.7.0-rc.3 (2026-10-23)

The third release candidate for v1.7.0: rc.2 with a separate radius for
aircraft and for ships. See v1.7.0 above. A pre-release: servers only get
it with **Include pre-releases** ticked.

## v1.7.0-rc.2 (2026-10-23)

A release candidate for v1.7.0 (above), to try the aircraft and ship feeds
on real devices, with a real aisstream.io key. (rc.1 wasn't published: a
test failed on the build server.) A pre-release: servers only get it with
**Include pre-releases** ticked on the update card.

## v1.6.0 (2026-10-23)

**ZeroTier from the console.** A **ZeroTier** card on the Settings page puts
the server on a ZeroTier network, so devices anywhere reach it without
opening router ports:

- **Install ZeroTier** installs it on servers set up with the Linux
  installer, through a root-owned helper the installer adds (like the one for
  updates). It installs `zerotier-one` from ZeroTier's apt repository,
  verified against ZeroTier's release signing key pinned in EdgeTAK; no
  script is downloaded and run. If ZeroTier is already installed, the same
  button connects EdgeTAK to it.
- Join and leave networks by ID, see each network's state (including
  "waiting for authorization", with the node ID to authorize in ZeroTier
  Central) and the server's ZeroTier addresses.
- **Use for devices** points the Connect page's packages and QR codes at a
  ZeroTier address (or **open console** there); **Restart EdgeTAK** adds a new address to the server
  certificate.

Servers get the install helper when they update to this version.

**Connection packages include the user's certificate.** An ATAK, WinTAK or
TAKX package downloaded for a user (Connect page with a user picked, the
account page, after signing up) now carries a client certificate for them,
like the iTAK package and the QR code's package, so the app connects without
asking for a password or enrolling. Each package gets its own
certificate, listed on the Certificates tab. A package made without a user
still enrolls, asking for a username and password.

## v1.6.0-rc.2 (2026-10-23)

The second release candidate for v1.6.0: rc.1 plus connection packages with
the user's certificate and **Use for devices** on the ZeroTier card. See
v1.6.0 above. A pre-release: servers only get it with **Include
pre-releases** ticked.

## v1.6.0-rc.1 (2026-10-23)

A release candidate for v1.6.0 (above), to try installing ZeroTier from the
console on a real server. A pre-release: servers only get it with **Include
pre-releases** ticked on the update card.

## v1.5.0 (2026-10-23)

**Packages and QR codes follow the address you opened the console at.** On
a local server (no Let's Encrypt), connection packages, QR codes, sign-up
and invite links, the account page and events now use the address in your
browser's address bar, as OpenTAKServer does, instead of the fixed public
host. A Raspberry Pi whose IP address changes needs no setting: open the
console at its new address and everything made there points at it. Opening
it as `localhost` on the server itself still uses the public host, and
servers with Let's Encrypt keep using their domain (the certificate only
covers that name). The address field on the Connect page still overrides
it.

**iTAK QR codes.** The Connect page's QR code now has an **App** choice:
ATAK or iTAK. With Let's Encrypt, the iTAK code is iTAK's registration QR
code: it carries the server and a one-time code (never the user's
password), so iTAK signs in and enrolls by itself after one scan. On a local
server, where iTAK can't trust the server's certificate yet, it's a link
the iPhone's camera opens to download the iTAK package (with a certificate
for the user), which you add in iTAK with **Upload Server Package**. Both
follow the same rules as ATAK codes: expiry, one device, New phone, and
the live code list.

**Enrollment reply for iPhone clients.** iTAK, and clients that send no
User-Agent, now get the certificates in the enrollment reply as single-line
base64 and the CA twice (`ca0` and `ca1`, as OpenTAKServer sends it), which
iOS reads more easily. iTAK enrolls as before; ATAK, WinTAK and TAKX get the
reply they had. This came from looking into TROP (an iOS TAK client), which
enrolls but still doesn't connect.

## v1.5.0-rc.1 (2026-10-23)

A release candidate for v1.5.0 (above), to try the iTAK QR codes on an
iPhone and check that iTAK still enrolls normally with the enrollment reply
changes from the v1.4.2 candidates (below), which v1.5.0 includes. A
pre-release: servers only get it with **Include pre-releases** ticked.

## v1.4.2 (not released)

Not released on its own: its change is part of v1.5.0. It changed the
enrollment reply for iOS clients while investigating TROP, which still
doesn't connect.

## v1.4.2-rc.2 (2026-10-23)

The second release candidate for v1.4.2: rc.1 (which added `ca1` for TROP but
didn't fix it) plus the certificates on one line for iOS clients. See v1.4.2
above. A pre-release: servers only get it with **Include pre-releases**
ticked.

## v1.4.2-rc.1 (2026-10-23)

A release candidate for v1.4.2, to check the TROP enrollment fix on a real
device (see v1.4.2 above). It is a pre-release: servers only get it with
**Include pre-releases** ticked on the update card.

## v1.4.1 (2026-10-23)

**Fix: plain TCP couldn't be turned on** on servers installed with
`--no-plaintext` (as the Let's Encrypt setup suggests): the Settings switch
was greyed out, because those servers have no TCP address in their
configuration. It now turns on there too, on the usual port 8087, and the
choice is kept. Those installs left 8087 closed in the firewall, so open it
there as well (for example `sudo ufw allow 8087/tcp`); the card says so.

## v1.4.0 (2026-10-23)

**Turn plain TCP on and off from the console.** A **Plain TCP** card on the
Settings page opens or closes port 8087 (unencrypted, anonymous devices that
only see `__ANON__`) while EdgeTAK runs, with no restart. Turning it off
closes the port and disconnects the devices connected that way; the choice
is kept across restarts. While it's off, the Dashboard shows CoT TCP as off
and TCP connection packages aren't offered. Servers installed with
`--no-plaintext` show it as off in the server configuration.

**Clear the audit log.** **Clear log…** on the Audit log page deletes every
entry, after a confirmation. The clearing itself becomes the first entry of
the new log (who, when, how many entries were removed) and goes to webhooks
with **Admin changes** ticked, so a cleared log is never a silent one.

## v1.3.0 (2026-10-23)

**Help in the console.** A new **Help** section in the top bar explains every
page of the console: what it is for, the steps for common tasks, and tips,
from getting started and connecting devices to federation and the
simulator. Opening Help from a page shows that page's topic; a search box
finds topics, and each topic has a button that opens its page.

**See what each QR code set up.** The code list on the Connect page now
updates live and shows, for each code, the certificate it issued and the
device using it: its callsign and whether it is online, or **never
connected** (the sign of a phone that was already connected to the server as
someone else: restart ATAK). **Disconnect** revokes the certificates a code
issued, cutting those devices off; **Revoke** still just stops the code.

**New phone QR codes.** Tick **New phone: replace their devices** when making
a QR code for someone whose phone was lost or replaced. After you confirm,
nothing changes until the code is scanned; then the user's other devices are
disconnected and their certificates revoked, as the new phone connects. It
works for both kinds of QR code (Let's Encrypt quick connect and local
packages), is recorded in the audit log, and users can do the same from
their account page. It isn't offered for an event's shared account, whose
devices all use one account.

## v1.2.0 (2026-10-23)

**QR codes for local servers.** The user QR code from v1.1.0 now works on
servers without Let's Encrypt too. ATAK's quick connect only enrolls with a
server whose certificate it already trusts, so on those servers the QR code
instead makes ATAK download a connection package (over the plain HTTP port,
8080) holding the EdgeTAK CA and a client certificate issued for the user.
ATAK imports it and connects: one scan, no typing.

- The Connect page picks the right kind of QR code by itself.
- The package only sets the trust for its own connection, so other servers
  on the phone are left alone.
- Each download's certificate is listed on the Certificates tab (where it
  can be revoked) and recorded in the audit log.
- The same rules as before apply to the code: expiry, one device only, and
  revoking.
- With plain HTTP turned off, the QR code only works on phones that already
  imported a connection package from the server.

**The other QR codes work on local servers too**, the same way:

- **Account page:** users get a QR code for one device (working for an
  hour) with one click, without typing their password.
- **After signing up:** the page shows a QR code for the new account (one
  device, 24 hours).
- **Shared events:** the event's QR code works until the event ends.

**Printable QR sheet.** **Print a QR sheet…** on the Connect page or above
the Users list: pick users (or a whole group), how long the codes work and
whether each is for one device, and print a page of labelled QR cards to
hand out at a briefing.

## v1.2.0-rc.2 (2026-10-23)

The second release candidate for v1.2.0: rc.1 plus QR codes on the account
page, after signing up and for shared events that work on local servers,
and the printable QR sheet. See v1.2.0 above. It is a pre-release: servers
only get it with **Include pre-releases** ticked on the update card.

## v1.2.0-rc.1 (2026-10-23)

A release candidate for v1.2.0, for testing QR codes on a local server
(without Let's Encrypt) on a real phone: the user QR code makes ATAK import
a connection package with a client certificate for the user, so it connects
with one scan and no typing. See v1.2.0 above for the details. It is a
pre-release: servers only get it with **Include pre-releases** ticked on the
update card, and the Docker `latest` tag doesn't move.

## v1.1.0 (2026-10-23)

**Quick-connect QR codes without the password.** The Connect page's
quick-connect QR code no longer asks for a username and password: pick a
user (or click **QR** next to them on the Users page) and the code is ready
to scan in ATAK. It holds a one-time enrollment code rather than the
password, so the admin never needs to know it:

- The code only enrolls a device; it doesn't sign in to the console, the
  account page or any other API.
- Choose how long it works (1 hour to 30 days, 24 hours by default) and
  whether it's for one device only (it then stops 10 minutes after its
  first use).
- Codes are listed under the QR code with their status and can be revoked.
  Making, revoking and using a code is recorded in the audit log.

## v1.0.0 (2026-10-23)

EdgeTAK 1.0: a complete TAK server in one small program, for a Raspberry Pi
in the field or a server on the internet. The same code as v1.0.0-rc.2,
which passed the device checklist on real ATAK, iTAK and WinTAK devices.

**What 1.0 means:** upgrades keep users, groups, passwords, certificates,
data packages, missions and settings, and enrolled devices keep working
without enrolling again; backups restore into the same or later releases;
from here on, changes that would break a working setup wait for 2.0 (see
*Upgrading and compatibility* in the README). Every release is checked
against an upgrade from the very first one before it is published.

**In 1.0:**
- **Connecting:** CoT over TLS and TCP (XML and TAK protobuf), certificate
  enrollment, quick connect with Let's Encrypt, ATAK Channels.
- **People:** users and groups with directions, device profiles,
  self-registration, events with expiring accounts, disabling users, LDAP /
  Active Directory, two-factor login, login protection, an audit log.
- **Data and maps:** data packages, Data Sync missions, a live map with
  drawings, overlays, map sources, offline maps, weather and terrain,
  position history with replay and export, an ATAK update server with
  plugins from tak.gov, video with MediaMTX and recording.
- **Messages and alerts:** sends now or on a schedule, direct messages, a
  chat log, emergency, lost contact and geofence alerts, webhooks to
  Discord, Slack, Teams, ntfy or any URL.
- **Running it:** federation with TAK Servers, OpenTAKServer and other
  EdgeTAKs; health, certificate status, data retention, backup and restore,
  updates from the console (pre-releases optional), and a load-test
  simulator.

## v1.0.0-rc.2 (2026-10-23)

The second release candidate for EdgeTAK 1.0, replacing rc.1: everything in
v0.23.0 (including **Include pre-releases** on the update card) under the
1.0 version number. Test it with the device checklist
(`docs/device-checklist.md`). It is a pre-release: servers only get it with
**Include pre-releases** ticked (on v0.23.0 or later), with the one-line
install (`sudo EDGETAK_VERSION=v1.0.0-rc.2 sh`), or with the image
`ghcr.io/brandongotak/edgetak:v1.0.0-rc.2`.

## v0.23.0 (2026-10-23)

### Added
- **Include pre-releases** (Dashboard → EdgeTAK updates, off by default):
  the console offers release candidates for testing (such as
  v1.0.0-rc.1) as updates too, marked *pre-release*, with a warning before
  installing one. Leave it off on servers people rely on. A server on a
  release candidate is offered the release when it is out.
- **Compatibility promise** (README, *Upgrading and compatibility*): upgrades
  keep users, groups, passwords, certificates, packages, missions and
  settings, and enrolled devices keep working without enrolling again;
  backups restore into the same or later releases; from 1.0, changes that
  would break a working setup wait for 2.0.
- **Upgrade tests** in the release workflow: the oldest release, filled with
  data, upgraded in place, and a backup from the first release with backups
  restored, checked before every release is published.
- **Device checklist** (`docs/device-checklist.md`) for real ATAK, iTAK and
  WinTAK devices before major releases.

### Changed
- **README** reorganised for new users: install, connecting devices and
  first steps, then a guide arranged like the console.
- Release candidates (`-rc.N`) are published as GitHub pre-releases and
  don't move the Docker `latest` tag.

### Upgrading
- Updating to v0.23.0 from the console also updates the server's updater,
  which then accepts pre-release versions; so after this update, turning on
  **Include pre-releases** is all a test server needs.

## v1.0.0-rc.1 (2026-10-23)

The first release candidate for EdgeTAK 1.0: the features are complete and
frozen; this candidate is for checking on real devices before 1.0.0. It is a
pre-release, so servers don't update to it on their own and the Docker
`latest` tag doesn't move. To try it: `sudo EDGETAK_VERSION=v1.0.0-rc.1 sh`
with the one-line install (or rerun `edgetak-installer.sh` from this
release), or the image `ghcr.io/brandongotak/edgetak:v1.0.0-rc.1`. A server
on a release candidate is offered 1.0.0 when it is out.

### Added
- **Compatibility promise** (README, *Upgrading and compatibility*): upgrades
  keep users, groups, passwords, certificates, packages, missions and
  settings, and enrolled devices keep working without enrolling again;
  backups restore into the same or later releases; from 1.0, changes that
  would break a working setup wait for 2.0.
- **Upgrade tests** in the release workflow: the oldest release, filled with
  data, upgraded in place, and a backup from the first release with backups
  restored, checked before every release is published.
- **Device checklist** (`docs/device-checklist.md`) for real ATAK, iTAK and
  WinTAK devices before major releases.

### Changed
- **README** reorganised for new users: install, connecting devices and
  first steps, then a guide arranged like the console.
- Release candidates (`-rc.N`) are published as pre-releases.

### Fixed
- A server running a release candidate is offered the final release as an
  update (the version check saw them as the same).

## v0.22.1 (2026-10-23)

No changes to EdgeTAK since v0.21.2. v0.22.0 was never released: its
Docker image (`ghcr.io/brandongotak/edgetak:v0.22.0`, briefly also
`latest`) was built from a release-signing change that has been taken back
out. This release makes `latest` match a published release again; Docker
servers that pulled the v0.22.0 image should pull `latest` (or `v0.22.1`).

## v0.21.2 (2026-10-23)

### Fixed
- **Lost contact alerts**: turning them off (Server → Settings → Lost
  contact alerts, untick *Alert when contact is lost*) now also ends the
  alerts already open, so they leave the console, map and dashboard at
  once (recorded as ended by you; no "back in contact" webhooks). The card
  shows On or Off, and its options are greyed out while it is off.

## v0.21.1 (2026-10-22)

Security fixes from a review of the whole codebase.

### Security
- **Console map**: a data package's file name, a mission's name or an
  offline map's name could carry HTML that ran in an administrator's
  browser when its layer appeared in the map's layer menu (Leaflet shows
  layer names as HTML). Any device user could name a data package. Layer
  names are now shown as text.
- **Video sign-in**: passwords tried on the video ports (RTSP, RTMP, SRT)
  are now covered by login protection, which they bypassed.
- **Passwords over plain HTTP**: usernames and passwords sent to the plain
  HTTP port from another machine (device API basic auth, ATAK's OAuth
  sign-in) are refused; they would cross the network unencrypted. TLS
  ports, and requests from the server itself, are unchanged.
- **Clickjacking**: pages can no longer be shown inside another site's
  frame (`X-Frame-Options: DENY`, `frame-ancestors 'none'`), and console
  addresses aren't sent to other sites (`Referrer-Policy: same-origin`).
- **First-run password**: `initial-admin-password.txt` is deleted once the
  admin password is changed.
- **Dependencies**: built with Go 1.26.10 and gRPC 1.84.0, fixing known
  vulnerabilities in the Go standard library (HTTP, TLS, X.509, XML,
  templates) and in gRPC (including an authorization bypass affecting the
  federation listener).

## v0.21.0 (2026-10-22)

### Added
- **Login protection** (Server → Settings, on by default): an address with
  10 failed password sign-ins in 15 minutes (adjustable) is blocked from
  password sign-ins for 30 minutes: console and account page, device
  enrollment and the device API's username/password requests, and ATAK's
  username sign-in. Wrong two-factor codes count. Certificate-connected
  devices and existing sessions are not affected; this machine is never
  blocked.
  - **Never block** list (one click for your address or all private
    networks) and **Always refuse** list (refused everything, streaming
    ports included).
  - Blocked addresses and recent failures, with **Unblock**; blocks go to
    the audit log and to webhooks with **Blocked sign-ins** ticked.

### Upgrading
- Login protection is on after the upgrade. If all connections reach
  EdgeTAK from one address (Docker Desktop on Windows or macOS, or a
  reverse proxy), add that address under **Never block**.

## v0.20.2 (2026-10-22)

### Fixed
- **Plugins**: an app whose APK declares ATAK's plugin API (common for apps
  built from ATAK's plugin template) was offered to ATAK as a plugin. Each
  APK now has **Treat as app** / **Treat as plugin**, which overrides the
  detection; apps are offered to every ATAK version. The list says
  "Plugin" or "App" and when you set it.

## v0.20.1 (2026-10-22)

### Changed
- **Webhooks**: step-by-step setup instructions for Discord, Slack,
  Microsoft Teams, ntfy and any URL (JSON, with the payload and how to
  check its signature), on the Webhooks page and in the Add webhook dialog
  for the service chosen.

## v0.20.0 (2026-10-22)

### Added
- **Webhooks** (Server → Webhooks): alerts sent to **Discord**, **Slack**,
  **Microsoft Teams**, **ntfy** (phone notifications) or **any URL**
  (JSON, optionally signed with HMAC-SHA256).
  - Choose the alerts: emergencies, geofence alerts, lost contact, alerts
    ending (cancelled, dismissed, back in contact) and sign-ups; optionally
    only about devices in chosen groups.
  - Messages carry the callsign, user, position with a map link, time and
    server, formatted for each service; ntfy delivers emergencies at top
    priority.
  - **Send test**, last result and counts per webhook; retries, and at most
    20 messages a minute per webhook (the rest are counted in the next).
  - Webhook URLs and secrets are never shown back in the console.
- **Server health alerts**: webhooks with *Server health* ticked hear when
  the server needs attention: disk, memory, temperature, CPU or dropped
  messages; certificates expiring; a federation link down for over 5
  minutes; an automatic backup failing; a new EdgeTAK version. Sent when it
  starts, daily while it lasts, and when resolved. Federation links down,
  backup failures and updates also show on the Health tab.
- **Scheduled sends** (Messages → Send): a message or data package at a set
  time, once or repeating (every few hours, daily, weekdays, chosen days),
  to everyone or chosen groups, with an optional end date. Send now, pause
  and resume; runs missed while EdgeTAK was off are skipped, not sent late.
- **Audit log** (Server → Audit log): every change an administrator makes
  (console or admin API), with who, from where, what, the target and the
  settings changed, and whether it worked; plus sign-ins, failed sign-ins
  and device enrollments. Secrets are never recorded. Search, failures
  only, paging and CSV download; kept per **Data retention** (forever by
  default). Webhooks can send **Admin changes** as they happen.

## v0.19.0 (2026-10-22)

### Added
- **Simulator** (Server → Simulator) for load testing: up to 5,000
  simulated TAK devices connect to the TLS streaming port, walk around the
  map's centre reporting positions (and chat, if chosen) and read
  everything relayed. Live connections, events per second, relay time
  (median, 95%, worst), failures and the server's CPU and memory. The
  devices use a temporary account in the Simulator group, so real devices
  don't see them; it is removed when the run ends.
- **`edgetak sim`**: the same simulator from another computer, over the
  network, against EdgeTAK or any TAK server (enrolls with a username and
  password, or uses the plain TCP port). Prints statistics as it runs and
  a summary at the end.

## v0.18.0 (2026-10-22)

### Added
- **History export** (map → History → Export trails): download the chosen
  devices' trails for a time range as **KML** (Google Earth, ATAK) or
  **GPX** (GIS and GPS tools). Trails are split where a device went quiet
  for more than 5 minutes, coloured by team, with start and end points.
- **Add as overlay** turns those trails into an overlay on the Overlays
  page, to send to the groups you choose (it isn't sent until you resume
  it).
- **Missions on the map** (Data → Missions → Show on map): a Data Sync
  mission's map items and the files in it the map can read (KML, KMZ,
  GeoJSON, CoT, data packages) drawn as one layer on the console map, drawn
  fresh each time so it shows the mission as it is now.

### Fixed
- Stopped overlays no longer count connected devices as waiting for them.

## v0.17.0 (2026-10-22)

### Added
- **Overlays** (Data → Overlays): import a KML, KMZ or GeoJSON file once
  and every device in the chosen groups (or every device) gets it as a map
  overlay ATAK can show or hide.
  - Sent as a data package ATAK imports on its own; devices that were off
    get it when they next connect, and each device gets each version once.
  - GeoJSON is converted to KML, keeping names, descriptions and
    simplestyle colors.
  - **Replace file** sends a new version that replaces the old one on
    devices; **Edit** changes the name and groups; **Send again**, **Stop
    sending**, **Download** and **Show on map** on the console.
  - The list shows how many devices have the current version and how many
    connected ones are still waiting for it.
- **Map sources to devices** (map panel → Map sources): tick *Send to ATAK
  devices* on a map source, or pick a built-in map such as Google Hybrid or
  USGS Topo, and it is added to ATAK's map list on the devices in the
  chosen groups (or every device). Connected devices get it straight away;
  others get it in their connection profile when they next connect.

### Fixed
- **Show on map** for data packages opens the map panel again (broken
  since v0.11.0).

## v0.16.1 (2026-10-22)

### Changed
- **Plugins from tak.gov:** the ATAK version is picked from a list (5.5.0
  and later) instead of typed, and picking one shows its plugins straight
  away.

## v0.16.0 (2026-10-22)

### Added
- **Plugins from tak.gov** (Data → Plugins): link a tak.gov account and add
  its plugins to the update server in one click.
  - **Linking** uses tak.gov's device sign-in: the console shows a code,
    you confirm it at tak.gov. EdgeTAK keeps only the refresh token (never
    the password); **Unlink** forgets it and signs it out at tak.gov.
  - **Browse** the plugins tak.gov lists for a product and ATAK version
    (defaulting to the newest version this server has plugins for), with
    their icons; ones already on the server are marked.
  - **Add** downloads the APK, checks it against tak.gov's hash, and adds
    it like an upload; tak.gov's icon is used when the APK has none.

### Fixed
- On phones, the plugin list's name column no longer splits the name,
  package and description into narrow columns.

## v0.15.0 (2026-10-22)

### Added
- **Events** (People → Events): temporary operations, natively (no LDAP).
  - Creating one makes its **group** and, optionally, its **Data Sync
    mission** (visible to the group).
  - **Joining with one QR code**, chosen per event: *each person signs up*
    (the code opens the sign-up page, everyone gets their own account and
    ATAK quick-connect code; optional people limit) or *one shared account*
    (the code enrolls ATAK straight away). **Print a join sheet** for the
    check-in point.
  - **At the end time** every event account is erased (certificates
    revoked, devices disconnected), the group and invite removed, and the
    mission kept for review. **Change end** extends or shortens it; **End
    now** ends it early.
  - Event accounts are labelled on the Users page, and the sign-up page
    tells people when their account will be removed.

## v0.14.0 (2026-10-22)

### Added
- **Disable users** (People → Users): a disabled user can't sign in
  anywhere (console, account page, enrollment, API), their certificates stop
  working, and their devices and console sessions are cut off at once.
  Their account, groups and certificates are kept, so **Enable** brings
  everything back. Works for directory (LDAP) users too, without asking the
  directory. You can't disable your own account.

## v0.13.1 (2026-10-22)

### Changed
- **Tidier console navigation.** The 16 tabs are grouped into five sections
  in the top bar (Dashboard, People, Data, Messages, Server), with the
  current section's pages in a row below. Each section reopens the page last
  used in it, and a section shows a dot when one of its pages has news (an
  update, certificates needing attention). Links to pages (`#users`,
  `#settings`) still work.
- **On phones, the account buttons fold into a ☰ menu** (Install app, My
  account, Sign out), so the server name fits again; **Map** stays on the
  bar.

## v0.13.0 (2026-10-22)

### Added
- **Directory sign-in (LDAP / Active Directory)** on the Users tab. People
  sign in with their directory username and password everywhere: the
  console, the account page, and ATAK, iTAK and WinTAK enrollment.
  - **Groups** come from the directory (`memberOf`, or a group search) and
    become EdgeTAK groups, refreshed at each sign-in and every 30 minutes;
    optionally only chosen directory groups are used.
  - **Admins** and **who may sign in** can follow directory groups.
  - **Test these settings** checks the connection, the search account and a
    user's sign-in before saving, and shows the groups found.
  - LDAPS and StartTLS, with the directory's own CA.
  - Local accounts, the admin included, keep working alongside, also when
    the directory is down.

## v0.12.0 (2026-10-22)

### Added
- **Drawings** (Maps tab): draw on the console map and it appears on
  devices' maps, like items a teammate placed.
  - **Markers** (friendly, hostile, neutral, unknown, or a colored spot),
    **routes** (navigable in ATAK), **areas** and **circles**, each with a
    name, remarks and color.
  - **Who gets them:** every device, or devices in chosen groups.
  - **Persistent:** EdgeTAK keeps them and sends them to each device as it
    connects, so phones that were off when you drew get them too.
  - **Edit or delete** from the console and devices update; EdgeTAK's copy
    is the reference, so changes made on a device are replaced the next time
    it connects.
  - The console map shows them as the **Drawings** layer.

### Fixed
- **Show** on a geofence left an extra copy of the area on the console map.

## v0.11.0 (2026-10-21)

### Added
- **Lost contact alerts** (Settings tab): an amber alert, with a gentler
  alarm than emergencies, the last known position and a marker on the map,
  when a device stops reporting.
  - **Signing off doesn't alert.** EdgeTAK tells how a connection ended: a
    device that turns its server connection off, quits ATAK or shuts down
    closes it cleanly and is only listed under **Devices offline**. A
    connection that goes silent or is cut raises the alert after a grace
    period (5 minutes by default).
  - **Switching networks doesn't alert**: a device back within the grace
    period is fine, and a new connection replacing a dropped one counts as
    back.
  - **Connected without a position** for 10 minutes (adjustable, or off)
    alerts too, for a frozen app or lost GPS.
  - Alerts end by themselves when the device is back, can be acknowledged
    or dismissed like emergencies, and can be limited to chosen groups.
- **Geofences** (Settings tab): draw an area or a circle on the console map
  and get an amber alert, with the device's position, when a device enters
  it, leaves it, or both.
  - **Who:** every device, or devices in chosen groups.
  - **Ends by itself** when the device crosses back.
  - **No alert storm:** a device's first position only notes where it is, so
    drawing an area around people already in it doesn't alert.
  - **On devices' maps** too (as ATAK shapes, on by default per area), sent
    when the area is saved and to devices as they connect; deleting an area
    removes it there. The console map shows them as the **Geofences** layer.

## v0.10.2 (2026-10-21)

### Fixed
- **Plugin icons drawn as vectors now show.** Many plugins have only icons
  that Android draws from XML (vector drawables, adaptive icons, layer
  lists), which EdgeTAK showed as a plain placeholder (WxHazards, Drone
  Hone, RIDAR, REDQUEEN and others). EdgeTAK now draws them: paths with
  fills and strokes, arcs and curves, groups, and colors and layers from
  the app's resources. Plugins already uploaded get their icon when EdgeTAK
  starts (icons set with **Change icon** are kept).

## v0.10.1 (2026-10-21)

### Fixed
- **Plugins built for an older ATAK version are offered to newer ATAK.**
  ATAK runs plugins built for its own version or an older one (from 4.10),
  but EdgeTAK only offered each device the builds for its exact version, so
  a 5.6 plugin did not show on ATAK 5.7. Each device now gets, per plugin,
  the build for the nearest ATAK version at or below its own. The Plugins
  tab shows builds as "ATAK 5.6.0+".

## v0.10.0 (2026-10-21)

### Added
- **Offline maps** (Maps tab): EdgeTAK serves maps from MBTiles files, so the
  console and ATAK have maps without internet access.
  - **Add maps** by uploading them, or by copying large files into the
    server's `maps` folder and clicking **Rescan the folder**. Raster tiles
    (PNG, JPEG, WebP) are supported; vector tiles are not.
  - **Console:** each map appears in the map's layer list as "... (offline)";
    **Show on map** zooms to it.
  - **Devices** get each map as an ATAK map source in their device profile
    when they enroll or connect (per map, on by default), loading tiles from
    EdgeTAK's HTTPS port with their certificate.
  - Backups can include the maps (**Offline maps**, off by default).

## v0.9.0 (2026-10-21)

### Added
- **Backup and restore** (Settings tab). One file holds everything needed to
  bring the server back, including the CA, so devices reconnect to a restored
  server without enrolling again.
  - **Download a backup** any time; position history and video recordings
    are optional.
  - **Automatic backups:** daily, kept on the server, the newest 7 by
    default.
  - **Restore** an uploaded or kept backup: EdgeTAK checks it, restarts, and
    puts it in place before opening its data. What it replaced is kept in
    `.pre-restore`.
  - **Command line:** `-backup FILE` and `-restore FILE`.
- **Change icon** on the Plugins tab: upload your own icon (PNG, JPEG or
  WebP, scaled to ATAK's launcher size) for plugins whose icon EdgeTAK can't
  read (vector and adaptive icons) or that you want to look different. A
  newer build of the plugin without a readable icon keeps it.

## v0.8.0 (2026-10-21)

### Added
- **Plugins tab: an update server for ATAK.** Upload ATAK plugin and app
  APKs, and devices install and update them from ATAK's **Plugins** screen.
  - EdgeTAK reads each APK's name, version, description, icon, minimum
    Android version and, for plugins, the ATAK version it is built for.
  - Each device sees the builds for its ATAK version (ATAK asks for its own
    version's list first), so plugins for several ATAK versions can be
    offered side by side. A newer build for the same version replaces the
    old one.
  - Devices are pointed at it through their device profile when they enroll
    or connect (a setting on the tab, on by default), at
    `https://<server>:8443/update`. They download over their own connection:
    their certificate, or a username and password.

## v0.7.0 (2026-10-21)

### Added
- **Weather and terrain on the console map,** as overlays in the layer
  switcher:
  - **Weather radar:** worldwide, from RainViewer. Its free radar stops at
    zoom 7, so it is coarse when zoomed in.
  - **Weather radar (US, detailed):** NEXRAD reflectivity from the Iowa
    Environmental Mesonet, sharper over the US.
  - Radar refreshes every 5 minutes while shown, and a label on the map
    says how old the picture is.
  - **Hillshade:** the shape of the land (Esri World Hillshade), blended into
    any base map.
  - They need internet access, like the online base maps.

## v0.6.0 (2026-10-21)

### Added
- **Data packages over federation**, with TAK Servers and other EdgeTAKs,
  the way TAK Servers federate them:
  - **Uploads are copied:** a file uploaded on one server is copied to the
    other, for the groups shared with the federate, and appears on its Data
    Packages tab. Device profiles stay local; files over 64 MB too.
  - **Sending to the other side's users works:** a package sent from ATAK to
    a contact on the other server reaches them, and they download it from
    the server they are connected to.
  - **On by default,** with a **Data packages** box per federate to turn it
    off. Files sent and received are listed in the federate's recent
    messages.
  - If a TAK Server announces a package whose file never arrives, the
    federate shows a warning saying what to check on the TAK Server (shared
    groups, and mission federation, which TAK Server allows by default).
- **OpenTAKServer in the admin-login helper.** OpenTAKServer has no TAK
  Server admin API, so **Make the TAK Server trust EdgeTAK** failed there
  with HTTP 404. It now recognizes OpenTAKServer and uses its federation
  plugin (OTS-Federation-Plugin) instead: EdgeTAK is added as an approved
  federate, matched by its certificate, delivering to the groups listed
  (`__ANON__` if none). If the plugin's federation listener is off, it says
  so, since EdgeTAK can't connect until it is on.

## v0.5.1 (2026-10-21)

### Fixed
- **Federation groups are harder to miss.** A TAK Server only passes traffic
  between a federate and devices in the same group, so a federate without
  one connects but shares nothing.
  - **Make the TAK Server trust EdgeTAK** now asks before going ahead with no
    groups, and says where to find your TAK devices' group.
  - A connected federate that has sent for a minute and received nothing
    shows a hint on its card explaining the group fix and the reconnect.

## v0.5.0 (2026-10-21)

### Added
- **Federation** with TAK Servers and other EdgeTAKs, using TAK Server
  Federation v2 (gRPC). To the other server, EdgeTAK looks like another TAK
  Server. On the new **Federation** tab:
  - **What crosses:** positions, markers, chat and direct messages. Contacts
    are kept in sync, so direct messages reach the other side's users, and
    devices are told when someone there leaves.
  - **Connect to a TAK Server or EdgeTAK** with a certificate (port 9001) or
    a TAK Server 5.6 federation token (port 9002).
    - **Its CA:** **Get it from the server** fetches the other server's CA,
      for you to check the fingerprint.
    - **TAK Server admin login:** EdgeTAK can make the TAK Server trust its
      CA, with groups, or get a federation token. The login isn't saved.
  - **Let servers connect to EdgeTAK** on port 9001. Servers you haven't
    approved are turned away and listed with their certificate fingerprint,
    for you to approve.
  - **Per federate:** share everything, or only what's sent to chosen groups,
    and choose which groups receive what the other server sends.
  - **Status:** live connection state, message counts, last error and recent
    messages for each federate. EdgeTAK reconnects by itself.
- **Tested against TAK Server** (with LDAP users), with certificate and
  token sign-in. Positions, chat and contacts crossed in both directions. With
  LDAP, give EdgeTAK's federate one of your users' groups: `__ANON__` usually
  isn't one (see the README).
- Installer option **`--federation`** opens port 9001 in the firewall
  (remembered for updates). `docker-compose.yml` has the port ready to
  uncomment.

### Not yet federated
- Data packages and Data Sync missions, which TAK Server sends on a separate
  stream. EdgeTAK keeps that stream open but ignores it.

## v0.4.0 (2026-10-21)

### Added
- **Device profiles** (Groups tab): settings and files for the TAK devices of
  chosen groups' members (or of every user), as on the official server.
  - **Settings:** ATAK settings entered as key, type and value, sent as a
    `.pref` file.
  - **Files:** `.pref` files, plugin APKs, map source XML, overlays and
    anything else ATAK imports, up to 512 MB each.
  - **When:** when a device enrolls, and when it connects (only profiles
    changed since its last sync). **Send now** offers a profile to its users'
    connected devices.
  - **Controls:** each profile can be turned off, and the list shows how many
    users and connected devices it reaches. **Download** gives the exact
    package devices receive.
  - **Groups:** renaming a group keeps its profiles pointed at it.
- **Choose how long device certificates are valid,** on the Certificates
  tab: "New certificates are valid for N days" (1 to 3650; 365 by default).
  - **Where it applies:** certificates issued from then on, through
    enrollment, iTAK packages and **Issue .p12**. Existing certificates keep
    their dates.
  - **Enrollment:** the validity the server reports to enrolling TAK clients
    follows the setting.
  - **CA limit:** a certificate never outlives the certificate authority that
    signed it; the page says so if the CA expires sooner.
  - **Config file:** the setting takes precedence over `cert_validity_days`.

### Fixed
- Disabled buttons in the console looked the same as enabled ones.

## v0.3.0 (2026-10-21)

The first release to follow semantic versioning (see the top of this file).

### Added
- **Emergency alerts.** When someone presses ATAK's emergency button (911
  Alert, Ring The Bell, In Contact, Geo-fence Breached or a custom alert):
  - **Banner:** every open console shows a red banner on every tab, with the
    callsign, user, time and position.
  - **Alarm:** sounds until an admin clicks **Acknowledge**. Browsers only
    play sound after the page has been clicked once; the banner says so.
  - **Desktop notification,** when turned on under Settings → Emergency
    alerts.
  - **Map and Dashboard:** a pulsing red marker with **Show on map**, a
    highlighted Dashboard row, and an issue at the top of the Health tab.
  - **Until cancelled:** the alert stays until the device cancels it, even if
    the device goes offline. An admin can **Dismiss** one that can't be
    cancelled anymore. Alerts still reach devices as before.
  - **Log:** under Settings → Emergency alerts (the last 100), and in the
    system log.
- **Two-factor login for every user.** Users turn it on from their account
  page, with a QR code and 10 recovery codes, and can turn it off or make new
  recovery codes there. Signing in then asks for a code. TAK apps keep using
  only the password, since they can't ask for one. Admins can still **Reset
  2FA** for anyone on the Users tab.

## v0.2.24 (2026-10-21)

### Added
- **Video recording** (Video tab, off by default):
  - **What gets recorded:** *Saved feeds marked Record this stream*, or
    *Every stream*. Streams are recorded while they are live, in 10-minute
    parts in EdgeTAK's data folder.
  - **How long they're kept:** a number of days you set (7 by default; 0
    keeps them until deleted). The media server deletes older recordings
    itself, and the rule also shows under Settings → Data retention.
  - **Recordings card:** each stream's recordings with start time, length and
    size. **Play** plays in the console part by part, with seeking;
    **Download** saves a whole recording as one MP4; **Delete** removes one
    recording or all of a stream's.
  - **Feeds list:** live streams being recorded show **● rec**.
  - **Full disk:** recording pauses by itself when the disk is 95% full
    (shown on the Video and Health tabs) and resumes below 90%.
- **Pick the user for a connection package from a dropdown** on the Connect
  tab, instead of typing the name.
  - **ATAK / WinTAK / TAKX packages:** the username is optional ("they type
    it in the app").
  - **iTAK packages:** a user is required, since the package includes their
    certificate.
  - **TCP packages:** the dropdown is off, since TCP is anonymous.
- **Package** button for each user on the Users tab: opens the Connect tab
  with that user picked.

### Changed
- Downloaded packages are named after the user, such as
  `EdgeTAK-tak.example.com-alice-ssl.zip`.

## v0.2.23 (2026-10-21)

### Added
- **One sign-in page for everyone** at `https://<host>:8446/`.
  - **Where you land:** administrators go on to the admin console, everyone
    else to their account page. One sign-in covers both, and signing out of
    either ends both.
  - **Old links keep working:** opening `/admin/` or `/account` while signed
    out leads to the sign-in page and back. A user who opens an admin link
    lands on their account page.
  - **Admins** get a **My account** link in the console's top bar.
- **Account page for users** at `https://<host>:8446/account`. Every user,
  not only admins, can use it to:
  - **Connect:** get their connection packages (ATAK, WinTAK, TAKX and iTAK)
    and the ATAK quick-connect code. The code holds the password, so it's
    only shown after they type the password.
  - **See their devices:** what's connected with their account right now,
    with battery and last report.
  - **See their certificates:** each with its expiry and a warning when it's
    expiring, plus **Revoke** for a lost device, which disconnects it.
  - **Change their password,** which signs them out of every other session.
  - **See their groups.**
- **Security:**
  - **No back door:** a user's sign-in never gives access to the admin
    console or the TAK APIs. The account session only works on `/account`,
    and only administrators get a console session.
  - **Two-factor:** accounts with two-factor login need their code.
  - **Failed sign-ins:** after repeated wrong passwords from one address,
    sign-in is blocked for a few minutes, now for the console too.
- **Finding the page:** the console's Connect tab shows the sign-in link to
  share with users, and the sign-up page points new users to their account
  page.

## v0.2.22 (2026-10-21)

### Added
- **Chat log** (Chat log tab, off by default). Records the GeoChat messages
  sent through the server: All Chat Rooms, team and group chats, one-to-one
  messages, and messages sent from the console. You can search them (matches
  are highlighted), filter by conversation, sender and time, and export the
  current view as CSV or JSON for after-action reviews. Both directions of a
  one-to-one chat show as one conversation. Turning recording on asks you to
  confirm, because admins can then read every message.
- A **Chat log** rule in data retention sets how long messages are kept.

### Changed
- Data retention moved from the Dashboard to a new **Settings** tab.
- When the tab bar is too narrow for every tab, it scrolls to keep the
  selected tab in view.

### Fixed
- Small link buttons, such as Export, were drawn at full size.

## v0.2.21 (2026-10-21)

### Added
- **Certificate status** on the Certificates tab:
  - **Server certificates:** the certificate authority, the server
    certificate and the public certificate (Let's Encrypt or your own files),
    each with its expiry date, days left, status and how it renews.
  - **Device certificates:** days left, counts of valid, expiring, expired,
    revoked and replaced certificates, filters, and which connected device
    uses each one. A certificate is **replaced** when the same user and
    device enrolled again since, so old certificates don't raise warnings.
- Adjustable warning period, 30 days by default. The certificate authority is
  always flagged at least 180 days ahead. Let's Encrypt is only flagged when
  automatic renewal looks stuck.
- Certificate warnings on the Dashboard, the Health tab, a count badge on the
  Certificates tab, and in the system log at startup and every 12 hours.

### Fixed
- Row borders in the console's tables lined up badly next to the action
  buttons on desktop.

## v0.2.20 (2026-10-21)

### Added
- **Install the console as an app** on phones and desktops: Install app in
  the top bar (Chrome and Edge), or Share → Add to Home Screen (iPhone and
  iPad). The browser only offers it on a trusted certificate (port 8446 with
  Let's Encrypt).
- **Data retention rules:** how many days to keep data packages, idle
  missions, Inbox messages, pending sign-up requests, old invites and expired
  certificate records (0 = keep forever). Shows what each rule would remove
  before you save, runs every hour, and has Run now. Files a mission uses,
  and records of certificates that are still valid, are never removed.

### Changed
- **Video is on by default** for the installer and Docker.
  - **To turn it off:** use `--no-video` with the installer (remembered for
    updates) or set `EDGETAK_VIDEO=0` in Docker.
  - **Install doesn't stop over video:** if MediaMTX can't be downloaded or a
    video port is already taken, the installer skips video and finishes. Pass
    `--video` to make it stop instead.
  - **Upgrading:** an existing install turns video on at its next update
    unless you rerun the installer with `--no-video`.

## v0.2.19 (2026-10-21)

### Added
- **Docker image** (optional): `ghcr.io/brandongotak/edgetak` for amd64,
  arm64 and arm/v7, with MediaMTX included, plus a `docker-compose.yml`
  example. Containers are set up with `EDGETAK_PUBLIC_HOST`,
  `EDGETAK_SERVER_NAME`, `EDGETAK_LETSENCRYPT`, `EDGETAK_NO_PLAINTEXT`,
  `EDGETAK_VIDEO` and `EDGETAK_LOG_LEVEL`. See "Option C: Docker" in the
  README.
- EdgeTAK is licensed under the **GNU AGPL 3.0**. The console and the sign-up
  page link to the source code.

### Changed
- MediaMTX is only reported as unreachable when it stays down, not during
  the first few seconds after startup.

## v0.2.18 (2026-10-21)

### Added
- **Health tab:**
  - **Server graphs** for the last hour, 6 hours or 24 hours: CPU, memory,
    disk, network, temperature (Raspberry Pi), connected devices, CoT
    messages and video bandwidth. System figures need Linux.
  - **Server warnings** for a full disk, overheating, high memory or CPU, and
    dropped messages, and when video is down.
  - **Device table:** battery with history and drain rate, last report, GPS
    fix, connection and version, worst problems first.

## v0.2.17 (2026-10-21)

### Added
- **Two-factor login** for the admin console (optional, per administrator),
  with an authenticator app.
  - **Setup:** on the Users tab, with a QR code and 10 single-use recovery
    codes.
  - **No way around it:** once it's on, the admin API only accepts a console
    sign-in. Device certificates and passwords still work for TAK clients.
  - **Lost phone:** another admin can reset it, or run
    `edgetak -reset-2fa USER` on the server.

## v0.2.16 (2026-10-21)

### Added
- A dot on the Dashboard tab when a newer EdgeTAK release is available, and
  when the updates card last checked.

## v0.2.15 (2026-10-21)

### Added
- **Update EdgeTAK from the console:** the Dashboard's updates card shows the
  latest release and its notes, and installs it. EdgeTAK itself never gets
  root: a separate root-owned updater downloads and verifies the release
  and reruns the installer.
- The installer remembers its options in `/etc/edgetak/install.conf` for
  reruns and console updates.

### Upgrading
- Console updates work from this version on. Update to v0.2.15 once with the
  installer (the one-line install command); later versions can be installed
  from the console.

## v0.2.14 (2026-10-20)

### Changed
- **The Let's Encrypt email is optional.** Let's Encrypt no longer sends
  expiry emails, and EdgeTAK renews the certificate itself. `--letsencrypt`
  works on its own; `--letsencrypt you@example.com` still works.

## v0.2.13 (2026-10-20)

### Added
- **Publishing video without a login,** for apps such as TAK ICU that can't
  send a username and password (Video tab).
  - **Off (default).**
  - **Saved feeds only:** feeds marked "Allow publishing without a login".
  - **Any stream name:** visible to the groups you choose.

  Watching still needs a login, and a feed's groups decide who may watch it.

## v0.2.12 (2026-10-20)

### Added
- **Video:**
  - **Feeds for TAK clients:** ATAK and WinTAK's Video Player lists them.
    Feeds with a position appear on devices as camera markers.
  - **Video tab:** add, edit and delete feeds (a server stream or an
    external URL), with groups and a position, plus a Video overlay on the
    map.
  - **MediaMTX media server** (installer `--video`): cameras, drones and ATAK
    publish over RTSP, RTMP or SRT with an EdgeTAK login. Live streams become
    feeds automatically, and viewers get personal links.
  - **Watching in the console:** streams play over EdgeTAK's HTTPS.
  - **MediaMTX updates from the Video tab:** downloads and checksum checks,
    rollback if the new version doesn't start, restart and log.

## v0.2.11 (2026-10-20)

### Added
- **Position history** (off by default; the map's History button), kept from
  6 hours to 30 days.
  - **Trails:** each device's path in its team colour.
  - **Replay:** a slider with play and pause at up to 1200× speed.

## v0.2.10 (2026-10-20)

### Changed
- The console's libraries (Leaflet, milsymbol, JSZip, toGeoJSON and the QR
  code library) are served by EdgeTAK itself. The console works without
  internet access, apart from online base maps, and units in data packages
  draw correctly on phones that block CDNs.

### Fixed
- On phones, Show on map zooms to the package.

## v0.2.9 (2026-10-20)

### Changed
- Data package markers are drawn as ATAK draws them: MIL-STD-2525 symbols for
  units, coloured dots for spot map markers, and pins for waypoints and icon
  set markers.

## v0.2.8 (2026-10-20)

### Added
- **Data packages on the map:** Show on map on the Data Packages tab draws a
  package's markers, lines, shapes, circles and routes in ATAK's colours,
  along with any KML, KMZ or GeoJSON inside it.

## v0.2.7 (2026-10-20)

### Added
- Google Hybrid base map.

## v0.2.6 (2026-10-20)

### Added
- **The map stays open beside every tab** (full screen on phones), and keeps
  updating device positions.
- **Base maps:** Streets, Satellite, Hybrid, Topo, USGS Topo, USGS Imagery
  Topo and Dark.
- **Overlays:** devices, callsigns and the server contact.
- **Custom map sources** shared by all admins, including import of ATAK map
  source XML files.
- Click a callsign in the clients table to show it on the map.

## v0.2.5 (2026-10-20)

### Changed
- The admin console works on phones: tabs swipe, tables turn into cards,
  tap targets are larger, and forms use a single column.

## v0.2.4 (2026-10-20)

### Added
- **Self-registration** at `https://<host>:8446/register`:
  - **Invite links:** with groups, use limits and expiry, a QR code, and
    revocation.
  - **Without an invite:** off (default), approval by an admin, or open
    sign-up into default groups.
  - **After signing up:** the page shows how to connect, with a quick-connect
    QR code and connection packages.

## v0.2.3 (2026-10-20)

### Added
- **Server contact:** the server appears on devices as an HQ contact, so
  devices can chat with it one-to-one.
- **Direct messages** from the console, and an **Inbox** for replies, with
  Reply.

## v0.2.2 (2026-10-20)

### Added
- **Send tab:** send a chat message, or offer a data package, to everyone,
  to groups or to chosen devices, with a history of the last 100 sends.

## v0.2.1 (2026-10-20)

### Added
- The server version shows in the console's top bar and on the sign-in page.

## v0.2.0 (2026-10-20)

The first public release.

### Added
- **One-line install** on Raspberry Pi and Linux, with releases published
  automatically and checked against SHA256SUMS:

  ```
  curl -fsSL https://github.com/brandongotak/EdgeTAK/releases/latest/download/install.sh | sudo sh
  ```

- **Server:**
  - **TAK server core:** CoT over TCP and TLS, the Marti API and certificate
    enrollment.
  - **Data packages and Data Sync missions.**
  - **Admin console:** users, certificates, data packages and connected
    clients.
- **Let's Encrypt** certificates, so quick-connect enrollment trusts the
  server without importing a CA.
- **Groups** with IN (receive) and OUT (send) memberships, managed in the
  console. Users can switch channels from their devices, and changes apply
  without reconnecting.
- **Connection packages** for ATAK, WinTAK, TAKX and iTAK.
- **Sign-in:** OAuth sign-in and the newer API forms that TAKX uses.

### Fixed
- iTAK quick-connect enrollment.
- WinTAK over HTTPS.
- A Dashboard crash on devices reporting a 0,0 position.
