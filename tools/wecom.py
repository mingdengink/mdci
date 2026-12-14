import hashlib
import json
import os
import re
import subprocess
import sys
from pathlib import Path
from urllib.request import Request, urlopen


def apk_info(apk):
    tools = Path(os.environ["ANDROID_HOME"]) / "build-tools"
    binary = "aapt.exe" if os.name == "nt" else "aapt"
    aapt = max((p for p in tools.glob("*/" + binary) if re.fullmatch(r"[0-9]+(?:[.][0-9]+)*", p.parent.name)),
               key=lambda p: tuple(map(int, p.parent.name.split("."))))
    info = subprocess.check_output([aapt, "dump", "badging", apk], stderr=subprocess.DEVNULL)
    match = re.search(rb"versionName='([0-9]+[.][0-9]+[.][0-9]+)'", info)
    if not match:
        raise SystemExit("Invalid APK version")
    digest = hashlib.md5(usedforsecurity=False)
    with apk.open("rb") as stream:
        for block in iter(lambda: stream.read(1024 * 1024), b""):
            digest.update(block)
    return match[1].decode(), digest.hexdigest()


def message(phase):
    env = os.environ
    run = f"{env['GITHUB_SERVER_URL']}/{env['GITHUB_REPOSITORY']}/actions/runs/{env['GITHUB_RUN_ID']}"
    project, source = env["PROJECT"], env["SOURCE"]
    if phase == "apk":
        version, digest = apk_info(Path("src/build/app/outputs/flutter-apk/app-arm64-v8a-release.apk"))
        lines = ["**✅ Manager APK 打包完成**", f"> managerAppVersion = {version}",
                 f"> managerAppApkMD5 = {digest}", "> arm64 · TOS 上传结果请查看流水线"]
    else:
        service = "tutor_" + ("webapp" if project == "client" else project)
        deploy = env.get("DEPLOYING") == "true"
        action = "发版" if deploy else "镜像构建"
        title = {"start": f"🚀 {action}提醒", "success": f"✅ {action}完成",
                 "failure": f"❌ {action}失败", "cancelled": f"⏹ {action}取消"}[phase]
        tag = env["BUILD_ID"] if source == "main" else source
        mode = "部署并检查服务" if deploy else "仅构建，不部署"
        lines = [f"**{title}**", f"> 服务：**{service}:{source}**", f"> SWR：{tag} · {mode}"]
        if Path("src/.git/HEAD").exists():
            note = subprocess.run(["git", "-C", "src", "log", "-1", "--format=%s"],
                                  capture_output=True).stdout.decode(errors="replace").strip()
            if note:
                lines.append(f"> 说明：{note[:300]}")
    lines.extend([f"> 触发人：{env['GITHUB_ACTOR']}", f"[查看流水线]({run})"])
    return "\n".join(lines)


def send(text):
    data = json.dumps({"msgtype": "markdown", "markdown": {"content": text}}).encode()
    url = "https://qyapi.weixin.qq.com/cgi-bin/webhook/send?key=" + os.environ["WEBHOOK"]
    try:
        with urlopen(Request(url, data, {"Content-Type": "application/json"}), timeout=15) as response:
            code = json.load(response)["errcode"]
    except Exception:
        raise SystemExit("WeCom request failed") from None
    if code != 0:
        raise SystemExit(f"WeCom rejected notification ({code})")


if __name__ == "__main__":
    send(message(sys.argv[1]))
