#!/usr/bin/env python3
"""Check and optionally export a deterministic source tree. No network or git required."""
import argparse
import hashlib
from pathlib import Path
import re
import stat
import sys
import unicodedata
import zipfile

ROOT = Path(__file__).resolve().parent.parent
EXCLUDE = {'.git', 'build', 'build.noindex', 'dist', 'node_modules', 'playwright-report', 'test-results'}
FOLDERS = {'cmd', 'docs', 'internal', 'native', 'release', 'skills', 'tests', 'ui'}
TEXT = set('.cmd .command .css .html .go .m .plist .svg .md .js .cjs .py .sh .txt'.split())
ICONS = {'native/SimDeck.ico', 'native/SimDeck.icns'}
ROOT_FILES = {'.gitignore', '.gitattributes', 'go.mod', 'go.sum'}
# Only the reviewed demo UI captures are eligible for public source archives.
SCREENSHOTS = {
    'docs/screenshots/studio.png': 'bfdbe0769aa9fd895fa01aed84ac7fb5ba6f59c85796ad30b0e91d8f2500e0dd',
    'docs/screenshots/settings.png': 'c9c063c113b56d14aac68ec59eb080a807b344512e0ffbb12e8f5a3afc87dae6',
    'docs/screenshots/checks.png': '03f83eb7e83fc78d10eceafa4b231ff222d460b6a6771f51a199bae7b88d3e50',
    'docs/screenshots/studio-en.png': 'eb8c89639618ec2d516546b9ccc74fdbdebfc807212f63e09cf55ac5ea6ef1cd',
    'docs/screenshots/settings-en.png': 'dd62a402ca00a41405581b5b0e1cbf647c816f2ef84d6f3a06d22f9fb9eabfad',
    'docs/screenshots/checks-en.png': '634577d254eeb6817c38f3c76575a1fb00eb56f0bdd6f9fc12862c7725b219cd',
}
RULES = {
    'home path': r'/(?:Users|home)/[^/\s<>]+/|[a-z]:[\\/]+Users[\\/]+[^\\/\s<>]+[\\/]+',
    'private key': r'-----BEGIN (?:[A-Z0-9]+ )*PRIVATE KEY-----',
    'access token': r'\bBearer\s+[A-Za-z0-9._~+/=-]{24,}|(?:gh[pousr]_|github_pat_|sk-)[a-z0-9_-]{25,}',
    'local login': r'(?:127\.0\.0\.1|localhost):\d{1,5}/[^\s]*#[a-f0-9]{28,}',
    'embedded password': r'https?://[^/\s:@]+:[^/\s@]+@',
}
PATTERNS = [(label, re.compile(rule, re.I)) for label, rule in RULES.items()]


def portable_key(name):
    # Do not export ambiguous paths or inadvertently print a secret filename.
    if (any(c in '<>:"\\|?*' or ord(c) < 32 for c in name) or
            name.endswith((' ', '.')) or
            re.fullmatch(r'(?:aux|con|prn|nul|com[1-9]|lpt[1-9])(?:\..*)?', name.split('/')[-1], re.I) or
            any(rule.search(name) for _, rule in PATTERNS)):
        raise ValueError('unsafe or sensitive source filename (name suppressed)')
    return unicodedata.normalize('NFC', name).casefold()


def collect(root):
    entries = {}
    folded = set()

    def visit(folder):
        for path in sorted(folder.iterdir()):
            rel = path.relative_to(root)
            name = rel.as_posix()
            key = portable_key(name)
            if path.is_symlink():
                raise ValueError(f'symlink in source tree: {name}')
            if path.parent == root and path.name in EXCLUDE:
                continue
            if path.name == '.DS_Store':
                continue
            if (path.name.startswith('.') and name not in ROOT_FILES) or key in folded:
                raise ValueError(f'unexpected hidden or ambiguous path: {name}')
            folded.add(key)
            if path.is_dir():
                if rel.parts[0] not in FOLDERS or path.suffix in {'.app', '.avd'}:
                    raise ValueError(f'unrecognized source directory: {name}')
                visit(path)
                continue
            if (not path.is_file() or path.stat().st_size > 4 << 20 or
                    path.suffix not in TEXT and name not in ICONS | ROOT_FILES and name not in SCREENSHOTS):
                raise ValueError(f'unexpected file, build product or oversized file: {name}')
            data = path.read_bytes()
            if name in SCREENSHOTS:
                if not data.startswith(b'\x89PNG\r\n\x1a\n') or hashlib.sha256(data).hexdigest() != SCREENSHOTS[name]:
                    raise ValueError(f'unreviewed screenshot: {name}')
            elif name not in ICONS:
                if b'\0' in data:
                    raise ValueError(f'binary file in text sources: {name}')
                try:
                    text = data.decode('utf8')
                except UnicodeDecodeError:
                    raise ValueError(f'non-UTF-8 text source: {name}') from None
                for label, rule in PATTERNS:
                    match = rule.search(text)
                    if match:
                        line = text.count('\n', 0, match.start()) + 1
                        raise ValueError(f'{label} at {name}:{line} (content suppressed)')
            entries['SimDeck/' + name] = (data, 0o755 if path.stat().st_mode & 0o111 else 0o644)
    visit(root)
    return entries


def export(entries, dest):
    # Use stored entries for byte identity independent of compression library.
    with zipfile.ZipFile(dest, 'x', compression=zipfile.ZIP_STORED) as archive:
        for name, (data, mode) in sorted(entries.items()):
            info = zipfile.ZipInfo(name, (1980, 1, 1, 0, 0, 0))
            info.create_system = 3
            info.external_attr = (stat.S_IFREG | mode) << 16
            archive.writestr(info, data)


def self_test():
    import tempfile
    with tempfile.TemporaryDirectory() as temp:
        root = Path(temp) / 'project'
        root.mkdir()
        f = root / 'sample.md'
        for value in ('/Users/' + 'example/project', 'Bearer ' + 'a' * 32, '----' + '-BEGIN PRIVATE KEY-----',
                      'http://localhost:2345/#' + '1' * 48, 'https://' + 'test:pwd@example.invalid', '\0'):
            f.write_text(value)
            try:
                collect(root)
            except ValueError:
                continue
            raise RuntimeError('expected privacy refusal')
        f.write_text('public')
        for name in ('.env', 'test.sqlite', 'sample.log', 'screen.png'):
            bad = root / name
            bad.touch()
            try:
                collect(root)
            except ValueError:
                bad.unlink()
                continue
            raise RuntimeError('expected artifact refusal')
        for name in ('docs/screenshots/private.png', *SCREENSHOTS):
            bad = root / name
            bad.parent.mkdir(parents=True, exist_ok=True)
            bad.write_bytes(b'\x89PNG\r\n\x1a\nunreviewed')
            try:
                collect(root)
            except ValueError:
                bad.unlink()
                continue
            raise RuntimeError('expected unreviewed screenshot refusal')
        if portable_key('docs/\u00c9.md') != portable_key('docs/e\u0301.md'):
            raise RuntimeError('ambiguous name canonicalization')
        for name in ('docs/aux.md', 'a:bad.go', 'test?.js', 'sk-' + 'a' * 32 + '.txt'):
            try:
                portable_key(name)
            except ValueError:
                continue
            raise RuntimeError('expected unsafe name refusal')
        if sys.platform != 'win32':
            link = root / 'link.md'
            link.symlink_to(f)
            try:
                collect(root)
            except ValueError:
                link.unlink()
            else:
                raise RuntimeError('expected symlink refusal')
        entries = collect(root)
        paths = [Path(temp) / (str(i) + '.zip') for i in range(2)]
        for p in paths:
            export(entries, p)
        if paths[0].read_bytes() != paths[1].read_bytes():
            raise RuntimeError('source archives differ')
        try:
            export(entries, paths[0])
        except FileExistsError:
            pass
        else:
            raise RuntimeError('existing output was not protected')
    print('PASS: privacy fixtures, portable paths, no overwrite and repeatable archive')


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('--zip', type=Path, help='new file outside the source tree')
    parser.add_argument('--self-test', action='store_true')
    args = parser.parse_args()
    try:
        if args.self_test:
            self_test()
        files = collect(ROOT)
        print('Source checks passed:', len(files), 'files (pattern scan only; review manually before publication)')
        if args.zip:
            if ROOT in args.zip.resolve().parents:
                raise ValueError('write outside the project')
            export(files, args.zip)
            print('Source zip SHA-256:', hashlib.sha256(args.zip.read_bytes()).hexdigest())
    except (ValueError, OSError) as exc:
        sys.exit('Source check stopped: ' + (str(exc) if type(exc) is ValueError else type(exc).__name__))
