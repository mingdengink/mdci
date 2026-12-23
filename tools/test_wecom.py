import json
import os
import unittest
from unittest.mock import patch

from wecom import message


@patch.dict(os.environ, dict(GITHUB_ACTOR="tester", GITHUB_RUN_ID="101", GITHUB_RUN_ATTEMPT="2",
                             GITHUB_SERVER_URL="https://github.com", GITHUB_REPOSITORY="org/tool",
                             PROJECT_NAME="server", RELEASE_VERSION="v2026.1215.2", DEPLOY_ENABLED="true",
                             PLAN="success", BUILD="success", DEPLOY="success", PUBLISH="skipped"))
class Notifications(unittest.TestCase):
    def test_normal(self):
        self.assertIn("发版提醒", message("start"))
        for phase in ("start", "result"):
            self.assertEqual(message(phase).splitlines()[1:3], ["> 服务：tutor_server", "> 版本：v2026.1215.2"])
        text = message("result")
        for word in ("发版完成", "server", "v2026.1215.2", "tester", "101/attempts/2"):
            self.assertIn(word, text)
        self.assertNotIn("SWR", text)
        self.assertNotIn("服务部署及健康检查通过", text)

    @patch("wecom.github")
    def test_failed_legs(self, api):
        os.environ.update(BUILD="failure", PROJECT_NAME="manager", PUBLISH="failure")
        api.side_effect = [{"jobs": [dict(name="build (apk)", id=1, conclusion="failure",
                                         steps=[dict(name="Upload private installer", conclusion="failure")]),
                                    dict(name="publish-manager", id=2, conclusion="failure")]},
                           [{"message": "private-token"}, {"message": "TOS fetch timed out"}],
                           [{"message": "Missing or inconsistent apk upload"}]]
        text = message("result")
        for word in ("发版失败", "Upload private installer", "TOS fetch timed out", "publish-manager"):
            self.assertIn(word, text)
        self.assertEqual(text.splitlines()[1:3], ["> 服务：tutor_manager", "> 版本：v2026.1215.2"])
        self.assertNotIn("private-token", text)

    @patch("wecom.github", side_effect=OSError)
    def test_plan_failure_without_api(self, api):
        os.environ.update(PLAN="failure", BUILD="skipped", DEPLOY="skipped")
        self.assertIn("版本解析失败", message("result"))

    def test_manager(self):
        os.environ.update(PROJECT_NAME="manager", PUBLISH="success",
                          APK=json.dumps(dict(release="1.2.3", md5="a" * 32)))
        text = message("result")
        self.assertIn("发版完成", text)
        self.assertIn("> 版本：v2026.1215.2", text)
        for word in ("managerAppVersion", "MD5", "a" * 32, "1.2.3", "版本配置"):
            self.assertNotIn(word, text)

    def test_service_names(self):
        for project in ("manager", "server", "client", "website", "aistudio", "apk", "msix",
                        "kserver", "kmanager"):
            service = "kaoyan_" + project[1:] if project.startswith("k") else "tutor_" + project
            with self.subTest(project=project), patch.dict(os.environ, PROJECT_NAME=project):
                for phase in ("start", "result"):
                    self.assertEqual(message(phase).splitlines()[1], "> 服务：" + service)
                os.environ["BUILD"] = "cancelled"
                self.assertEqual(message("result").splitlines()[1], "> 服务：" + service)
