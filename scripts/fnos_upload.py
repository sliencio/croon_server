"""上传同版本的双架构安装包到飞牛开发者中心，保留草稿。"""
import hashlib
import json
import os
import re
import sys
import tarfile
import time
import uuid
from pathlib import Path
from urllib.error import HTTPError
from urllib.request import HTTPRedirectHandler, Request, build_opener

ROOT = "https://developer.fnnas.com/console/api/v1/applications/uploads"
STORE_NAME = "croon-server"
BLOCK = 512 * 1024


class NoRedirect(HTTPRedirectHandler):
    def redirect_request(self, *args):
        return None


def request(method, path="", body=None, *, application=False):
    headers = {"Cookie": os.environ["FNOS_COOKIE"].strip(),
               "Origin": "https://developer.fnnas.com"}
    if isinstance(body, bytes):
        headers["Content-Type"] = "application/octet-stream"
        headers["X-Chunk-SHA256"] = hashlib.sha256(body).hexdigest()
    elif body is not None:
        headers["Content-Type"] = "application/json"
        body = json.dumps(body).encode()
    base = ROOT.removesuffix("/uploads") if application else ROOT
    req = Request(base + path, body, headers, method=method)
    for attempt in range(3):
        try:
            with build_opener(NoRedirect).open(req, timeout=120) as response:
                result = json.load(response)
        except HTTPError as exc:
            if exc.code in (401, 403):
                raise RuntimeError("请检查飞牛应用权限并更新 FNOS_COOKIE") from None
            if method != "PUT" or (exc.code != 429 and exc.code < 500):
                raise RuntimeError(f"上传接口 HTTP {exc.code}") from None
        except OSError:
            if method != "PUT":
                raise RuntimeError("网络异常，请先核对开发者后台上传状态") from None
        else:
            code = result.get("code")
            if code == 0:
                return result.get("data")
            if code == 10002:
                raise RuntimeError("登录过期，请更新 FNOS_COOKIE")
            if method != "PUT" or code != 15004:
                raise RuntimeError(f"飞牛接口错误码 {code}，请检查后台")
        time.sleep(2 ** attempt)
    raise RuntimeError("分片上传重试失败")


def fingerprint(file):
    state = bytes(32)
    with file.open("rb") as stream:
        while block := stream.read(BLOCK):
            state = hashlib.sha256(state + hashlib.sha256(block).digest()).digest()
    return state.hex()


def upload(file, app, batch):
    size = file.stat().st_size
    task = request("POST", body=dict(application_id=app, batch_id=batch,
                   filename=file.name, size=size, fingerprint=fingerprint(file)))
    uid = task["upload_id"]
    if not re.fullmatch(r"[\w-]+", uid):
        raise RuntimeError("上传任务编号异常")
    path = "/" + uid
    completed = False
    for _ in range(180):
        if task.get("application_id") not in (None, app):
            raise RuntimeError("应用编号不一致")
        if task["state"] == "succeeded":
            print(file.name, "上传解析成功")
            return
        if task["state"] != "running":
            reason = str(task.get("error_reason") or "")
            detail = reason if re.fullmatch(r"[a-zA-Z0-9_-]+", reason) else "请查看开发者后台"
            raise RuntimeError(f"{file.name} 解析失败，错误码 {task.get('error_code')}，{detail}")
        if task.get("stage") == "chunk_receive" and not completed:
            chunk = task["chunk_size"]
            if not (BLOCK <= chunk <= 32 * 1024 ** 2 and chunk % BLOCK == 0
                    and task["total_chunks"] == (size + chunk - 1) // chunk):
                raise RuntimeError("分片参数异常")
            done = set(task.get("uploaded") or [])
            with file.open("rb") as stream:
                for i in range(task["total_chunks"]):
                    if i not in done:
                        stream.seek(i * chunk)
                        request("PUT", f"{path}/chunks/{i}", stream.read(chunk))
            request("POST", path + "/complete", {})
            completed = True
        time.sleep(3)
        task = request("GET", path)
    raise RuntimeError("等待飞牛解析超时，请检查开发者中心")


def check_app(app, history=False):
    if history:
        find_registration()
    info = request("GET", "/" + app, application=True)
    if history:
        show_history(app)
    if not isinstance(info, dict):
        raise RuntimeError("应用详情格式异常")
    for key in ("application", "app", "base", "detail"):
        if isinstance(info.get(key), dict):
            info = info[key]
            break
    name = next((info[k] for k in ("app_name", "appName", "appname", "package_name")
                 if info.get(k)), "")
    if not re.fullmatch(r"[a-zA-Z0-9._-]{1,80}", name):
        raise RuntimeError("无法读取登记包名")
    print("飞牛登记包名", name, "商店包名", STORE_NAME)
    if name != STORE_NAME:
        raise RuntimeError("飞牛应用与商店包名不一致，请核对 FNOS_APP_ID")


def find_registration():
    result = request("GET", "?keyword=" + STORE_NAME + "&page=1&page_size=100", application=True)
    if isinstance(result, dict):
        result = next((v for v in result.values() if isinstance(v, list)), [])
    ids = set()
    for item in result or []:
        if not isinstance(item, dict):
            continue
        if STORE_NAME in (item.get("app_name"), item.get("appName"), item.get("appname"), item.get("package_name")):
            uid = item.get("application_id") or item.get("app_id") or item.get("uid") or item.get("id")
            if isinstance(uid, str) and re.fullmatch(r"app_[a-zA-Z0-9_-]+", uid):
                ids.add(uid)
    if len(ids) == 1:
        print("同名应用记录", ids.pop())
    else:
        print("同名应用记录数量", len(ids))


def show_history(app):
    tasks = request("GET", "?application_id=" + app)
    if isinstance(tasks, dict):
        tasks = next((v for v in tasks.values() if isinstance(v, list)), [])
    for task in (tasks or [])[:5]:
        if not isinstance(task, dict) or not task.get("error_code"):
            continue
        reason = str(task.get("error_reason") or "")
        reason = re.sub(r"[^\u4e00-\u9fffA-Za-z0-9 .,:()，：_-]", " ", reason)[:160]
        print("历史上传错误", task["error_code"], reason)


def verify_package(file, platform):
    with tarfile.open(file, "r:gz") as package:
        manifest = package.extractfile("manifest").read().decode("utf8")
    for field, expected in (("appname", STORE_NAME), ("platform", platform)):
        values = [value.strip() for line in manifest.splitlines()
                  for key, sep, value in [line.partition("=")] if sep and key.strip() == field]
        if values != [expected]:
            raise RuntimeError(f"{file.name} 的 {field} 必须为 {expected}，停止上传")


def main():
    app = os.environ["FNOS_APP_ID"].strip()
    if not re.fullmatch(r"[\w-]+", app) or not os.environ["FNOS_COOKIE"].strip():
        raise RuntimeError("请配置 FNOS_APP_ID 和 FNOS_COOKIE")
    if sys.argv[1:] == ["--check"]:
        return check_app(app, history=True)
    check_app(app)
    batch = "batch_" + uuid.uuid4().hex
    files = {Path("signed") / f"croon-server_{os.environ['VERSION']}_{arch}.fpk": platform
             for arch, platform in (("x86_64", "x86"), ("arm64", "arm"))}
    for file, platform in files.items():
        verify_package(file, platform)
    for file in files:
        upload(file, app, batch)


if __name__ == "__main__":
    try:
        main()
    except RuntimeError as exc:
        sys.exit(str(exc))
    except Exception as exc:
        sys.exit(f"上传失败，请核对配置和接口格式（{type(exc).__name__}）")
