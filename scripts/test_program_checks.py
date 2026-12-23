"""Controller tests. Set ORIGIN_BROWSER_TEST=1 for real sandbox tests."""
from hashlib import sha256
from http.client import HTTPConnection
from http.server import ThreadingHTTPServer
import json
import os
from pathlib import Path
import tempfile
from threading import Thread
import time
import unittest

from manual_services import browser_handler
from program_checks import Checks, preflight


def page(content):
    return '<!doctype html><html><body>' + content + '</body></html>'


class CheckTests(unittest.TestCase):
    def test_structure(self):
        self.assertEqual(preflight(page('<button>中文</button>')), 'eligible')
        for body in ['<iframe></iframe>', '<script src="external.js"></script>',
                     '<meta http-equiv="refresh" content="0">', '<img src="https://fixture.invalid">']:
            self.assertEqual(preflight(page(body)), 'blocked')
        for value in [None, 'plain text', page('<script>'), page('中' * 24000)]:
            self.assertEqual(preflight(value), 'invalid')

    def test_approval_is_per_file(self):
        checks = Checks()
        source = page('version 1')
        checks.states[1] = sha256(source.encode()).digest(), 'passed'
        self.assertEqual(checks.status(1, source), 'passed')
        self.assertFalse(checks.start(1, page('version 2'), 'run'))
        self.assertFalse(checks.start(2, source, 'run'))
        checks.active = 1
        self.assertFalse(checks.start(2, source, 'check'))

    def test_no_implicit_execution(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            item = dict(status='ready', language='html', source=page('hello'))
            (root / 'program-1.json').write_text(json.dumps(item))
            handler = browser_handler('/session/', None, root / 'window.json')
            with ThreadingHTTPServer(('127.0.0.1', 0), handler) as server:
                Thread(target=server.serve_forever, daemon=True).start()
                try:
                    origin = f'http://127.0.0.1:{server.server_port}'
                    for method, url, sender, expected in [
                            ('GET', '/session/check-1', origin, 404),
                            ('POST', '/session/check-1', 'null', 403),
                            ('POST', '/session/run-1', origin, 409),
                            ('POST', '/session/check-2', origin, 409)]:
                        client = HTTPConnection(*server.server_address, timeout=3)
                        try:
                            client.request(method, url, headers={'Origin': sender})
                            self.assertEqual(client.getresponse().status, expected)
                        finally:
                            client.close()
                finally:
                    server.shutdown()

    @unittest.skipUnless(os.getenv('ORIGIN_BROWSER_TEST') == '1', 'requires Playwright')
    def test_sandbox(self):
        checks = Checks()
        for js, expected in [
                ('document.body.innerText="OK"', 'passed'),
                ('const a = ;', 'exception'),
                ('throw Error()', 'exception'),
                ('fetch("https://fixture.invalid").catch(()=>{})', 'exception'),
                ('localStorage.getItem("sample")', 'exception')]:
            source = page('Test<script>' + js + '</script>')
            self.assertTrue(checks.start(1, source, 'check'))
            end = time.monotonic() + 25
            while checks.status(1, source) == 'checking' and time.monotonic() < end:
                time.sleep(.1)
            self.assertEqual(checks.status(1, source), expected, js)


if __name__ == '__main__':
    unittest.main()
