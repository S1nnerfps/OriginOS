"""Session-scoped HTML preflight and isolated browser process supervision."""
from hashlib import sha256
from html.parser import HTMLParser
import json
import os
from pathlib import Path
import shutil
import subprocess
from threading import Lock, Thread

LABELS = {
    'eligible': '结构检查通过', 'invalid': 'HTML 文件结构不完整',
    'blocked': '不支持外部资源、嵌套页面或导航', 'checking': '正在隔离试跑',
    'passed': '启动检查通过', 'starting': '正在打开', 'running': '窗口运行中',
    'closed': '窗口已关闭', 'failed': '浏览器加载失败', 'empty': '页面无可见内容',
    'exception': '脚本异常或资源被阻止', 'crash': '页面崩溃',
    'timeout': '超过运行时间限制', 'unavailable': '检查器不可用，请检查 Node、Playwright 和浏览器',
}


class Preflight(HTMLParser):
    def __init__(self):
        super().__init__()
        self.structure = []
        self.blocked = False

    def handle_starttag(self, tag, attrs):
        if tag in ('html', 'body', 'script', 'style'):
            self.structure.append(tag)
        if tag in ('iframe', 'frame', 'object', 'embed', 'base', 'link', 'portal'):
            self.blocked = True
        for name, value in attrs:
            value = (value or '').strip().lower()
            if name == 'http-equiv' and value == 'refresh':
                self.blocked = True
            if name in ('src', 'href', 'xlink:href', 'action', 'formaction', 'srcset', 'poster'):
                if value.startswith('#') or (tag == 'img' and value.startswith('data:image/')):
                    continue
                self.blocked = True

    def handle_endtag(self, tag):
        if tag in ('html', 'body', 'script', 'style'):
            self.structure.append('/' + tag)


def preflight(source):
    if not isinstance(source, str) or not source.strip().lower().startswith('<!doctype html>'):
        return 'invalid'
    parser = Preflight()
    try:
        if len(source.encode()) > 65536:
            return 'invalid'
        parser.feed(source)
        parser.close()
    except (ValueError, AssertionError):
        return 'invalid'
    if parser.blocked:
        return 'blocked'
    stack = []
    for tag in parser.structure:
        if tag.startswith('/'):
            if not stack or stack.pop() != tag[1:]:
                return 'invalid'
        else:
            stack.append(tag)
    layout = [t for t in parser.structure if t.strip('/') in ('html', 'body')]
    return 'eligible' if not stack and layout == ['html', 'body', '/body', '/html'] else 'invalid'


def command(action):
    script = Path(__file__).resolve().with_name('program_runner.cjs')
    if os.name != 'nt' and shutil.which('node.exe') and shutil.which('wslpath'):
        winpath = subprocess.check_output(['wslpath', '-w', str(script)], timeout=3, text=True)
        return ['node.exe', winpath.strip(), action]
    return ['node', str(script), action]


class Checks:
    """One worker per session. A passing result belongs to exact source bytes."""
    def __init__(self):
        self.lock = Lock()
        self.states = {}
        self.active = None
        self.worker = None

    def status(self, number, source):
        initial = preflight(source)
        if initial != 'eligible':
            return initial
        digest = sha256(source.encode()).digest()
        with self.lock:
            key, state = self.states.get(number, (None, None))
            return state if key == digest else initial

    def start(self, number, source, action):
        if action == 'stop':
            with self.lock:
                if self.active != number or not self.worker or self.states[number][1] != 'running':
                    return False
                self.worker.stdin.close()
                return True
        if action not in ('check', 'run') or preflight(source) != 'eligible':
            return False
        digest = sha256(source.encode()).digest()
        with self.lock:
            if self.active is not None:
                return False
            if action == 'run' and self.states.get(number) not in (
                    (digest, 'passed'), (digest, 'closed')):
                return False
            self.active = number
            self.states[number] = digest, 'checking' if action == 'check' else 'starting'
            Thread(target=self._worker, args=(number, digest, source, action), daemon=True).start()
            return True

    def _worker(self, number, digest, source, action):
        state = 'unavailable'
        try:
            with subprocess.Popen(command(action), stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                                  stderr=subprocess.DEVNULL, text=True, encoding='utf8') as proc:
                # The browser worker exits on EOF, including display service shutdown.
                proc.stdin.write(json.dumps(source) + '\n')
                proc.stdin.flush()
                for line in proc.stdout:
                    value = line.strip()
                    if value == 'running' and action == 'run':
                        with self.lock:
                            self.worker = proc
                            self.states[number] = digest, value
                        state = 'closed'
                    elif value in LABELS:
                        state = value
        except (OSError, subprocess.SubprocessError):
            state = 'unavailable'
        finally:
            with self.lock:
                self.states[number] = digest, state
                self.active = None
                self.worker = None

