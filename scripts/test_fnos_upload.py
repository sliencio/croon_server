import hashlib
import io
import json
import unittest
from pathlib import Path
from unittest.mock import Mock, patch

import fnos_upload as fn


class UploadTests(unittest.TestCase):
    @patch("fnos_upload.request")
    def test_registration(self, request):
        request.return_value = {"app_name": "other-app"}
        with self.assertRaisesRegex(RuntimeError, "不一致"):
            fn.check_app("app")
        request.return_value = {"app_name": "croon-server"}
        fn.check_app("app")

    @patch("fnos_upload.request")
    def test_replaced_app(self, request):
        request.side_effect = [{"items": [{"package_name": "croon-server", "id": "app_new"}]},
                               RuntimeError("13002")]
        with patch("builtins.print") as log, self.assertRaisesRegex(RuntimeError, "13002"):
            fn.check_app("app_old", history=True)
        log.assert_called_once_with("同名应用记录", "app_new")

    @patch("fnos_upload.tarfile.open")
    def test_platform(self, archive):
        manifest = archive.return_value.__enter__.return_value.extractfile.return_value
        for value in ("x86", "arm", "", "all"):
            manifest.read.return_value = f"appname = croon-server\narch = x86\nplatform = {value}\n".encode()
            if value in ("x86", "arm"):
                fn.verify_package(self.file, value)
            if value != "x86":
                with self.assertRaisesRegex(RuntimeError, "platform"):
                    fn.verify_package(self.file, "x86")

    def test_store_template(self):
        root = Path(__file__).resolve().parents[1] / "packaging/fpk"
        cmd = (root / "cmd/main").read_text(encoding="utf8")
        manifest = (root / "manifest").read_text(encoding="utf8")
        ui = json.loads((root / "app/ui/config").read_text(encoding="utf8"))
        account = json.loads((root / "config/privilege").read_text(encoding="utf8"))
        share = json.loads((root / "config/resource").read_text(encoding="utf8"))["data-share"]["shares"][0]
        name = fn.STORE_NAME
        fields = dict(tuple(x.strip() for x in line.split("=", 1)) for line in manifest.splitlines() if "=" in line)
        self.assertEqual(fields["appname"], name)
        self.assertEqual(fields["platform"], "x86")
        entry = ui[".url"][fields["desktop_applaunchname"]]
        self.assertEqual(entry["gatewayPrefix"], "/app/" + name)
        self.assertEqual(entry["url"], entry["gatewayPrefix"] + "/")
        self.assertIn("/server/croon-server", cmd)
        self.assertIn(entry["gatewayPrefix"], cmd)
        self.assertIn(entry["gatewaySocket"], cmd)
        self.assertEqual(account["username"], name)
        self.assertEqual(account["groupname"], name)
        self.assertEqual(share["name"], name + "/media")
        self.assertIn(name, share["permission"]["rw"])

    def setUp(self):
        self.file = Mock(name="安装包")
        self.file.name = "test.fpk"
        self.file.stat.return_value.st_size = fn.BLOCK + 1
        self.file.open.side_effect = lambda mode: io.BytesIO(bytes(fn.BLOCK) + b"x")

    @patch("fnos_upload.time.sleep")
    @patch("fnos_upload.request")
    def test_resume(self, request, sleep):
        task = dict(upload_id="test", state="running", stage="chunk_queued")
        request.side_effect = [
            task, dict(task, stage="chunk_receive", chunk_size=fn.BLOCK,
                       total_chunks=2, uploaded=[0]), None, None,
            dict(state="succeeded", application_id="app"),
        ]
        fn.upload(self.file, "app", "batch")
        digest = lambda data: hashlib.sha256(data).digest()
        expected = digest(digest(bytes(32) + digest(bytes(fn.BLOCK))) + digest(b"x"))
        self.assertEqual(request.call_args_list[0].kwargs["body"]["fingerprint"], expected.hex())
        self.assertEqual(request.call_args_list[2].args, ("PUT", "/test/chunks/1", b"x"))
        self.assertEqual(request.call_args_list[3].args, ("POST", "/test/complete", {}))

    @patch.dict(fn.os.environ, {"FNOS_COOKIE": "test=mock"})
    @patch("fnos_upload.build_opener")
    def test_session_expired(self, opener):
        opener.return_value.open.return_value = io.BytesIO(json.dumps({"code": 10002}).encode())
        with self.assertRaisesRegex(RuntimeError, "登录过期"):
            fn.request("POST", body={})
        opener.return_value.open.assert_called_once()

    @patch("fnos_upload.request")
    def test_reject_invalid_chunk(self, request):
        request.return_value = dict(upload_id="test", state="running",
                                    stage="chunk_receive", chunk_size=0)
        with self.assertRaisesRegex(RuntimeError, "分片参数异常"):
            fn.upload(self.file, "app", "batch")
        request.assert_called_once()


if __name__ == "__main__":
    unittest.main()
