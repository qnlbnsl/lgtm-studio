"""Website calls for deploy/test/stack-service-proof.sh.

usage: stack-service-api.py signin ORIGIN COOKIE_FILE    (the password comes from LGTM_WEB_PASSWORD)
       stack-service-api.py signed-in ORIGIN COOKIE_FILE
       stack-service-api.py records ORIGIN COOKIE_FILE

signin saves the session cookie in COOKIE_FILE. signed-in exits 0 when that saved session is
still signed in. records prints one line of JSON with the identifier and name of every machine,
repository, project and agent, read from the first message of each watch.
"""

import json
import os
import struct
import sys
import urllib.request

# The stack is on loopback; no proxy from the environment may sit in between.
OPENER = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def call(origin, procedure, body, cookie=None):
    request = urllib.request.Request(
        f"{origin}/lgtm.v1.{procedure}",
        data=json.dumps(body).encode(),
        headers={"Content-Type": "application/json", "Connect-Protocol-Version": "1"},
        method="POST",
    )
    if cookie:
        request.add_header("Cookie", cookie)
    return OPENER.open(request, timeout=15)


def first_message(origin, procedure, cookie):
    # Connect puts a five-byte header before each message of a stream.
    payload = b"{}"
    request = urllib.request.Request(
        f"{origin}/lgtm.v1.{procedure}",
        data=struct.pack(">BI", 0, len(payload)) + payload,
        headers={
            "Content-Type": "application/connect+json",
            "Connect-Protocol-Version": "1",
            "Cookie": cookie,
        },
        method="POST",
    )
    with OPENER.open(request, timeout=15) as response:
        flags, size = struct.unpack(">BI", response.read(5))
        message = json.loads(response.read(size))
    if flags != 0 or "all" not in message:
        raise SystemExit(f"{procedure} did not begin with a full list.")
    return message["all"]


def main():
    if len(sys.argv) != 4:
        raise SystemExit(__doc__)
    action, origin, cookie_file = sys.argv[1:]
    if action == "signin":
        password = os.environ["LGTM_WEB_PASSWORD"]
        with call(origin, "SessionService/SignIn", {"password": password}) as response:
            result = json.load(response).get("result")
            cookies = [value.split(";", 1)[0] for value in response.headers.get_all("Set-Cookie") or []]
        if result != "SIGN_IN_RESULT_SIGNED_IN" or not cookies:
            raise SystemExit("The password did not sign in.")
        fd = os.open(cookie_file, os.O_WRONLY | os.O_CREAT | os.O_EXCL, 0o600)
        with os.fdopen(fd, "w") as out:
            out.write("; ".join(cookies))
        return
    with open(cookie_file) as source:
        cookie = source.read().strip()
    if action == "signed-in":
        with call(origin, "SessionService/GetServer", {}, cookie) as response:
            if json.load(response).get("signedIn") is not True:
                raise SystemExit("The saved session is not signed in.")
        return
    if action != "records":
        raise SystemExit(__doc__)
    lists = {
        "machines": ("ClientService/WatchClients", "clients"),
        "repositories": ("ProjectService/WatchRepositories", "repositories"),
        "projects": ("ProjectService/WatchProjects", "projects"),
        "agents": ("AgentService/WatchAgents", "agents"),
    }
    records = {}
    for key, (procedure, field) in lists.items():
        items = first_message(origin, procedure, cookie).get(field, [])
        records[key] = sorted([item["id"], item.get("name", "")] for item in items)
    print(json.dumps(records, sort_keys=True))


if __name__ == "__main__":
    main()
