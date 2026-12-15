"""Stage installers privately and verify the TOS copy before publication."""
import base64
import os
import re
import time
import uuid

import boto3
from botocore.config import Config
import tos

BUCKET = "mingdeng"
BYTES_PER_MINUTE = 10 * 1024 * 1024
R2_INTERVAL = 30
TIGRIS_INTERVAL = 10
FETCH_TIMEOUT = 30 * 60
# Allow HEAD verification and cleanup before the Actions step is terminated.
FINALIZE_RESERVE = 120


class TransferError(RuntimeError):
    """Safe to display in public workflow logs."""


def relay_client(provider):
    if provider == "tigris":
        endpoint = "https://t3.storage.dev"
    elif provider == "r2":
        account = os.environ.get("R2_ACCOUNT_ID", "")
        if not re.fullmatch("[0-9a-f]{32}", account):
            raise TransferError("Invalid R2 account")
        endpoint = f"https://{account}.r2.cloudflarestorage.com"
    else:
        raise TransferError("Invalid installer relay")
    access = os.environ.get("RELAY_ACCESS_KEY_ID")
    secret = os.environ.get("RELAY_SECRET_ACCESS_KEY")
    if not access or not secret:
        raise TransferError("Missing relay credentials")
    return boto3.client(
        "s3", endpoint_url=endpoint,
        region_name="auto", aws_access_key_id=access,
        aws_secret_access_key=secret,
        config=Config(signature_version="s3v4", s3={"addressing_style": "path"},
                      request_checksum_calculation="when_required",
                      connect_timeout=10, read_timeout=90,
                      retries={"mode": "standard", "total_max_attempts": 3}),
    )


def wait(seconds, deadline):
    if time.monotonic() + seconds >= deadline:
        raise TransferError("TOS fetch timed out")
    time.sleep(seconds)
    if time.monotonic() >= deadline:
        raise TransferError("TOS fetch timed out")


def first_poll_delay(size, provider="r2"):
    if provider == "tigris":
        # Tokyo to Shanghai took 27-43 s for 32 MiB, including queue time.
        return max(10, min(120, (size + 1024**2 - 1) // 1024**2))
    return ((size + BYTES_PER_MINUTE - 1) // BYTES_PER_MINUTE) * 60


def poll(client, task_id, deadline, delay, interval=R2_INTERVAL):
    wait(delay, deadline)
    errors = 0
    while True:
        try:
            state = client.get_fetch_task(BUCKET, task_id).state
        except tos.exceptions.TosError as exc:
            status = getattr(exc, "status_code", 0)
            if status and status < 500 and status not in (408, 429):
                raise
            errors += 1
            if errors >= 5:
                raise TransferError("TOS status unavailable after retries") from None
        else:
            errors = 0
            # TOS documents Succeed but also uses Success in example responses.
            # Callback delivery is independent of the object verification below.
            if state in ("Succeed", "Success", "FetchSuccessCallBackError"):
                return "Succeed"
            if state == "Failed":
                return state
        # GetFetchTask exposes no byte counts. The first delay includes rounding
        # and queue time, so it cannot be used to infer transfer speed.
        wait(interval, deadline)


def submit_once(client, key, url, meta, checksum):
    # This SDK retries POST on transport errors even if TOS accepted the task.
    # Each installer owns its client. Restore retries for GET/HEAD afterwards.
    retries = client.max_retry_count
    try:
        client.max_retry_count = 0
        return client.put_fetch_task(
            BUCKET, key, url, acl=tos.ACLType.ACL_Private, meta=meta,
            content_md5=checksum, ignore_same_key=True,
        )
    finally:
        client.max_retry_count = retries


def transfer(client, stage, path, key, size, meta, crc64, *, provider="r2", deadline=None):
    if deadline is None:
        deadline = time.monotonic() + FETCH_TIMEOUT
    deadline -= FINALIZE_RESERVE
    # Separate attempts never share temporary objects, even after cancellation.
    temp = dict(Bucket=BUCKET, Key=f"mdci-tmp/{uuid.uuid4().hex}/{path.name}")
    checksum = base64.b64encode(bytes.fromhex(meta["md5"])).decode()
    try:
        with path.open("rb") as stream:
            result = stage.put_object(**temp, Body=stream, ContentMD5=checksum)
        if result["ETag"].strip('"').lower() != meta["md5"]:
            raise TransferError("Relay checksum mismatch")

        delay = first_poll_delay(size, provider)
        interval = TIGRIS_INTERVAL if provider == "tigris" else R2_INTERVAL
        for attempt in range(3):
            if attempt:
                wait(30 * attempt, deadline)
            if time.monotonic() + delay >= deadline:
                raise TransferError("Insufficient time remaining for another fetch")
            url = stage.generate_presigned_url("get_object", Params=temp, ExpiresIn=FETCH_TIMEOUT + 300)
            print(f"Submitting TOS fetch (attempt {attempt + 1}/3)", flush=True)
            job = submit_once(client, key, url, meta, checksum)
            if not job.task_id:
                raise TransferError("No TOS task ID returned")
            print(f"First status check in {delay} s", flush=True)
            # A failed status query must not enqueue another transfer.
            if poll(client, job.task_id, deadline, delay, interval) == "Succeed":
                break
        else:
            raise TransferError("TOS fetch failed after three attempts")

        head = client.head_object(BUCKET, key)
        actual = {k.lower(): v for k, v in head.meta.items()}
        if (head.content_length != size or head.hash_crc64_ecma != crc64
                or any(actual.get(k) != v for k, v in meta.items())):
            raise TransferError("TOS checksum, size or metadata mismatch")
    finally:
        # The SDK retries transient errors. Never publish a receipt before cleanup.
        stage.delete_object(**temp)
