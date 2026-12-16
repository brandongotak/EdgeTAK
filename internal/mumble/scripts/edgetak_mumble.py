#!/usr/bin/python3 -I
# EdgeTAK's link to the Mumble server, written and run by EdgeTAK (which
# overwrites it): change Mumble's settings in the admin console
# (Messages -> Mumble voice), not here.
#
# It talks to the Mumble server over Ice, on this machine only:
#  - it signs users in: Mumble asks it, and it asks EdgeTAK (the user's
#    EdgeTAK password, or the device certificate EdgeTAK issued). Admins
#    join Mumble's "admin" group; everyone joins a group for each of their
#    EdgeTAK groups.
#  - it keeps a channel for each group in state.json, which only that
#    group's members (and admins) may enter, and removes the ones that go.
#  - it updates connected users' groups, and disconnects users EdgeTAK
#    removed or disabled.
#  - it writes status.json (who is connected, the channels) for the console.
import base64
import json
import os
import sys
import threading
import time
import urllib.error
import urllib.request

import Ice

CONFIG = json.load(open(sys.argv[1], encoding="utf-8"))
SLICES = [
    "/usr/share/mumble-server/MumbleServer.ice",  # Mumble 1.5
    "/usr/share/slice/MumbleServer.ice",
    "/usr/share/slice/Murmur.ice",  # 1.3 and 1.4
    "/usr/share/murmur/Murmur.ice",
    "/usr/share/mumble-server/Murmur.ice",
]


def log(*a):
    print(*a, flush=True)


def load_slice():
    path = CONFIG.get("slice") or next((p for p in SLICES if os.path.exists(p)), None)
    if not path:
        sys.exit("can't find the Mumble server's Ice interface (MumbleServer.ice or Murmur.ice)")
    inc = Ice.getSliceDir() or "/usr/share/ice/slice"
    if not os.path.exists(os.path.join(inc, "Ice", "SliceChecksumDict.ice")):
        sys.exit("Ice's slice files are missing (install zeroc-ice-slice)")
    Ice.loadSlice("", ["-I" + inc, path])
    try:
        import MumbleServer as m
    except ImportError:
        import Murmur as m
    return m


M = load_slice()

state_lock = threading.Lock()
state = {"users": {}, "channels": []}  # name -> {id, groups, admin}
by_id = {}


def read_state():
    global state, by_id
    try:
        with open(CONFIG["state_file"], encoding="utf-8") as f:
            st = json.load(f)
    except (OSError, ValueError):
        return False
    with state_lock:
        changed = st != state
        state = st
        by_id = {u["id"]: name for name, u in st.get("users", {}).items()}
    return changed


def user_groups(name):
    with state_lock:
        u = state["users"].get(name)
    if u is None:
        return None
    gs = list(u.get("groups", []))
    if u.get("admin"):
        gs.append("admin")
    return gs


GUEST = {}


def ask_edgetak(name, password, cert):
    body = {"username": name, "password": password}
    if cert:
        body["cert"] = cert
    req = urllib.request.Request(
        CONFIG["auth_url"],
        data=json.dumps(body).encode(),
        headers={"Authorization": "Bearer " + CONFIG["secret"], "Content-Type": "application/json"},
        method="POST",
    )
    try:
        with urllib.request.urlopen(req, timeout=10) as r:
            return json.load(r)
    except urllib.error.HTTPError as e:
        if e.code == 401:
            return None
        if e.code == 404:  # a guest: Mumble lets them in itself
            return GUEST
        raise


def pem(der):
    b = base64.encodebytes(bytes(der)).decode().replace("\n", "")
    lines = [b[i:i + 64] for i in range(0, len(b), 64)]
    return "-----BEGIN CERTIFICATE-----\n" + "\n".join(lines) + "\n-----END CERTIFICATE-----\n"


class Authenticator(M.ServerAuthenticator):
    def authenticate(self, name, pw, certificates, certhash, certstrong, current=None):
        if name == "SuperUser":
            return (-2, None, None)  # Mumble's own (it has no password: nobody)
        cert = pem(certificates[0]) if certificates and not pw else ""
        try:
            r = ask_edgetak(name, pw, cert)
        except Exception as e:  # EdgeTAK unreachable: try again later
            log("sign-in check failed:", e)
            return (-3, None, None)
        if r is None:
            log("sign-in refused:", name)
            return (-1, None, None)
        if r is GUEST:
            log("guest:", name)
            return (-2, None, None)
        read_state()
        gs = user_groups(r["name"])
        if gs is None:
            gs = r.get("groups", [])
        log("signed in:", r["name"])
        return (int(r["id"]), r["name"], gs)

    def getInfo(self, id, current=None):
        with state_lock:
            name = by_id.get(id)
        if name is None:
            return (False, {})
        return (True, {M.UserInfo.UserName: name})

    def nameToId(self, name, current=None):
        with state_lock:
            u = state["users"].get(name)
        return u["id"] if u else -2

    def idToName(self, id, current=None):
        with state_lock:
            return by_id.get(id, "")

    def idToTexture(self, id, current=None):
        return b""


class Link:
    def __init__(self):
        props = Ice.createProperties([])
        props.setProperty("Ice.ImplicitContext", "Shared")
        props.setProperty("Ice.MessageSizeMax", "65536")
        props.setProperty("Ice.Default.Timeout", "10000")
        data = Ice.InitializationData()
        data.properties = props
        self.ic = Ice.initialize(data)
        self.ic.getImplicitContext().put("secret", CONFIG["ice_secret"])
        self.adapter = self.ic.createObjectAdapterWithEndpoints("EdgeTAK", "tcp -h 127.0.0.1")
        self.adapter.activate()
        self.auth = M.ServerAuthenticatorPrx.uncheckedCast(self.adapter.addWithUUID(Authenticator()))
        self.server = None
        self.uptime = 0
        self.managed = self.load_managed()
        self.sessions = {}  # session -> groups given
        self.version = ""

    def load_managed(self):
        try:
            with open(CONFIG["managed_file"], encoding="utf-8") as f:
                return {k: int(v) for k, v in json.load(f).items()}
        except (OSError, ValueError):
            return {}

    def save_managed(self):
        tmp = CONFIG["managed_file"] + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(self.managed, f)
        os.replace(tmp, CONFIG["managed_file"])

    def connect(self):
        meta = M.MetaPrx.checkedCast(self.ic.stringToProxy("Meta:" + CONFIG["ice"]))
        if not meta:
            raise RuntimeError("no Mumble server on " + CONFIG["ice"])
        servers = meta.getBootedServers()
        if not servers:
            raise RuntimeError("the Mumble server has no running virtual server")
        try:
            v = meta.getVersion()
            self.version = "%d.%d.%d" % (v[0], v[1], v[2])
        except Exception:
            pass
        self.server = servers[0]
        self.server.setAuthenticator(self.auth)
        self.uptime = self.server.getUptime()
        self.sessions = {}
        log("linked to Mumble", self.version)

    def tick(self, changed):
        if self.server is None:
            self.connect()
            changed = True
        up = self.server.getUptime()
        if up < self.uptime:  # it restarted
            self.connect()
            changed = True
        self.uptime = up
        if changed:
            self.sync_channels()
        self.sync_users(changed)
        self.write_status()

    def sync_channels(self):
        with state_lock:
            want = {c["group"]: c["name"] for c in state.get("channels", [])}
        chans = self.server.getChannels()
        dirty = False
        for group, cid in list(self.managed.items()):
            if cid not in chans:
                del self.managed[group]
                dirty = True
            elif group not in want:
                self.server.removeChannel(cid)
                del self.managed[group]
                dirty = True
                log("removed channel", chans[cid].name)
        chans = self.server.getChannels()
        for group, name in want.items():
            cid = self.managed.get(group)
            if cid is None:
                # A channel of that name at the top: adopt it.
                cid = next((c.id for c in chans.values() if c.parent == 0 and c.name == name), None)
                if cid is None:
                    try:
                        cid = self.server.addChannel(name, 0)
                    except Exception as e:
                        log("can't make channel", name + ":", e)
                        continue
                    log("made channel", name)
                self.managed[group] = cid
                dirty = True
            elif chans[cid].name != name:
                c = self.server.getChannelState(cid)
                c.name = name
                self.server.setChannelState(c)
            self.set_acl(cid, group)
        if dirty:
            self.save_managed()

    def set_acl(self, cid, group):
        p = M.PermissionEnter | M.PermissionSpeak | M.PermissionWhisper | M.PermissionTextMessage
        acls = [
            M.ACL(applyHere=True, applySubs=True, inherited=False, userid=-1, group="all", allow=0, deny=p),
            M.ACL(applyHere=True, applySubs=True, inherited=False, userid=-1, group=group, allow=p, deny=0),
            M.ACL(applyHere=True, applySubs=True, inherited=False, userid=-1, group="admin", allow=p, deny=0),
        ]
        old, _, _ = self.server.getACL(cid)
        own = [a for a in old if not a.inherited]
        if [(a.group, a.allow, a.deny, a.userid) for a in own] == [(a.group, a.allow, a.deny, a.userid) for a in acls]:
            return
        self.server.setACL(cid, acls, [], True)

    def sync_users(self, changed):
        users = self.server.getUsers()
        with state_lock:
            tokens = {c["group"] for c in state.get("channels", [])} | {"admin"}
        for sess, u in users.items():
            if u.userid < 0 or u.userid == 0:
                continue
            gs = user_groups(u.name)
            if gs is None:
                try:
                    self.server.kickUser(sess, "Your EdgeTAK account was removed or disabled")
                    log("disconnected", u.name + ": no longer an EdgeTAK user")
                except Exception:
                    pass
                continue
            if self.sessions.get(sess) == gs and not changed:
                continue
            for g in tokens:
                try:
                    if g in gs:
                        self.server.addUserToGroup(0, sess, g)
                    else:
                        self.server.removeUserFromGroup(0, sess, g)
                except Exception:
                    pass
            self.sessions[sess] = gs
        for sess in list(self.sessions):
            if sess not in users:
                del self.sessions[sess]

    def write_status(self):
        chans = self.server.getChannels()
        users = self.server.getUsers()
        out = {"version": self.version, "uptime": self.uptime, "users": [], "channels": []}
        count = {}
        for u in users.values():
            count[u.channel] = count.get(u.channel, 0) + 1
            out["users"].append({
                "name": u.name,
                "channel": chans[u.channel].name if u.channel in chans else "",
                "online": u.onlinesecs,
                "idle": u.idlesecs,
                "address": addr(u.address),
                "muted": bool(u.mute or u.selfMute or u.suppress),
                "deaf": bool(u.deaf or u.selfDeaf),
                "client": u.release,
                "os": u.os,
                "guest": u.userid < 0,
            })
        for c in chans.values():
            out["channels"].append({"id": c.id, "name": c.name, "parent": c.parent, "users": count.get(c.id, 0)})
        tmp = CONFIG["status_file"] + ".tmp"
        with open(tmp, "w", encoding="utf-8") as f:
            json.dump(out, f)
        os.replace(tmp, CONFIG["status_file"])


def addr(a):
    b = bytes(a)
    if len(b) == 16 and b[:12] == b"\0" * 10 + b"\xff\xff":
        return ".".join(str(x) for x in b[12:])
    if len(b) == 16:
        return ":".join("%x" % (b[i] << 8 | b[i + 1]) for i in range(0, 16, 2))
    return ""


def main():
    read_state()
    link = Link()
    failing = False
    while True:
        changed = read_state()
        try:
            link.tick(changed)
            failing = False
        except Exception as e:
            if not failing:
                log("waiting for the Mumble server:", e)
            failing = True
            link.server = None
            try:
                os.remove(CONFIG["status_file"])
            except OSError:
                pass
        time.sleep(3)


if __name__ == "__main__":
    main()
