"""The Google Play Publishing API, with the standard library and the openssl binary.

PLAY_KEY names the JSON key of a Play service account with release rights on
app.mailsail.android (Play Console → Users and permissions). It is never kept
in this repository. Shared by upload.py and listing.py.
"""
import base64, json, os, pathlib, subprocess, sys, tempfile, time, urllib.error, urllib.request

PKG = "app.mailsail.android"
API = f"https://androidpublisher.googleapis.com/androidpublisher/v3/applications/{PKG}"
UPLOAD = f"https://androidpublisher.googleapis.com/upload/androidpublisher/v3/applications/{PKG}"


class ApiError(Exception):
    pass


def b64(b):
    return base64.urlsafe_b64encode(b).rstrip(b"=").decode()


def token():
    key = os.environ.get("PLAY_KEY")
    if not key:
        sys.exit("set PLAY_KEY to the Play service account's JSON key")
    sa = json.loads(pathlib.Path(key).read_text())
    now = int(time.time())
    header = b64(json.dumps({"alg": "RS256", "typ": "JWT"}).encode())
    claims = b64(json.dumps({"iss": sa["client_email"], "scope": "https://www.googleapis.com/auth/androidpublisher",
                             "aud": sa["token_uri"], "iat": now, "exp": now + 3600}).encode())
    fd, pem = tempfile.mkstemp(suffix=".pem")
    try:
        with os.fdopen(fd, "w") as f:
            f.write(sa["private_key"])
        sig = subprocess.run(["openssl", "dgst", "-sha256", "-sign", pem], input=f"{header}.{claims}".encode(),
                             capture_output=True, check=True).stdout
    finally:
        os.unlink(pem)
    body = ("grant_type=urn%3Aietf%3Aparams%3Aoauth%3Agrant-type%3Ajwt-bearer&assertion="
            f"{header}.{claims}.{b64(sig)}").encode()
    try:
        with urllib.request.urlopen(urllib.request.Request(sa["token_uri"], data=body, method="POST")) as r:
            return json.load(r)["access_token"]
    except urllib.error.HTTPError as e:
        raise ApiError(f"token: {e.code} {e.read().decode()[:400]}")


def call(tok, method, url, data=None, content_type="application/json"):
    headers = {"Authorization": f"Bearer {tok}"}
    if data is not None:
        headers["Content-Type"] = content_type
        if content_type == "application/json":
            data = json.dumps(data).encode()
    try:
        with urllib.request.urlopen(urllib.request.Request(url, data=data, method=method, headers=headers),
                                    timeout=600) as r:
            raw = r.read()
            return json.loads(raw) if raw else {}
    except urllib.error.HTTPError as e:
        raise ApiError(f"{method} {url.split('?')[0]}\n{e.code} {e.read().decode()[:800]}")


class Edit:
    """One Play edit: committed if the block succeeds, deleted if it fails."""

    def __init__(self, tok):
        self.tok = tok

    def __enter__(self):
        self.id = call(self.tok, "POST", f"{API}/edits")["id"]
        self.api, self.upload = f"{API}/edits/{self.id}", f"{UPLOAD}/edits/{self.id}"
        return self

    def __exit__(self, kind, *_):
        if kind is not None:
            try:
                call(self.tok, "DELETE", self.api)
            except ApiError:
                pass

    def commit(self, changes_not_sent_for_review=False):
        q = "?changesNotSentForReview=true" if changes_not_sent_for_review else ""
        return call(self.tok, "POST", f"{self.api}:commit{q}")
