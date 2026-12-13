"""Transfer a zip through act's v4 artifact server without a remote action."""
import io
import json
import os
import sys
import zipfile
from http.client import HTTPConnection
from urllib.parse import urlsplit

def request(method, url, data=None, headers=None):
    target = urlsplit(url)
    assert target.scheme == "http" and target.hostname == "127.0.0.1", target
    client = HTTPConnection(target.hostname, target.port, timeout=5)
    path = target.path + ("?" + target.query if target.query else "")
    client.request(method, path, data, headers or {})
    response = client.getresponse()
    body = response.read()
    client.close()
    assert 200 <= response.status < 300, (response.status, path, body)
    return body

def call(method, **params):
    url = os.environ["ACTIONS_RESULTS_URL"].rstrip("/") + "/twirp/github.actions.results.api.v1.ArtifactService/" + method
    params.update(workflowRunBackendId="1", workflowJobRunBackendId="1", name="fixture")
    return json.loads(request("POST", url, json.dumps(params), {
        "Content-Type": "application/json",
        "Authorization": "Bearer " + os.environ["ACTIONS_RUNTIME_TOKEN"],
    }))

if sys.argv[1] == "upload":
    archive = io.BytesIO()
    with zipfile.ZipFile(archive, "w") as z:
        z.writestr("report.txt", sys.argv[2])
    data = archive.getvalue()
    url = call("CreateArtifact", version=4)["signedUploadUrl"]
    url += "&" if "?" in url else "?"
    request("PUT", url + "comp=block&blockid=MDAx", data)
    request("PUT", url + "comp=blocklist", "<BlockList><Latest>MDAx</Latest></BlockList>")
    assert call("FinalizeArtifact", size=str(len(data)))["ok"]
    print("uploaded", sys.argv[2])
else:
    url = call("GetSignedArtifactURL")["signedUrl"]
    data = request("GET", url)
    assert data.startswith(b"PK"), (url, data[:64])
    with zipfile.ZipFile(io.BytesIO(data)) as z:
        report = z.read("report.txt").decode()
    assert report == "preview:3:dry"
    print("downloaded", report)
