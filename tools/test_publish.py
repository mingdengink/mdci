import hashlib
import hmac
import json
import os
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch, Mock
from zipfile import ZipFile

import publish
import upload


class ManagerReleaseTest(unittest.TestCase):
    def setUp(self):
        self.env = dict(COMMIT="a" * 40, SOURCE="v1.4.30", GITHUB_RUN_ID="42")
        for target, name in [("apk", "app-arm64-v8a-release.apk"), ("msix", "manager.msix")]:
            self.env[target.upper()] = json.dumps(dict(
                key=f"internal/manager/{target}/check-42-1/{name}",
                md5="b" * 32, release="1.4.30", commit=self.env["COMMIT"]))

    def test_missing_or_mixed_packages(self):
        for change in [dict(APK=""), dict(MSIX=""), dict(SOURCE="main"), dict(COMMIT="f"*40),
                       dict(GITHUB_RUN_ID="43"), dict(SOURCE="v1.4.31")]:
            with self.assertRaises(ValueError):
                publish.payload(self.env | change)

    @patch("publish.time.sleep")
    @patch.dict(os.environ, MANAGER_RELEASE_URL="https://example.invalid/test/publish")
    @patch("publish.http.client.HTTPSConnection")
    def test_signed_retry(self, connect, sleep):
        body = publish.payload(self.env)
        secret = "$!*x" * 12
        client = connect.return_value
        client.getresponse.side_effect = [OSError(), Mock(status=503), Mock(status=204)]
        publish.publish(body, secret)
        self.assertEqual(client.request.call_count, 3)
        method, path, raw, headers = client.request.call_args.args
        connect.assert_called_with("example.invalid", timeout=35)
        self.assertEqual((method, path, raw), ("POST", "/test/publish", body))
        expected = hmac.digest(secret.encode(), headers["X-Release-Timestamp"].encode() + b"." + raw, "sha256")
        self.assertEqual(expected.hex(), headers["X-Release-Signature"])

    @patch("publish.http.client.HTTPSConnection")
    def test_invalid_url_never_connects_or_leaks(self, connect):
        for url in ("", "http://example.invalid/send", "https://user@example.invalid/test",
                    "https://example.invalid/test?key=private", "https://example.invalid:bad/test"):
            with patch.dict(os.environ, MANAGER_RELEASE_URL=url), self.assertRaises(SystemExit) as error:
                publish.publish(b"{}", "s" * 48)
            self.assertEqual(str(error.exception), "Missing or invalid release endpoint")
        connect.assert_not_called()

    @patch.dict(os.environ, MANAGER_RELEASE_URL="https://example.invalid/test/publish")
    @patch("publish.http.client.HTTPSConnection")
    def test_conflict_and_false_success(self, connect):
        for code in (409, 200, 302, 401):
            connect.return_value.getresponse.return_value.status = code
            with self.assertRaises(SystemExit):
                publish.publish(publish.payload(self.env), "s"*48)
        self.assertEqual(connect.call_count, 4)

    @patch("relay.time.sleep")
    @patch("upload.relay_client")
    @patch("upload.tos.TosClientV2")
    @patch("upload.subprocess.check_output")
    @patch("upload.apk_info")
    def test_both_uploads(self, apk, commit, client, stage, sleep):
        client.return_value.get_fetch_task.return_value.state = "Succeed"
        commit.return_value = self.env["COMMIT"]
        with tempfile.TemporaryDirectory() as tmp, patch.dict(os.environ, self.env):
            original = Path.cwd()
            try:
                os.chdir(tmp)
                os.environ.update(BUILD_ID="check-42-1", AK="dummy", SK="dummy",
                                  GITHUB_OUTPUT="out", GITHUB_STEP_SUMMARY="summary")
                for target, file in (("apk", "app/outputs/flutter-apk/app-arm64-v8a-release.apk"),
                                     ("msix", "windows/x64/runner/Release/manager.msix")):
                    path = Path("src/build") / file
                    path.parent.mkdir(parents=True)
                    if target == "apk":
                        path.write_bytes(b"android")
                    else:
                        with ZipFile(path, "w") as z:
                            z.writestr("AppxManifest.xml", '<Package xmlns="urn:test"><Identity Version="1.4.30.0"/></Package>')
                    digest = hashlib.md5(path.read_bytes(), usedforsecurity=False).hexdigest()
                    if target == "apk":
                        apk.return_value = ("1.4.30", digest)
                    os.environ["TARGET"] = target
                    os.environ["INSTALLER_RELAY"] = "TIGRIS"
                    stage.return_value.put_object.return_value = {"ETag": digest}
                    head = client.return_value.head_object.return_value
                    crc = upload.Crc64()
                    crc.update(path.read_bytes())
                    head.hash_crc64_ecma = crc.crc
                    head.content_length = path.stat().st_size
                    head.meta = dict(Md5=digest, Release="1.4.30", Commit=self.env["COMMIT"])
                    upload.upload()
                    stage.assert_called_with("tigris")
                    sleep.assert_called_with(10)
                    head.meta["Md5"] = "wrong"
                    with self.assertRaises(RuntimeError):
                        upload.upload()
                receipts = Path("out").read_text().splitlines()
                self.assertFalse(Path("summary").exists())
                self.assertEqual(len(receipts), 2)
                values = {k.upper(): v for k, v in (line.split("=", 1) for line in receipts)}
                data = json.loads(publish.payload(self.env | values))
                self.assertEqual(data["version"], "1.4.30")
                self.assertEqual(data["apk_md5"], apk.return_value[1])
            finally:
                os.chdir(original)
