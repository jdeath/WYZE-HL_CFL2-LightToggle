#!/usr/bin/env python3
"""Print a camera.conf for lght, pulled from the Wyze cloud API.

    ./wyzevars.py > camera.conf          # after filling EMAIL / PASSWORD below
    WYZ_EMAIL=other WYZ_PASS=other ./wyzevars.py   # env overrides, if you want

Add --port if the camera's local UDP port is not 47399 (see README).

Fields come from the device record (get_device_info -> device_params):
    p2p_id        -> WYZ_UID      (TUTK/EZVIZ P2P id, used to derive PSK)
    enr           -> WYZ_ENR      (enrollment key, PSK + auth_key derivation)
    mac           -> WYZ_MAC      (device_mac, used for auth_key)
    product_model -> WYZ_MODEL    (HL_CFL2 = Wyze Cam Floodlight)
    ip            -> WYZ_HOST ip  (LAN ip the camera reported to the cloud)

WYZ_HOST *port* is not in the cloud record - it is the camera's local UDP port
(see README "Finding the port").
"""

import hashlib
import os
import time
import uuid
import sys
import requests
import argparse

# ---- yours: fill these in (kept blank in the repo copy) ----------------------
EMAIL = ""            # the email you sign into the Wyze app with
PASSWORD = ""         # that account's password (it is MD5'd 3x before sending)
CAMERA_MAC = None     # device_mac of the floodlight, e.g. "AA:BB:CC:DD:EE:FF:00:11"
                      # None = pick the CFL/HL_* device from your device list

# Or leave the blanks and use env instead: WYZ_EMAIL=... WYZ_PASS=... ./wyzevars.py

# ---- Wyze app constants (public, same for everyone) --------------------------
LOGIN_URL = "https://auth-prod.api.wyze.com/api/user/login"
API = "https://api.wyzecam.com"
APP_NAME = "com.hualai.WyzeCam"
APP_VERSION = "2.48.0"
KEY_ID = "c47e8bab-ec23-4acb-8b75-178a62c03db3"
API_KEY = "NSVjgBzYJdDvUkHS8gib1TbhQxUlJPk2t0CYsZsxY0gHxvN9BSWeyef2nBCu"


def md5x3(p: str) -> str:
    h = p
    for _ in range(3):
        h = hashlib.md5(h.encode()).hexdigest()
    return h


def login(email: str, password: str) -> str:
    """Login with backoff.  Wyze answers 429 (rate limit) a lot, so retry with
    growing waits (honour Retry-After) instead of crashing on HTTPError."""
    body = None
    for attempt in range(7):
        r = requests.post(LOGIN_URL,
                          headers={"keyid": KEY_ID, "apikey": API_KEY,
                                   "User-Agent": "wyzeapy"},
                          json={"email": email, "password": md5x3(password)},
                          timeout=20)
        if r.status_code == 200:
            body = r.json()
            break
        wait = 5 * (attempt + 1)
        ra = r.headers.get("Retry-After", "")
        if ra.isdigit():
            wait = max(wait, int(ra))
        print(f"login HTTP {r.status_code}, retry in {wait}s "
              f"(attempt {attempt+1}/7)")
        time.sleep(wait)
    if body is None:
        sys.exit("login failed 7x: Wyze is rate-limiting (429), or creds/offline "
                 "are wrong - wait a few minutes and run again")
    if body.get("errorCode"):
        sys.exit(f"login rejected: {body}")
    if body.get("mfa_options"):
        sys.exit(f"account has 2FA on, pick the MFA flow: {body['mfa_options']}")
    d = body.get("data") or body          # token is top-level or under data
    return d["access_token"]


# The access token is cached in wyze_token.cache next to this script: logging in
# again for every run is what gets you a 429 in the first place.
TOKEN_FILE = "wyze_token.cache"


def readToken() -> str:
    p = os.path.join(os.path.dirname(os.path.abspath(sys.argv[0])), TOKEN_FILE)
    if os.path.exists(p):
        try:
            with open(p) as f:
                return f.read().strip()
        except OSError:
            return ""
    return ""


def saveToken(token: str) -> None:
    p = os.path.join(os.path.dirname(os.path.abspath(sys.argv[0])), TOKEN_FILE)
    try:
        with open(p, "w") as f:
            f.write(token.strip())
    except OSError:
        pass


def call(token: str, path: str, payload: dict, soft: bool = False) -> dict:
    body = {"phone_system_type": "1", "app_name": APP_NAME,
            "app_ver": f"{APP_NAME}___{APP_VERSION}", "app_version": APP_VERSION,
            "sc": "9f275790cab94a72bd206c8876429f3c", "sv": "9d74946e652647e9b6c9d59326aef104",
            "phone_id": str(uuid.uuid4()), "access_token": token,
            "ts": int(time.time()), **payload}
    for attempt in range(4):
        r = requests.post(f"{API}{path}", json=body, timeout=20)
        if r.status_code == 200:
            d = r.json()
            if str(d.get("code")) != "1":
                if soft:
                    return None       # e.g. code 2001 = token expired
                sys.exit(f"{path} -> code={d.get('code')} msg={d.get('debug_msg')!r}")
            return d
        time.sleep(2 * (attempt + 1))
    sys.exit(f"{path} failed 4x")


def main() -> None:
    ap = argparse.ArgumentParser()
    ap.add_argument("--mac", help="device_mac of the camera (colon-separated ok)")
    ap.add_argument("--ip", help="camera LAN ip if the record has none")
    ap.add_argument("--port", type=int, default=47399,
                    help="local UDP port lght should dial (default 47399)")
    a = ap.parse_args()

    email = os.environ.get("WYZ_EMAIL", EMAIL)
    pw = os.environ.get("WYZ_PASS", PASSWORD)
    if email == "" or pw == "":
        sys.exit("set EMAIL/PASSWORD at the top of this file, "
                 "or export WYZ_EMAIL / WYZ_PASS")
    token = readToken()
    data = None
    if token != "":
        data = call(token, "/app/v2/home_page/get_object_list", {}, soft=True)
        if data is None:
            print("cached token no longer valid, logging in again", file=sys.stderr)
            token = ""
    if token == "":
        token = login(email, pw)
        saveToken(token)
        data = call(token, "/app/v2/home_page/get_object_list", {})
    devs = data["data"]["device_list"]
    # the object list carries model under "product_model" (not device_model)
    def model(d: dict) -> str:
        return str(d.get("product_model") or d.get("device_model") or d.get("item_serial") or "")

    want = (a.mac or CAMERA_MAC or "").replace(":", "").upper()
    for d in devs:                      # list goes to stderr so "> camera.conf" is clean
        print(f"  {d.get('mac')}  {model(d)}  {d.get('nickname')!r}", file=sys.stderr)
    picks = [d for d in devs if (d.get("mac") or "").upper() == want] if want else \
            [d for d in devs if "CFL" in model(d)]
    if not picks:
        print("no floodlight (HL_*CFL*) in your list, models seen: %s"
              % sorted(set(model(d) for d in devs)), file=sys.stderr)
        sys.exit("pass --mac <the mac above>")
    pick = picks[0]
    mac = pick["mac"]

    # the object list already has every id we need; get_device_info is only used
    # to fill anything it adds.  Unwrap: {"code","data":{...,"device_params":{}}}
    p = dict(pick)
    info = call(token, "/app/v2/device/get_device_info",
                {"device_mac": mac, "device_model": model(pick)}, soft=True)
    if info is not None:
        d = info.get("data") or {}
        q = d.get("device_params") or d
        if isinstance(q, dict):
            for k, v in q.items():
                if v not in (None, "", [], {}):
                    p[k] = v
    print("# camera.conf - generated by %s (host = ip:port, port = the camera's local UDP port)" % os.path.basename(sys.argv[0]))
    ip = a.ip or p.get("ip")
    if not ip:
        sys.exit("no 'ip' in the device record - pass --ip 192.168.x.x")
    print(f"host = {ip}:{a.port}")
    print(f"uid = {p['p2p_id']}")
    print(f"enr = {p['enr']}")
    print(f"mac = {p['mac']}")
    print(f"model = {p['product_model']}")


main()
