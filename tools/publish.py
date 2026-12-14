"""Promote a matching Manager installer pair from this workflow run."""
import hashlib
import hmac
import http.client
import json
import os
import re
import sys
import time
from urllib.parse import urlsplit

from wecom import send


def payload(env):
    version = env["SOURCE"].removeprefix("v")
    run, commit = env["GITHUB_RUN_ID"], env["COMMIT"]
    if not re.fullmatch(r"v\d+\.\d+\.\d+", env["SOURCE"]) or not run.isdecimal():
        raise ValueError("Invalid release")
    data = dict(project="manager", version=version, run_id=run, commit=commit)
    for target, name in (("apk", "app-arm64-v8a-release.apk"), ("msix", "manager.msix")):
        receipt = json.loads(env[target.upper()] or "{}")
        pattern = rf"internal/manager/{target}/check-{run}-[1-9][0-9]*/{re.escape(name)}"
        if (receipt.get("commit") != commit or receipt.get("release") != version
                or not re.fullmatch(pattern, receipt.get("key", ""))
                or not re.fullmatch("[0-9a-f]{32}", receipt.get("md5", ""))):
            raise ValueError(f"Missing or inconsistent {target} upload")
        data[target + "_key"] = receipt["key"]
        data[target + "_md5"] = receipt["md5"]
    return json.dumps(data, separators=(",", ":")).encode()


def publish(body, secret):
    if len(secret) != 48:
        raise SystemExit("Release secret not configured")
    try:
        endpoint = urlsplit(os.environ.get("MANAGER_RELEASE_URL", ""))
        if (endpoint.scheme != "https" or not endpoint.hostname or endpoint.port not in (None, 443)
                or endpoint.username is not None or endpoint.query or endpoint.fragment
                or not endpoint.path.startswith("/") or endpoint.path.startswith("//")
                or not re.fullmatch(r"/[A-Za-z0-9_./-]+", endpoint.path)):
            raise ValueError
    except ValueError:
        raise SystemExit("Missing or invalid release endpoint") from None
    for delay in (0, 5, 15, 30):
        time.sleep(delay)
        stamp = str(int(time.time()))
        signature = hmac.new(secret.encode(), stamp.encode() + b"." + body, hashlib.sha256)
        connection = http.client.HTTPSConnection(endpoint.hostname, timeout=35)
        try:
            connection.request("POST", endpoint.path, body, {
                "Content-Type": "application/json", "X-Release-Timestamp": stamp,
                "X-Release-Signature": signature.hexdigest(),
            })
            status = connection.getresponse().status
            if status == 204:
                return
            if status < 500 and status not in (408, 429):
                raise SystemExit(f"Release rejected (HTTP {status})")
        except (OSError, http.client.HTTPException):
            pass
        finally:
            connection.close()
    raise SystemExit("Release not confirmed after retries")


def notify(env):
    state = "✅ 版本配置已更新" if env["RESULT"] == "success" else "❌ 版本更新未确认，请核对流水线和后台配置"
    digest = json.loads(env["APK"] or "{}").get("md5", "未取得")
    send(f"**Manager {state}**\n> 版本 {env['SOURCE']}\n> APK MD5 {digest}\n"
         f"[查看流水线](https://github.com/mingdengink/mdci/actions/runs/{env['GITHUB_RUN_ID']})")


if __name__ == "__main__":
    if sys.argv[1:] == ["notify"]:
        notify(os.environ)
    else:
        publish(payload(os.environ), os.environ["SIGNING_SECRET"])
