import base64
import hashlib
import json
from pathlib import Path
from types import SimpleNamespace
import tempfile
import unittest
from unittest.mock import Mock, patch

import requests

import relay


class TransferTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.path = Path(tmp.name) / "installer.apk"
        self.path.write_bytes(b"fixture")
        self.md5 = hashlib.md5(b"fixture", usedforsecurity=False)
        self.meta = dict(md5=self.md5.hexdigest(), release="1.2.3", commit="a" * 40)
        self.key = "internal/manager/apk/check-1-1/installer.apk"
        self.r2, self.tos = Mock(), Mock()
        self.r2.put_object.return_value = {"ETag": '"' + self.meta["md5"] + '"'}
        self.tos.put_fetch_task.return_value.task_id = "id"
        self.tos.head_object.return_value = SimpleNamespace(content_length=7, meta=self.meta, hash_crc64_ecma=123)
        self.now = 0
        self.delays = []
        clock = patch.object(relay, "time", Mock(sleep=self.sleep, monotonic=lambda: self.now))
        clock.start()
        self.addCleanup(clock.stop)

    def sleep(self, seconds):
        self.delays.append(seconds)
        self.now += seconds

    def transfer(self, *states):
        self.tos.get_fetch_task.side_effect = [
            SimpleNamespace(state=v) if isinstance(v, str) else v for v in states]
        relay.transfer(self.tos, self.r2, self.path, self.key, 7, self.meta, 123)

    def test_poll_schedule_and_integrity(self):
        self.transfer("Running", relay.tos.exceptions.TosClientError("timeout"), "Succeed")
        self.assertEqual(self.delays, [60, 30, 30])
        self.tos.put_fetch_task.assert_called_once()
        obj = self.r2.put_object.call_args.kwargs
        self.assertTrue(obj["Key"].startswith("mdci-tmp/"))
        checksum = base64.b64encode(self.md5.digest()).decode()
        self.assertEqual(obj["ContentMD5"], checksum)
        self.assertEqual(self.tos.put_fetch_task.call_args.kwargs["content_md5"], checksum)
        self.r2.delete_object.assert_called_once_with(Bucket=obj["Bucket"], Key=obj["Key"])

    def test_retry_new_task_only_on_confirmed_failure(self):
        self.transfer("Failed", "Succeed")
        self.assertEqual(self.delays, [60, 30, 60])
        self.assertEqual(self.r2.generate_presigned_url.call_count, 2)
        self.r2.put_object.assert_called_once()
        self.tos.head_object.assert_called_once_with(relay.BUCKET, self.key)

    def test_exhausted(self):
        with self.assertRaises(relay.TransferError):
            self.transfer("Failed", "Failed", "Failed")
        self.tos.head_object.assert_not_called()
        self.r2.delete_object.assert_called_once()

    def test_timeout_no_duplicate(self):
        with patch.object(relay, "FETCH_TIMEOUT", relay.FINALIZE_RESERVE + 110), self.assertRaises(relay.TransferError):
            self.transfer("Running", "Running")
        self.assertEqual(self.delays, [60, 30])
        self.tos.put_fetch_task.assert_called_once()
        self.r2.delete_object.assert_called_once()

    def test_staging_consumes_shared_upload_budget(self):
        self.assertEqual(relay.FETCH_TIMEOUT, 1800)
        def slow_put(**kwargs):
            self.now += 1630
            return {"ETag": self.meta["md5"]}
        self.r2.put_object.side_effect = slow_put
        with self.assertRaisesRegex(relay.TransferError, "Insufficient time"):
            self.transfer("Succeed")
        self.tos.put_fetch_task.assert_not_called()
        self.r2.delete_object.assert_called_once()

    def test_corrupt_r2(self):
        self.r2.put_object.return_value["ETag"] = "wrong"
        with self.assertRaises(relay.TransferError):
            self.transfer()
        self.tos.put_fetch_task.assert_not_called()
        self.r2.delete_object.assert_called_once()

    def test_bad_length(self):
        self.tos.head_object.return_value.content_length = 8
        with self.assertRaises(relay.TransferError):
            self.transfer("Succeed")
        self.r2.delete_object.assert_called_once()

    def test_cleanup_failure_blocks_receipt(self):
        self.r2.delete_object.side_effect = OSError()
        with self.assertRaises(OSError):
            self.transfer("Succeed")

    def test_status_unavailable_does_not_resubmit(self):
        with self.assertRaises(relay.TransferError):
            self.transfer(*[relay.tos.exceptions.TosClientError("timeout") for _ in range(5)])
        self.tos.put_fetch_task.assert_called_once()
        self.assertEqual(self.delays, [60, 30, 30, 30, 30])
        self.r2.delete_object.assert_called_once()

    def test_sdk_does_not_repeat_post_on_lost_response(self):
        client = relay.tos.TosClientV2("dummy", "dummy", "tos-cn-shanghai.volces.com",
                                       "cn-shanghai", max_retry_count=2)
        self.r2.generate_presigned_url.return_value = "https://example.invalid/sample"
        with patch.object(client.session, "request", side_effect=requests.ReadTimeout("lost")) as request:
            with self.assertRaises(relay.tos.exceptions.TosClientError):
                relay.transfer(client, self.r2, self.path, self.key, 7, self.meta, 123)
        request.assert_called_once()
        self.assertEqual(client.max_retry_count, 2)
        self.r2.delete_object.assert_called_once()

    def test_success_variants_still_require_verified_object(self):
        self.tos.head_object.return_value.hash_crc64_ecma = 0
        for state in ("Success", "FetchSuccessCallBackError"):
            with self.subTest(state=state), self.assertRaisesRegex(relay.TransferError, "checksum"):
                self.transfer(state)
        self.assertEqual(self.tos.head_object.call_count, 2)
        self.assertEqual(self.tos.put_fetch_task.call_count, 2)

    def test_submit_error_cleans_source(self):
        self.tos.put_fetch_task.side_effect = relay.tos.exceptions.TosClientError("unavailable")
        with self.assertRaises(relay.tos.exceptions.TosClientError):
            self.transfer()
        self.r2.delete_object.assert_called_once()
        self.tos.get_fetch_task.assert_not_called()

    def test_wrong_data_with_correct_metadata(self):
        self.tos.head_object.return_value.hash_crc64_ecma = 124
        with self.assertRaises(relay.TransferError):
            self.transfer("Succeed")
        self.r2.delete_object.assert_called_once()

    def test_real_sdk_request_body_and_response(self):
        client = relay.tos.TosClientV2("dummy", "dummy", "tos-cn-shanghai.volces.com", "cn-shanghai")
        self.r2.generate_presigned_url.return_value = "https://example.invalid/sample?sig=fake"
        submitted = Mock(status=200, headers={})
        submitted.json_read.return_value = {"TaskId": "task"}
        finished = Mock(status=200, headers={})
        finished.json_read.return_value = {"State": "Succeed"}
        head = Mock(status=200, headers={
            "content-length": "7", "x-tos-hash-crc64ecma": "123",
            **{"x-tos-meta-" + k: v for k, v in self.meta.items()},
        })
        with patch.object(client, "_req", side_effect=[submitted, finished, head]) as request:
            relay.transfer(client, self.r2, self.path, self.key, 7, self.meta, 123)
        submit, poll, verify = request.call_args_list
        body = json.loads(submit.kwargs["data"])
        self.assertEqual(body["ContentMD5"], base64.b64encode(self.md5.digest()).decode())
        self.assertEqual(body["Object"], self.key)
        self.assertTrue(body["IgnoreSameKey"])
        self.assertEqual(submit.kwargs["headers"]["x-tos-meta-md5"], self.meta["md5"])
        self.assertEqual(poll.kwargs["params"]["taskId"], "task")
        self.assertEqual(self.delays, [60])

    def test_first_poll_rounds_up(self):
        mib = 1024 * 1024
        for size, minutes in [(1, 1), (10 * mib, 1), (10 * mib + 1, 2), (20 * mib, 2),
                              (21468896, 3), (64 * mib, 7)]:
            with self.subTest(size=size):
                self.assertEqual(relay.first_poll_delay(size), minutes * 60)

    def test_no_resubmission_when_first_poll_cannot_fit(self):
        with patch.object(relay, "FETCH_TIMEOUT", relay.FINALIZE_RESERVE + 140), self.assertRaises(relay.TransferError):
            self.transfer("Failed")
        self.tos.put_fetch_task.assert_called_once()
        self.r2.delete_object.assert_called_once()

    def test_poll_without_byte_progress_uses_minimum_interval(self):
        self.tos.get_fetch_task.side_effect = [
            SimpleNamespace(state=state) for state in ["Running"] * 5 + ["Succeed"]]
        delay = relay.first_poll_delay(64 * 1024 * 1024)
        self.assertEqual(relay.poll(self.tos, "task", 3600, delay), "Succeed")
        self.assertEqual(self.delays, [420, 30, 30, 30, 30, 30])

    def test_tigris_schedule_and_retry(self):
        mib = 1024**2
        for size, seconds in [(1, 10), (32 * mib, 32), (32 * mib + 1, 33), (250 * mib, 120)]:
            self.assertEqual(relay.first_poll_delay(size, "tigris"), seconds)
        self.tos.get_fetch_task.side_effect = [
            SimpleNamespace(state=v) for v in ("Failed", "Running", "Succeed")]
        relay.transfer(self.tos, self.r2, self.path, self.key, 7, self.meta,
                       123, provider="tigris")
        self.assertEqual(self.delays, [10, 30, 10, 10])
        self.assertEqual(self.tos.put_fetch_task.call_count, 2)
        self.r2.delete_object.assert_called_once()

    def test_relay_selection(self):
        with patch.dict(relay.os.environ, {}, clear=True):
            for name in ("unknown", "", "r2", "tigris"):
                with self.assertRaises(relay.TransferError):
                    relay.relay_client(name)
            relay.os.environ.update(RELAY_ACCESS_KEY_ID="demo", RELAY_SECRET_ACCESS_KEY="demo")
            self.assertEqual(relay.relay_client("tigris").meta.endpoint_url, "https://t3.storage.dev")
            relay.os.environ["R2_ACCOUNT_ID"] = "a" * 32
            self.assertEqual(relay.relay_client("r2").meta.endpoint_url,
                             "https://" + "a" * 32 + ".r2.cloudflarestorage.com")
