import os
import shutil
import subprocess
import tempfile
import unittest
from pathlib import Path

from types import SimpleNamespace
from retain import list_tags, obsolete

CURRENT = "sha256:" + "a" * 64
PREVIOUS = "sha256:" + "b" * 64
OLD = "sha256:" + "c" * 64


class RetentionTest(unittest.TestCase):
    def test_registry_pagination(self):
        rows = [SimpleNamespace(tag=str(i), digest=OLD) for i in range(201)]
        for header in (None, "0-99/201"):
            def fetch(offset):
                return SimpleNamespace(body=rows[offset:offset + 100], content_range=header)
            self.assertEqual(len(list_tags(fetch)), 201)
        with self.assertRaises(ValueError):
            list_tags(lambda _: SimpleNamespace(body=rows[:100], content_range=None))

    def test_protected_newer_and_unmanaged_tags(self):
        tags = {"v2026.1214.10": CURRENT, "v2026.1214.9": PREVIOUS,
                "v2026.1214.8": OLD, "v2026.1214.11": OLD,
                "check-1-1": OLD, "manual": OLD}
        discard = list(obsolete(tags, [CURRENT, PREVIOUS], "v2026.1214.10", CURRENT))
        self.assertEqual(discard, [("v2026.1214.8", OLD), ("check-1-1", OLD)])
        for keep in ([], [PREVIOUS], [CURRENT, "missing"], [CURRENT, PREVIOUS, OLD]):
            with self.assertRaises(ValueError):
                list(obsolete(tags, keep, "v2026.1214.10", CURRENT))


class DeployTest(unittest.TestCase):
    def test_forced_command_and_output_privacy(self):
        bash = shutil.which("bash") if os.name != "nt" else r"C:\Program Files\Git\bin\bash.exe"
        if not bash or not Path(bash).exists():
            self.skipTest("bash unavailable")
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            shutil.copyfile(Path(__file__).with_name("deploy.sh"), root / "deploy.sh")
            stub = root / "ssh"
            stub.write_text("""#!/bin/bash
echo "private-host" >&2
echo "$*" > called
echo "kaoyan_manager $SOURCE ready"
echo "retain $DIGEST"
exit "$STATUS"
""", newline="\n")
            stub.chmod(0o700)
            for source, digest, status, success in [
                    ("main", CURRENT, "0", False), ("v1.2.3", "invalid", "0", False),
                    ("v1.2.3", CURRENT, "1", False), ("v1.2.3", CURRENT, "0", True)]:
                env = dict(os.environ, RUNNER_TEMP=".", DEPLOY_HOST="private-host",
                           KNOWN_HOSTS="mock-host-key", DEPLOY_KEY="mock-ssh-key",
                           SOURCE=source, DIGEST=digest, STATUS=status, PROJECT="kmanager")
                result = subprocess.run([bash, "-c", 'export PATH="$PWD:$PATH"; bash deploy.sh'],
                                        cwd=root, env=env, capture_output=True, text=True)
                self.assertEqual(result.returncode == 0, success, result.stderr)
                for value in ("private-host", "mock-host-key", "mock-ssh-key"):
                    self.assertNotIn(value, result.stdout + result.stderr)
                call = root / "called"
                if source == "main" or digest == "invalid":
                    self.assertFalse(call.exists())
                else:
                    self.assertIn("StrictHostKeyChecking=yes", call.read_text())
                    self.assertIn(f"mddeploy@private-host {source} {digest} swr", call.read_text())
                    call.unlink()
                self.assertEqual((root / "retain.txt").exists(), success)

    def test_push_verifies_revision_and_emits_only_digest(self):
        bash = shutil.which("bash") if os.name != "nt" else r"C:\Program Files\Git\bin\bash.exe"
        if not bash or not Path(bash).exists():
            self.skipTest("bash unavailable")
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            shutil.copyfile(Path(__file__).with_name("push.sh"), root / "push.sh")
            for tool, script in {
                "docker": """case "$1" in
login) cat >/dev/null ;;
buildx)
 if [[ $5 == --format ]]; then echo "$REV"; exit 0; fi
 if [[ $MODE == missing ]]; then echo 'manifest unknown' >&2; exit 1; fi
 echo "Digest: $D" ;;
tag) echo "$3" > tagged ;;
push) echo "digest: $D size: 100" ;;
*) exit 1 ;;
esac""",
                "jq": "cat",
                "git": "echo current",
                "timeout": 'shift 2; "$@"',
            }.items():
                stub = root / tool
                stub.write_text("#!/bin/bash\n" + script + "\n", newline="\n")
                stub.chmod(0o700)
            for mode, rev, source, ok in [("existing","wrong","v1.0.0",False),
                                          ("existing","current","v1.0.0",True),
                                          ("missing","current","v1.0.0",True),
                                          ("missing","current","main",True)]:
                env = dict(os.environ, PROJECT="server", SOURCE=source, BUILD_ID="check-1-1",
                           USERNAME="example", PASSWORD="dummy", D=CURRENT, REV=rev,
                           MODE=mode, GITHUB_OUTPUT="out")
                r = subprocess.run([bash, "-c", 'export PATH="$PWD:$PATH"; bash push.sh'],
                                   cwd=root, env=env, capture_output=True, text=True)
                self.assertEqual(r.returncode == 0, ok, r.stderr)
                if ok:
                    self.assertEqual((root / "out").read_text().strip(), "digest="+CURRENT)
                    (root / "out").unlink()
                if mode == "missing":
                    tag = source if source != "main" else "check-1-1"
                    self.assertEqual((root / "tagged").read_text().strip(),
                                     "swr.ap-southeast-1.myhuaweicloud.com/mingdeng/tutor_server:" + tag)
