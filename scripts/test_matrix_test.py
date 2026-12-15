import io
import unittest
import urllib.error
from unittest import mock

import test_matrix


class GitHubRequestTests(unittest.TestCase):
    def setUp(self):
        self.opener = mock.MagicMock()
        for name, value in (
            ("token", mock.Mock(return_value="test-token")),
            ("urllib.request.build_opener", mock.Mock(return_value=self.opener)),
            ("time.sleep", mock.Mock()),
            ("sys.stderr", io.StringIO()),
        ):
            patch = mock.patch("test_matrix." + name, value)
            patch.start()
            self.addCleanup(patch.stop)

    def error(self, code, headers=None):
        return urllib.error.HTTPError("https://example.invalid", code, "test error", headers or {}, None)

    def test_transient_api_error(self):
        self.opener.open.side_effect = [self.error(502), io.BytesIO(b'{"jobs": []}')]

        self.assertEqual(test_matrix.api("/jobs"), {"jobs": []})
        self.assertEqual(self.opener.open.call_count, 2)
        test_matrix.time.sleep.assert_called_once_with(2)
        request = self.opener.open.call_args.args[0]
        self.assertEqual(request.get_header("Authorization"), "Bearer test-token")
        self.assertEqual(self.opener.open.call_args.kwargs["timeout"], test_matrix.TIMEOUT)

    def test_log_download_gets_a_fresh_url_without_the_token(self):
        first = "https://example.invalid/log?signature=first"
        second = "https://example.invalid/log?signature=second"
        self.opener.open.side_effect = [
            self.error(302, {"Location": first}),
            self.error(302, {"Location": second}),
        ]
        with mock.patch("test_matrix.urllib.request.urlopen") as download:
            download.side_effect = [self.error(503), io.BytesIO(b"--- PASS: TestExample\n")]

            self.assertEqual(test_matrix.api("/logs", raw=True), "--- PASS: TestExample\n")
            self.assertEqual(download.call_args_list, [
                mock.call(first, timeout=test_matrix.TIMEOUT),
                mock.call(second, timeout=test_matrix.TIMEOUT),
            ])
        self.assertEqual(self.opener.open.call_count, 2)
        self.assertNotIn("signature=", test_matrix.sys.stderr.getvalue())
        self.assertNotIn("test-token", test_matrix.sys.stderr.getvalue())

    def test_permanent_api_errors_are_not_retried(self):
        for code in (401, 403, 404):
            with self.subTest(code=code):
                self.opener.open.reset_mock()
                self.opener.open.side_effect = self.error(code)
                with self.assertRaises(urllib.error.HTTPError) as raised:
                    test_matrix.api("/jobs")
                self.assertEqual(raised.exception.code, code)
                self.opener.open.assert_called_once()
        test_matrix.time.sleep.assert_not_called()

    def test_transient_errors_still_fail_after_the_limit(self):
        self.opener.open.side_effect = self.error(503)

        with self.assertRaises(urllib.error.HTTPError):
            test_matrix.api("/jobs")
        self.assertEqual(self.opener.open.call_count, 4)
        self.assertEqual(test_matrix.time.sleep.call_args_list, [mock.call(2), mock.call(4), mock.call(8)])

    def test_network_timeout_is_retried(self):
        for error in (TimeoutError(), urllib.error.URLError("connection reset")):
            with self.subTest(error=error):
                self.opener.open.reset_mock()
                self.opener.open.side_effect = [error, io.BytesIO(b'{}')]
                self.assertEqual(test_matrix.api("/jobs"), {})
                self.assertEqual(self.opener.open.call_count, 2)

    def test_redirect_without_a_location_is_an_error(self):
        self.opener.open.side_effect = self.error(302)

        with self.assertRaises(urllib.error.HTTPError):
            test_matrix.api("/logs", raw=True)
        self.opener.open.assert_called_once()
        test_matrix.time.sleep.assert_not_called()


if __name__ == "__main__":
    unittest.main()
