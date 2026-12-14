"""Publish signed installers to private, per-run TOS keys."""
import hashlib
import os
import re
from pathlib import Path

import tos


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
        meta={"md5": digest.hexdigest()}, enable_checkpoint=False,
    )
    if client.head_object(bucket, key).content_length != size:
        raise RuntimeError("Upload verification failed")
    if target == "apk":
        with open(os.environ["GITHUB_STEP_SUMMARY"], "a", encoding="utf-8") as f:
            print("managerAppApkMD5 =", digest.hexdigest(), file=f)


if __name__ == "__main__":
    try:
        upload()
    except tos.exceptions.TosServerError as error:
        raise SystemExit(f"TOS rejected upload or verification ({error.status_code})") from None
