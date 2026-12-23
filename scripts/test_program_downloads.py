"""HTTP regression for the per-session source download page."""
from http.client import HTTPConnection
from http.server import ThreadingHTTPServer
import json
from pathlib import Path
import tempfile
from threading import Thread
import unittest

from manual_services import browser_handler


class Downloads(unittest.TestCase):
    def test_private_attachment(self):
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            handler = browser_handler('/session/', None, root / 'window.json')
            with ThreadingHTTPServer(('127.0.0.1', 0), handler) as server:
                Thread(target=server.serve_forever, daemon=True).start()
                try:
                    def get(path):
                        client = HTTPConnection(*server.server_address, timeout=3)
                        try:
                            client.request('GET', path)
                            res = client.getresponse()
                            return res.status, res.headers, res.read()
                        finally:
                            client.close()

                    item = root / 'program-1.json'
                    for status in ['pending', 'incomplete', 'truncated', 'failed']:
                        item.write_text(json.dumps(dict(status=status)))
                        self.assertEqual(get('/session/program-1')[0], 404)
                    text = '<script>中文</script>'
                    item.write_text(json.dumps(dict(status='ready', language='html', source=text)))
                    for path in ['/program-1', '/session/program-9', '/session/program-1/../window.json']:
                        self.assertEqual(get(path)[0], 404)
                    listing = get('/session/programs')[2]
                    self.assertNotIn(text.encode(), listing)
                    self.assertIn(b'program-1.html', listing)
                    status, headers, body = get('/session/program-1')
                    self.assertEqual(status, 200)
                    self.assertEqual(body, text.encode())
                    self.assertEqual(headers['Content-Type'], 'application/octet-stream')
                    self.assertIn('attachment', headers['Content-Disposition'])
                finally:
                    server.shutdown()


if __name__ == '__main__':
    unittest.main()
