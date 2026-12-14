"""Publish signed installers to private, per-run TOS keys."""
import hashlib
import json
import os
from pathlib import Path
import re
import subprocess
from xml.etree import ElementTree
from zipfile import ZipFile

import tos

from wecom import apk_info


def upload():
    target = os.environ["TARGET"]
    build = os.environ["BUILD_ID"]
    if not re.fullmatch(r"check-[0-9]+-[0-9]+", build):
        raise ValueError("Invalid build ID")
    path = Path("src/build") / {
        "apk": "app/outputs/flutter-apk/app-arm64-v8a-release.apk",
        "msix": "windows/x64/runner/Release/manager.msix",
    }[target]
    size = path.stat().st_size
    if not size:
        raise ValueError("Empty installer")
    digest = hashlib.md5(usedforsecurity=False)
    with path.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    source = os.environ["SOURCE"]
    commit = subprocess.check_output(["git", "-C", "src", "rev-parse", "HEAD"], text=True).strip()
    if source != "main":
        if target == "apk":
            version, checksum = apk_info(path)
            if checksum != digest.hexdigest():
                raise ValueError("APK changed")
        else:
            with ZipFile(path) as package:
                identity = ElementTree.fromstring(package.read("AppxManifest.xml")).find("{*}Identity")
                version = ".".join(identity.attrib["Version"].split(".")[:3])
        if "v" + version != source:
            raise ValueError("Signed installer does not match tag")
    meta = {"md5": digest.hexdigest(), "release": source.removeprefix("v"), "commit": commit}
    bucket = "mingdeng"
    key = f"internal/manager/{target}/{build}/{path.name}"
    client = tos.TosClientV2(os.environ["AK"], os.environ["SK"],
                             "tos-cn-shanghai.volces.com", "cn-shanghai",
                             socket_timeout=35 * 60, max_retry_count=5)
    # Each workflow attempt has a unique key. Use TOS CRC64 verification
    # and retry short parts independently across long-haul connections.
    client.upload_file(
        bucket, key, str(path), acl=tos.ACLType.ACL_Private,
        part_size=5 * 1024 * 1024, task_num=4,
        meta=meta, enable_checkpoint=False,
    )
    head = client.head_object(bucket, key)
    actual = {k.lower(): v for k, v in head.meta.items()}
    if head.content_length != size or any(actual.get(k) != v for k, v in meta.items()):
        raise RuntimeError("Upload verification failed")
    with open(os.environ["GITHUB_OUTPUT"], "a", encoding="utf-8") as f:
        print(target + "=" + json.dumps(dict(meta, key=key)), file=f)
    if target == "apk":
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as f:
            print("managerAppApkMD5 =", digest.hexdigest(), file=f)


if __name__ == "__main__":
    try:
        upload()
    except tos.exceptions.TosServerError as error:
        raise SystemExit(f"TOS rejected upload or verification ({error.status_code})") from None
