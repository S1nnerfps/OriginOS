#!/usr/bin/env python3
"""Browser access to the QEMU framebuffer and generated window drafts."""
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from html import escape
from urllib.parse import parse_qs
import json
import re
from pathlib import Path
import secrets
import socket
import struct
import sys
from threading import Lock
import time
import zlib

from manual_window import run_action
from program_library import EXTENSIONS, Library, STORAGE_ERRORS, default_directory
from program_checks import Checks, LABELS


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
  #window-warning { color: #ffdb91; border-left: 3px solid; padding-left: 12px; }
  #draft { background: #16222c; border: 1px solid #394e5a; border-radius: 8px;
           margin: 0 0 24px; padding: 20px; }
  #draft[data-theme=light] { color-scheme: light; background: #eaf0ed; color: #16222c; }
  #draft h2 { margin: 0 0 12px; font-size: 22px; }
  #fields, #actions { display: flex; flex-wrap: wrap; gap: 12px; margin-bottom: 12px; }
  #fields label { display: grid; gap: 4px; min-width: 12ch; flex: 1 1 18ch; }
  #draft input, #draft button { font: inherit; padding: 6px 10px; min-width: 0; }
  #draft output { display: block; min-height: 1.55em; font-variant-numeric: tabular-nums; }
  #vector { width:100%; margin-bottom:12px; border-radius:8px; overflow:hidden; }
  #vector svg { display:block; width:100%; user-select:none; }
  #vector [data-drag] { cursor:grab; touch-action:none; }
  #vector [data-drag]:active { cursor:grabbing; }
  #clock { --accent: #9bdfc9; --dial: #0c151e; text-align: center; }
  [data-theme=light] #clock { --accent: #007557; --dial: #fbfdfc; }
  #clock svg { display: block; width: min(100%, 280px); margin: auto; }
  #clock time { display: block; font: 500 32px/1.5 ui-monospace, monospace; }
  #clock small { color: var(--accent); }
  #draft-title { overflow-wrap: anywhere; }
  #draft[data-clock] :is(#actions, #fields, #result) { display: none; }
  #plan { margin:0 0 20px; padding:20px; border:1px solid #304957; border-radius:14px;
          background:linear-gradient(115deg,#12232d,#111b28); color:#edf5f7; }
  #plan header,.plan-row { display:flex; align-items:center; gap:12px; flex-wrap:wrap; }
  #plan header { justify-content:space-between; }
  #plan h2 { font-size:18px; margin:0; }
  #plan small { display:block; color:#a9bfcc; font-size:13px; }
  #plan-phase { color:#86e6da; font-size:14px; }
  #plan ol { list-style:none; margin:18px 0 0; padding:0; }
  #plan li { position:relative; padding:0 0 20px 44px; }
  #plan li:last-child { padding-bottom:0; }
  #plan li:not(:last-child)::before { content:""; position:absolute; left:14px; top:31px; bottom:1px; border-left:2px solid #395462; }
  #plan .index { position:absolute; left:0; top:0; width:30px; text-align:center;
                 line-height:30px; border-radius:50%; background:#243947; color:var(--tone); }
  #plan .state { color:var(--tone); margin-left:auto; font-size:14px; }
  #plan .meters { display:flex; gap:6px; margin-top:14px; }
  #plan .meters span { height:4px; border-radius:4px; flex:1; }
  #plan .metrics { margin-top:6px; font-variant-numeric:tabular-nums; }
  #plan .metrics b { color:#eed39b; }
  #plan footer { border-top:1px solid #304654; padding-top:10px; margin-top:16px; font-size:13px; color:#b4cbd7; }
  @media(max-width:520px) { #plan { padding:14px; } #plan li { padding-left:39px; } }
</style>
<main>
<h1>OriginOS 画面</h1>
<section id="plan" aria-labelledby="plan-title" hidden>
  <header><h2 id="plan-title">预测态 · 任务执行</h2><span id="plan-phase" role="status"></span></header>
  <div class="meters" aria-hidden="true"></div>
  <ol></ol><footer></footer>
</section>
<p id="window-warning" role="alert" hidden></p>
<section id="draft" aria-labelledby="draft-title" hidden>
  <h2 id="draft-title"></h2>
  <div id="vector" hidden></div>
  <div id="clock" hidden>
    <svg viewBox="-112 -112 224 224" aria-hidden="true">
      <circle r="108" fill="var(--dial)" stroke="var(--accent)" stroke-width="1.5"/>
      <g id="ticks" stroke="currentColor"></g>
      <g fill="currentColor" text-anchor="middle" font-size="12" font-weight="600">
        <text y="-73">12</text><text x="77" y="4">3</text>
        <text y="81">6</text><text x="-77" y="4">9</text>
      </g>
      <g stroke-linecap="round" stroke="currentColor">
        <line id="hour" y2="-50" stroke-width="6"/>
        <line id="minute" y2="-70" stroke-width="4"/>
        <line id="second" y1="16" y2="-86" stroke="var(--accent)" stroke-width="1.5"/>
      </g>
      <circle r="4" fill="var(--accent)"/>
    </svg>
    <time></time>
    <small>浏览器本地时间 · 每秒更新</small>
  </div>
  <div id="fields"></div>
  <div id="actions"></div>
  <output id="result" aria-live="polite"></output>
</section>
<p><a href="programs" target="_blank" rel="noopener">Programs · 程序下载</a></p>
<figure>
  <img id="screen" alt="OriginOS 客户机的实时帧缓冲" hidden>
  <p id="connection" role="status">正在连接 QEMU…</p>
</figure>
<p>在 OriginOS 终端提交 <code>$o</code> 请求。时钟使用浏览器本地时间，数值表单通过按钮计算。
预置计算器由 <code>$s open it</code> 在客户机打开，按 <kbd>q</kbd> 返回终端。</p>
</main>
<script src="plan.js" defer></script>
<script src="window.js" defer></script>
</html>""".encode()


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


class ClockReceipts:
    """Only a pair of consecutive, freshly rendered samples renews a revision."""

    def __init__(self, draft_file):
        self.draft_file = draft_file
        self.previous = None
        self.lock = Lock()

    def record(self, sample):
        if not isinstance(sample, dict) or set(sample) != {'revision', 'second'}:
            raise ValueError('Invalid clock receipt.')
        revision, second = sample['revision'], sample['second']
        if type(revision) is not int or type(second) is not int or not 0 <= second < 60:
            raise ValueError('Invalid clock reading.')
        with self.lock:
            draft = json.loads(self.draft_file.read_bytes())
            if (not isinstance(draft, dict) or draft.get('revision') != revision or
                    draft.get('clock') != {'source': 'browser-local', 'face': 'analog-digital', 'tick_ms': 1000}):
                raise ValueError('Clock window changed.')
            now = time.monotonic()
            previous = self.previous
            if previous and previous[:2] == (revision, second):
                return False
            self.previous = revision, second, now
            if not (previous and previous[0] == revision and (second - previous[1]) % 60 == 1
                    and 0.2 <= now - previous[2] <= 2.5):
                return False
            # This directory is session-private. Retain only revision and mtime.
            pending = self.draft_file.with_suffix('.tick.tmp')
            pending.write_text(str(revision), encoding='ascii')
            pending.replace(self.draft_file.with_suffix('.json.tick'))
            return True


def browser_handler(base, screen, draft_file, library=None):
    javascript = Path(__file__).with_name('manual_window.js').read_bytes()
    plan_script = Path(__file__).with_name('plan_view.js').read_bytes()
    receipts = ClockReceipts(draft_file)
    checks = Checks()

    def draft():
        try:
            return draft_file.read_bytes()
        except FileNotFoundError:
            return b'null'

    if library is None:
        library = Library(draft_file.parent / 'library')

    def program(number):
        if str(number).startswith('s'):
            try:
                return library.load(int(number[1:]))
            except STORAGE_ERRORS:
                return {}
        try:
            return json.loads(draft_file.with_name(f'program-{number}.json').read_bytes())
        except (OSError, ValueError):
            return {}

    def downloads():
        rows = []
        labels = {'pending': '生成中，请稍后刷新', 'failed': '请求失败',
                  'truncated': '输出截断，未交付', 'incomplete': '文件不完整或格式不支持'}
        saved = []
        try:
            entries = library.entries()
        except STORAGE_ERRORS:
            entries = []
            saved.append('<li>程序库不可用，请检查存储目录和权限。</li>')
        items = [(str(n), program(n), '') for n in range(1, 9)]
        items.extend((f's{key}', item, f'{escape(name)} · {escape(created)} UTC')
                     for key, name, created, item in entries)
        for number, item, name in items:
            if not item and not name:
                continue
            status = item.get('status')
            if status == 'ready' and item.get('language') in EXTENSIONS:
                ext = EXTENSIONS[item['language']]
                link = f'<a href="program-{number}">下载 program-{number}.{ext}</a>'
                if ext == 'html':
                    state = checks.status(number, item.get('source'))
                    link += f' · {LABELS[state]}'
                    if state not in ('invalid', 'blocked', 'checking', 'starting'):
                        action, text = 'check', '隔离试跑'
                        if state in ('passed', 'closed'):
                            action, text = 'run', '打开隔离窗口'
                        elif state == 'running':
                            action, text = 'stop', '停止运行'
                        link += (f' <form style="display:inline" method="post" action="{action}-{number}">'
                                 f'<button>{text}</button></form>')
            else:
                link = labels.get(status, '不可用')
            if name:
                remove = (f'<form method="post" action="remove-{number}">'
                          '<label><input type="checkbox" name="confirm" value="yes" required>确认删除</label>'
                          '<button>删除此版本</button></form>')
                saved.append(f'<li><strong>{name}</strong> · {number}<br>{link} {remove}</li>')
            else:
                if status == 'ready':
                    link += (f' <form method="post" action="save-{number}">'
                             '<input name="name" aria-label="程序名称" maxlength="48" placeholder="程序名称" required>'
                             '<button>保存到程序库</button></form>')
                rows.append(f'<li>#{number} · {link}</li>')
        return ('<!doctype html><html lang="zh-CN"><meta charset="utf-8"><title>OriginOS Programs</title>'
                '<style>body{background:#101b25;color:#eaf0ed;font:16px/1.8 system-ui;margin:4vw auto;'
                'max-width:56em;padding:0 20px}a{color:#9bdfc9}ul{list-style:none;padding:0}'
                'li{background:#182a37;margin:12px 0;padding:16px;border-radius:10px;overflow-wrap:anywhere}'
                'form{display:inline}button,input{font:inherit;padding:3px 9px;margin:4px;border:0;border-radius:5px}'
                'button{cursor:pointer;background:#9bdfc9;color:#102034}label{font-size:14px}</style>'
                '<main><h1>程序下载与试跑</h1><a href="programs">刷新状态</a>'
                '<p>HTML 需先隔离试跑，再打开窗口。一次只运行一个任务，限时 30 分钟。'
                '下载后自行打开的文件不受隔离保护。</p>'
                '<h2>本次生成</h2><p>关机前请保存要保留的程序。</p><ul>' +
                (''.join(rows) or '<li>暂无任务</li>') + '</ul>'
                '<h2 id="library">我的程序库</h2><p>保存在当前宿主用户目录。离线可用，只保存源码，不保存运行进度。</p>'
                '<ul>' + (''.join(saved) or '<li>暂无已保存的程序</li>') + '</ul></main></html>').encode()

    class Handler(BaseHTTPRequestHandler):
        def do_GET(self):
            if self.path == base:
                self.send(200, 'text/html; charset=utf-8', PAGE)
            elif self.path == base + 'programs':
                self.send(200, 'text/html; charset=utf-8', downloads())
            elif match := re.fullmatch(re.escape(base) + r'program-([1-8]|s[1-9][0-9]{0,17})', self.path):
                number = match[1]
                item = program(number)
                ext = EXTENSIONS.get(item.get('language'))
                if item.get('status') != 'ready' or not ext:
                    self.send(404, 'text/plain', b'Not available')
                    return
                self.send(200, 'application/octet-stream', item['source'].encode(),
                          f'program-{number}.{ext}')
            elif self.path == base + 'plan.js':
                self.send(200, 'text/javascript; charset=utf-8', plan_script)
            elif self.path == base + 'plan.json':
                try:
                    snapshot = draft_file.with_name('plan.json').read_bytes()
                except FileNotFoundError:
                    snapshot = b'null'
                self.send(200, 'application/json', snapshot)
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
            if match := re.fullmatch(re.escape(base) + r'(check|run|stop|save|remove)-([1-8]|s[1-9][0-9]{0,17})', self.path):
                origin = f'http://127.0.0.1:{self.server.server_port}'
                if self.headers.get('Origin') != origin:
                    self.send(403, 'text/plain', b'Forbidden')
                    return
                action, number = match.groups()
                if action in ('save', 'remove'):
                    try:
                        length = int(self.headers.get('Content-Length', '0'))
                        if (self.headers.get_content_type() != 'application/x-www-form-urlencoded'
                                or not 0 < length <= 1024):
                            raise ValueError()
                        self.connection.settimeout(3)
                        form = parse_qs(self.rfile.read(length).decode(), errors='strict', max_num_fields=1)
                        if action == 'save' and not number.startswith('s'):
                            library.save(form.get('name', [''])[0], program(number))
                        elif action == 'remove' and number.startswith('s') and form == {'confirm': ['yes']}:
                            if checks.active == number or not library.remove(int(number[1:])):
                                raise ValueError()
                        else:
                            raise ValueError()
                    except ValueError:
                        self.send(400, 'text/plain; charset=utf-8', '请检查名称、程序状态或删除确认。'.encode())
                        return
                    except STORAGE_ERRORS:
                        self.send(503, 'text/plain; charset=utf-8', '程序库不可用，请检查存储空间和权限。'.encode())
                        return
                else:
                    item = program(number)
                    if (self.headers.get('Content-Length') != '0' or item.get('status') != 'ready'
                            or item.get('language') != 'html'
                            or not checks.start(number, item.get('source'), action)):
                        self.send(409, 'text/plain; charset=utf-8', '任务忙或未通过检查，请返回刷新。'.encode())
                        return
                self.send_response(303)
                self.send_header('Location', base + 'programs' + ('#library' if action == 'save' else ''))
                self.end_headers()
                return
            if self.path not in (base + 'calculate', base + 'tick'):
                self.send(404, 'text/plain; charset=utf-8', b'Not found')
                return
            try:
                length = int(self.headers.get('Content-Length', '0'))
                if self.headers.get('Content-Type') != 'application/json' or not 0 < length <= 4096:
                    raise ValueError('Invalid button request.')
                self.connection.settimeout(2)
                request = json.loads(self.rfile.read(length))
                if self.path == base + 'tick':
                    confirmed = receipts.record(request)
                    self.send(200 if confirmed else 202, 'application/json', b'{}')
                    return
                result = run_action(json.loads(draft()), request)
            except (OSError, ValueError) as error:
                message = str(error) if type(error) is ValueError else 'Invalid button request.'
                self.send(400, 'application/json', json.dumps({'error': message}).encode())
            else:
                self.send(200, 'application/json', json.dumps({'result': result}).encode())

        def send(self, status, content_type, body, filename=None):
            self.send_response(status)
            if filename:
                self.send_header('Content-Disposition', f'attachment; filename="{filename}"')
            self.send_header('Content-Type', content_type)
            self.send_header('Cache-Control', 'no-store')
            self.send_header('X-Content-Type-Options', 'nosniff')
            self.send_header('Referrer-Policy', 'same-origin' if self.path == base + 'programs' else 'no-referrer')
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
    with ThreadingHTTPServer(('127.0.0.1', 0), browser_handler(base, screen, directory / 'window.json', Library(default_directory()))) as browser:
        with (directory / 'ready.tmp').open('w') as pending:
            pending.write(f'http://127.0.0.1:{browser.server_port}{base}\n')
        (directory / 'ready.tmp').replace(ready)
        browser.serve_forever()


if __name__ == '__main__':
    serve_browser(Path(sys.argv[1]), sys.argv[2])
