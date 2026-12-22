#!/usr/bin/env python3
"""Browser access to the QEMU framebuffer and generated window drafts."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
import json
from pathlib import Path
import secrets
import socket
from socketserver import StreamRequestHandler, ThreadingUnixStreamServer
import struct
import sys
from threading import Lock, Thread
import zlib

from manual_window import run_action


PAGE = """<!doctype html>
<html lang="zh-CN">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>OriginOS 画面</title>
<style>
  body { color-scheme: dark; margin: 0; padding: 32px 20px; background: #0c1118;
         color: #edf5f7; font: 16px/1.55 system-ui, sans-serif; }
  main { max-width: 760px; margin: auto; }
  h1 { margin: 0 0 16px; font-size: 28px; }
  figure { display: grid; place-items: center; aspect-ratio: 3/2; margin: 0;
           border: 1px solid #394e5a; border-radius: 8px; overflow: hidden; background: #16222c; }
  img { width: 100%; image-rendering: pixelated; }
  figure p { margin: 16px; }
  figure[hidden] { display: none; }
  code { color: #9bdfc9; overflow-wrap: anywhere; }
  #draft { background: #16222c; border: 1px solid #394e5a; border-radius: 8px;
           margin: 0 0 24px; padding: 20px; }
  #draft[data-theme=light] { color-scheme: light; background: #eaf0ed; color: #16222c; }
  #draft h2 { margin: 0 0 12px; font-size: 22px; }
  #fields, #actions { display: flex; flex-wrap: wrap; gap: 12px; margin-bottom: 12px; }
  #fields label { display: grid; gap: 4px; min-width: 12ch; flex: 1 1 18ch; }
  #draft input, #draft button { font: inherit; padding: 6px 10px; min-width: 0; }
  #draft output { display: block; min-height: 1.55em; font-variant-numeric: tabular-nums; }
</style>
<main>
<h1>OriginOS 画面</h1>
<section id="draft" aria-labelledby="draft-title" hidden>
  <h2 id="draft-title"></h2>
  <div id="fields"></div>
  <div id="actions"></div>
  <output id="result" aria-live="polite"></output>
</section>
<figure>
  <img id="screen" alt="OriginOS 客户机的实时帧缓冲" hidden>
  <p id="connection" role="status">正在连接 QEMU…</p>
</figure>
<p>在 OriginOS 终端提交 <code>$o</code> 请求。生成的浏览器窗口可直接点击。
预置计算器由 <code>$s open it</code> 在客户机打开，按 <kbd>q</kbd> 返回终端。</p>
</main>
<script src="window.js" defer></script>
</html>""".encode()


def fixture_reply(request):
    if isinstance(request, dict):
        prompt = request.get('prompt')
        if isinstance(prompt, str):
            prompt = prompt.lower()
            if request.get('mode') == 'othr' and (
                prompt == 'draft a calculator window' or
                prompt.startswith('explicit window style: ') and prompt.endswith('; draft a calculator window')
            ):
                return {'window': {'kind': 'calculator'}}
            if request.get('mode') == 'hugr' and prompt == 'find the latest release note':
                return {'plan': {'action': 'file.read', 'args': {'path': '/demo/release-note'}}}
    return {'unsupported': True}


class RelayHandler(StreamRequestHandler):
    def handle(self):
        while header := self.rfile.read(6):
            if len(header) != 6:
                return
            version, kind, size = struct.unpack('!BBI', header)
            if (version, kind) != (1, 1) or not 0 < size <= 1536:
                return
            request = self.rfile.read(size)
            if len(request) != size:
                return
            try:
                payload = json.dumps(fixture_reply(json.loads(request))).encode()
            except (UnicodeError, ValueError):
                return
            self.wfile.write(struct.pack('!BBI', 1, 2, len(payload)) + payload)


def qmp(stream, command, **arguments):
    stream.write(json.dumps({'execute': command, 'arguments': arguments}).encode() + b'\n')
    while True:
        reply = json.loads(stream.readline())
        if 'event' in reply:
            continue
        if 'return' not in reply:
            raise ValueError('QEMU framebuffer unavailable')
        return


def png(ppm):
    magic, dimensions, depth, data = ppm.split(b'\n', 3)
    width, height = 480, 320
    if (magic, dimensions, depth) != (b'P6', b'480 320', b'255') or len(data) != width * height * 3:
        raise ValueError('waiting for the OriginOS framebuffer')

    def chunk(kind, value):
        return struct.pack('!I', len(value)) + kind + value + struct.pack('!I', zlib.crc32(kind + value))

    stride = width * 3
    pixels = b''.join(b'\0' + data[offset:offset + stride] for offset in range(0, len(data), stride))
    return (b'\x89PNG\r\n\x1a\n' + chunk(b'IHDR', struct.pack('!IIBBBBB', width, height, 8, 2, 0, 0, 0))
            + chunk(b'IDAT', zlib.compress(pixels, 1)) + chunk(b'IEND', b''))


class Screen:
    def __init__(self, qmp_socket, output):
        self.qmp_socket = qmp_socket
        self.output = output
        self.lock = Lock()

    def capture(self):
        with self.lock, socket.socket(socket.AF_UNIX) as connection:
            connection.settimeout(1.5)
            connection.connect(self.qmp_socket)
            with connection.makefile('rwb', buffering=0) as stream:
                if 'QMP' not in json.loads(stream.readline()):
                    raise ValueError('invalid QMP greeting')
                qmp(stream, 'qmp_capabilities')
                qmp(stream, 'screendump', filename=str(self.output))
            return png(self.output.read_bytes())


def browser_handler(base, screen, draft_file):
    javascript = Path(__file__).with_name('manual_window.js').read_bytes()

    def draft():
        try:
            return draft_file.read_bytes()
        except FileNotFoundError:
            return b'null'

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path == base:
                self.send(200, 'text/html; charset=utf-8', PAGE)
            elif self.path == base + 'window.js':
                self.send(200, 'text/javascript; charset=utf-8', javascript)
            elif self.path == base + 'draft.json':
                self.send(200, 'application/json', draft())
            elif self.path == base + 'frame.png' and screen is None:
                self.send(204, 'text/plain', b'')
            elif self.path == base + 'frame.png':
                try:
                    image = screen.capture()
                except (OSError, ValueError):
                    self.send(503, 'text/plain; charset=utf-8', b'Waiting for QEMU')
                else:
                    self.send(200, 'image/png', image)
            else:
                self.send(404, 'text/plain; charset=utf-8', b'Not found')

        def do_POST(self):
            if self.path != base + 'calculate':
                self.send(404, 'text/plain; charset=utf-8', b'Not found')
                return
            try:
                length = int(self.headers.get('Content-Length', '0'))
                if self.headers.get('Content-Type') != 'application/json' or not 0 < length <= 4096:
                    raise ValueError('Invalid button request.')
                self.connection.settimeout(2)
                request = json.loads(self.rfile.read(length))
                result = run_action(json.loads(draft()), request)
            except (OSError, ValueError) as error:
                message = str(error) if type(error) is ValueError else 'Invalid button request.'
                self.send(400, 'application/json', json.dumps({'error': message}).encode())
            else:
                self.send(200, 'application/json', json.dumps({'result': result}).encode())

        def send(self, status, content_type, body):
            self.send_response(status)
            self.send_header('Content-Type', content_type)
            self.send_header('Cache-Control', 'no-store')
            self.send_header('X-Content-Type-Options', 'nosniff')
            self.send_header('Referrer-Policy', 'no-referrer')
            self.send_header('Content-Security-Policy', "default-src 'none'; script-src 'self'; "
                             "style-src 'unsafe-inline'; img-src blob:; connect-src 'self'; frame-ancestors 'none'")
            self.send_header('Content-Length', str(len(body)))
            self.end_headers()
            self.wfile.write(body)

        def log_message(self, *_arguments):
            pass

    return Handler


def serve_browser(directory, qmp_socket):
    ready = directory / 'ready'
    base = '/' + secrets.token_urlsafe(16) + '/'
    screen = Screen(qmp_socket, directory / 'screen.ppm') if qmp_socket else None
    with ThreadingHTTPServer(('127.0.0.1', 0), browser_handler(base, screen, directory / 'window.json')) as browser:
        with (directory / 'ready.tmp').open('w') as pending:
            pending.write(f'http://127.0.0.1:{browser.server_port}{base}\n')
        (directory / 'ready.tmp').replace(ready)
        browser.serve_forever()


def main():
    directory = Path(sys.argv[1])
    qmp_socket, mode = sys.argv[2:]
    if mode == 'online':
        serve_browser(directory, qmp_socket)
        return
    with ThreadingUnixStreamServer(str(directory / 'relay.sock'), RelayHandler) as relay:
        if not qmp_socket:
            (directory / 'ready').touch()
            relay.serve_forever()
        else:
            Thread(target=relay.serve_forever, daemon=True).start()
            serve_browser(directory, qmp_socket)


if __name__ == '__main__':
    main()
