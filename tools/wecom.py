import hashlib
import json
import os
import re
import subprocess
import sys
import time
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


def github(path):
    url = f"https://api.github.com/repos/{os.environ['GITHUB_REPOSITORY']}/{path}"
    request = Request(url, headers={"Authorization": "Bearer " + os.environ["GH_TOKEN"]})
    with urlopen(request, timeout=8) as response:
        return json.load(response)


def failures(run, attempt):
    # Only send fixed workflow step names and known diagnostics, never raw logs.
    jobs = github(f"actions/runs/{run}/attempts/{attempt}/jobs?per_page=100")["jobs"]
    for job in jobs:
        if job["conclusion"] not in ("failure", "timed_out", "startup_failure"):
            continue
        step = next((s["name"] for s in job.get("steps", []) if s["conclusion"] in
                     ("failure", "timed_out")), "任务未完成")
        reason = "执行超时" if job["conclusion"] == "timed_out" else ""
        try:
            for item in github(f"check-runs/{job['id']}/annotations"):
                msg = item.get("message", "").strip()
                if msg in ("Runner disk full", "Dependency download failed", "Gradle build failed",
                           "Build daemon or memory failure", "Signing or signature verification failed",
                           "Service ready, but registry cleanup failed", "Image push failed after retries",
                           "Image revision mismatch", "SSH authentication failed", "SSH connection failed",
                           "Remote deployment failed", "Service not ready", "Image digest mismatch",
                           "TOS fetch timed out", "TOS fetch failed after three attempts",
                           "Invalid installer relay", "Invalid R2 account", "Missing relay credentials",
                           "Relay checksum mismatch", "TOS checksum, size or metadata mismatch",
                           "Release not confirmed after retries", "Missing or inconsistent apk upload",
                           "Missing or inconsistent msix upload", "Release secret not configured",
                           "Missing or invalid release endpoint", "Release tag is no longer latest",
                           "TOS status unavailable after retries", "No TOS task ID returned") or re.fullmatch(
                               r"Release rejected \(HTTP \d{3}\)|TOS rejected upload or verification \(\d{3}\)", msg):
                    reason = msg
                    break
                code = re.search(r"Process completed with exit code (\d+)", msg)
                if code and not reason:
                    reason = "退出码 " + code[1]
        except Exception:
            pass
        yield " · ".join(filter(None, (job["name"], step, reason)))


def message(phase):
    env = os.environ
    run, attempt = env["GITHUB_RUN_ID"], env["GITHUB_RUN_ATTEMPT"]
    source = env.get("SOURCE") or env["RELEASE_VERSION"]
    if not re.fullmatch(r"main|v\d+\.\d+\.\d+", source):
        source = "版本未确认"
    title = "🚀 发版提醒"
    details = []
    if phase == "result":
        stages = {"版本解析": env["PLAN"], "构建或上传": env["BUILD"],
                  "部署或清理": env["DEPLOY"], "版本回写": env["PUBLISH"]}
        failed = [name for name, state in stages.items() if state == "failure"]
        if failed:
            title = "❌ 发版失败"
            try:
                details.extend(failures(run, attempt))
            except Exception:
                pass
            if not details:
                details.append("、".join(failed) + "失败，请查看流水线")
        elif "cancelled" in stages.values() or env["BUILD"] != "success":
            title = "❌ 发版失败"
            details.append("流程已取消或中断")
        else:
            title = "✅ 发版完成"
        if env["PUBLISH"] == "success":
            details.append("Manager 版本配置已更新")
        if env.get("APK") and source != "main":
            apk = json.loads(env["APK"])
            details.extend([f"managerAppVersion = {apk['release']}", f"managerAppApkMD5 = {apk['md5']}"])
    lines = [f"**{title}**", f"> 服务：{env['PROJECT_NAME']}", f"> 版本：{source}"]
    if source == "main" or env.get("DEPLOY_ENABLED") != "true" and env["PROJECT_NAME"] not in ("apk", "msix"):
        lines.append("> 不部署容器")
    if env.get("REVISION"):
        lines.append("> 提交：" + env["REVISION"][:12])
    lines.extend("> " + line for line in details)
    link = f"{env['GITHUB_SERVER_URL']}/{env['GITHUB_REPOSITORY']}/actions/runs/{run}/attempts/{attempt}"
    lines.extend([f"> 触发人：{env['GITHUB_ACTOR']}", f"[查看流水线 #{run}]({link})"])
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
    text = message(sys.argv[1])
    for delay in (0, 3, 8):
        time.sleep(delay)
        try:
            send(text)
            break
        except SystemExit:
            if delay == 8:
                raise
