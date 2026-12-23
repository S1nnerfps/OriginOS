"""User-selected immutable source snapshots. No prompts or execution approvals."""
from contextlib import closing, contextmanager
from hashlib import sha256
import os
from pathlib import Path
import sqlite3


EXTENSIONS = {'html': 'html', 'python': 'py', 'javascript': 'js', 'rust': 'rs',
              'text': 'txt', **{x: x for x in ('go', 'c', 'java', 'cpp', 'svg', 'css')}}
STORAGE_ERRORS = (OSError, sqlite3.Error)


def default_directory():
    state = os.getenv('XDG_STATE_HOME') or Path.home() / '.local' / 'state'
    return Path(state) / 'originos' / 'programs'


def digest(language, source):
    return sha256((language + '\0' + source).encode()).hexdigest()


class Library:
    def __init__(self, directory):
        self.directory = directory

    @contextmanager
    def connect(self):
        self.directory.mkdir(parents=True, mode=0o700, exist_ok=True)
        if self.directory.is_symlink():
            raise OSError('invalid library directory')
        if os.name == 'posix':
            info = self.directory.stat()
            if info.st_uid != os.getuid() or info.st_mode & 0o077:
                raise OSError('library must be private')
        path = self.directory / 'library.sqlite3'
        if path.is_symlink():
            raise OSError('invalid library file')
        with closing(sqlite3.connect(path, timeout=2)) as db, db:
            db.row_factory = sqlite3.Row
            db.execute("""CREATE TABLE IF NOT EXISTS programs (
                id INTEGER PRIMARY KEY AUTOINCREMENT,
                name TEXT NOT NULL, language TEXT NOT NULL, source TEXT NOT NULL,
                checksum TEXT NOT NULL, created TEXT DEFAULT CURRENT_TIMESTAMP,
                UNIQUE(name, checksum))""")
            yield db

    def save(self, name, item):
        name = name.strip()
        lang, source = item.get('language'), item.get('source')
        if (not name or len(name) > 48 or not name.isprintable() or
                item.get('status') != 'ready' or lang not in EXTENSIONS or
                not isinstance(source, str) or not source.strip() or '\0' in source or
                len(source.encode()) > 65536):
            raise ValueError('invalid snapshot')
        checksum = digest(lang, source)
        with self.connect() as db:
            db.execute('INSERT INTO programs(name, language, source, checksum) VALUES(?,?,?,?) '
                       'ON CONFLICT(name, checksum) DO NOTHING', (name, lang, source, checksum))
            row = db.execute('SELECT * FROM programs WHERE name=? AND checksum=?',
                             (name, checksum)).fetchone()
            if not self.checked(row):
                raise OSError('existing snapshot failed verification')
            return row['id']

    def entries(self):
        with self.connect() as db:
            rows = db.execute('SELECT * FROM programs ORDER BY id DESC')
            return [(row['id'], row['name'], row['created'], self.checked(row)) for row in rows]

    def load(self, number):
        with self.connect() as db:
            row = db.execute('SELECT language, source, checksum FROM programs WHERE id=?',
                             (number,)).fetchone()
        return self.checked(row)

    @staticmethod
    def checked(row):
        if not row or row['language'] not in EXTENSIONS or not isinstance(row['source'], str):
            return {}
        if digest(row['language'], row['source']) != row['checksum']:
            return {}
        return dict(status='ready', language=row['language'], source=row['source'])

    def remove(self, number):
        with self.connect() as db:
            return db.execute('DELETE FROM programs WHERE id=?', (number,)).rowcount == 1
