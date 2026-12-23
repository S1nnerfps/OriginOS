"""Persistence and HTTP authorization checks using a private temporary library."""
from http.client import HTTPConnection
from http.server import ThreadingHTTPServer
import json
from pathlib import Path
import tempfile
from threading import Thread
import unittest
from urllib.parse import urlencode

from manual_services import browser_handler
from program_library import Library


class ProgramTests(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)
        self.library = Library(self.root / 'db')
        self.item = dict(status='ready', language='html',
                         source='<!doctype html><html><body>中文🚀\r\n</body></html>')

    def test_versions(self):
        first = self.library.save('测试', self.item)
        self.assertEqual(first, self.library.save('测试', self.item))
        second = self.library.save('测试', dict(self.item, source='v2'))
        reopened = Library(self.root / 'db')
        self.assertEqual([row[0] for row in reopened.entries()], [second, first])
        self.assertEqual(reopened.load(first), self.item)
        self.assertTrue(reopened.remove(first))
        self.assertFalse(reopened.load(first))
        self.assertEqual(reopened.load(second)['source'], 'v2')

    def test_integrity(self):
        for item in [dict(self.item, status='pending'), dict(self.item, source=''),
                     dict(self.item, language='../x'), dict(self.item, source='汉' * 30000)]:
            with self.assertRaises(ValueError):
                self.library.save('demo', item)
        key = self.library.save('demo', self.item)
        with self.library.connect() as db:
            db.execute("UPDATE programs SET source='modified'")
        self.assertFalse(self.library.load(key))
        self.assertFalse(self.library.entries()[0][-1])
        with self.assertRaises(OSError):
            self.library.save('demo', self.item)

    def test_actions(self):
        (self.root / 'program-1.json').write_text(json.dumps(self.item))
        handler = browser_handler('/test/', None, self.root / 'window.json', self.library)
        with ThreadingHTTPServer(('127.0.0.1', 0), handler) as server:
            Thread(target=server.serve_forever, daemon=True).start()
            try:
                def call(path, form=None, origin=None):
                    conn = HTTPConnection(*server.server_address, timeout=3)
                    try:
                        headers = {'Origin': origin or f'http://127.0.0.1:{server.server_port}',
                                   'Content-Type': 'application/x-www-form-urlencoded'}
                        conn.request('GET' if form is None else 'POST', '/test/' + path,
                                     body=urlencode(form) if form else None, headers=headers)
                        response = conn.getresponse()
                        return response.status, response.read()
                    finally:
                        conn.close()

                form = {'name': '<test>扫雷'}
                self.assertEqual(call('save-1', form, 'null')[0], 403)
                self.assertEqual(call('save-1', {'name': ' '})[0], 400)
                self.assertEqual(call('save-2', form)[0], 400)
                self.assertEqual(call('save-1', form)[0], 303)
                self.assertIn('&lt;test&gt;扫雷'.encode(), call('programs')[1])
                self.assertEqual(call('program-s1'), (200, self.item['source'].encode()))
                self.assertEqual(call('run-s1', {})[0], 409)
                self.assertEqual(call('remove-s1', {'confirm': 'no'})[0], 400)
                self.assertEqual(call('remove-s1', {'confirm': 'yes'})[0], 303)
                self.assertEqual(call('program-s1')[0], 404)
            finally:
                server.shutdown()


if __name__ == '__main__':
    unittest.main()
