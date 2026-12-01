#!/usr/bin/env python3
"""Generated apps must not call third-party origins by default, and must run
under the default Content-Security-Policy (script-src 'self', style-src 'self').

Sources (HTML/CSS/TS/JS/SVG) are always scanned. Built output (`dist/`, written
by `npm run build`) is scanned too when present: CI builds before running this.
Run:  python3 tests/test_no_third_party.py
"""
import re
import sys
import unittest
from pathlib import Path

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent.parent
FRONTENDS = ['frontend-template', 'fullstack-simple/frontend', 'fullstack-showcase/frontend',
             'fullstack-chat/frontend', 'fullstack-oidc/frontend']
UNIFIED_STATIC = 'fullstack-unified/static'
SKIP_DIRS = {'node_modules', 'dist', '.git'}
SCAN_SUFFIX = {'.html', '.css', '.ts', '.tsx', '.js', '.jsx', '.mjs', '.svg'}
# Hosts that are XML namespaces / the dev-server proxy target, never fetched.
ALLOWED_HOSTS = ('www.w3.org', 'localhost', '127.0.0.1')
URL = re.compile(r'(?:https?:)?//([A-Za-z0-9.-]+\.[A-Za-z]{2,}|localhost)[/:"\'\s)]?', re.I)
KNOWN_BAD = re.compile(r'googleapis|gstatic|cdn\.|unpkg|jsdelivr|cdnjs|googletagmanager|google-analytics|segment\.|sentry\.io', re.I)


def source_files(base: Path):
    for p in base.rglob('*'):
        if p.is_file() and p.suffix in SCAN_SUFFIX and not (SKIP_DIRS & set(p.relative_to(base).parts)):
            yield p


def is_test(p: Path) -> bool:
    return '.test.' in p.name or '.spec.' in p.name or p.parent.name == 'tests'


def external_refs(text: str):
    """External origins in markup/CSS contexts that make the browser fetch them."""
    refs = []
    for tag in re.findall(r'<(?:script|link|img|iframe|source|video|audio|embed|object)\b[^>]*>', text, re.I):
        for m in re.finditer(r'(?:src|href|data)\s*=\s*["\']?(https?://[^"\'\s>]+|//[^"\'\s>]+)', tag, re.I):
            host = re.sub(r'^(?:https?:)?//', '', m.group(1)).split('/')[0].split(':')[0]
            if host not in ALLOWED_HOSTS:
                refs.append(m.group(1))
    for m in re.finditer(r'@import\s+(?:url\()?\s*["\']?(https?://[^"\')\s]+)|url\(\s*["\']?(https?://[^"\')\s]+)', text, re.I):
        refs.append(m.group(1) or m.group(2))
    return refs


class NoThirdParty(unittest.TestCase):
    def targets(self):
        for fe in FRONTENDS:
            yield fe, ROOT / fe
        yield 'fullstack-unified', ROOT / UNIFIED_STATIC

    def test_sources_have_no_external_fetches(self):
        bad = []
        for name, base in self.targets():
            for p in source_files(base):
                if is_test(p):
                    continue
                text = p.read_text(errors='replace')
                for ref in external_refs(text):
                    bad.append(f'{p.relative_to(ROOT)}: {ref}')
                for m in KNOWN_BAD.finditer(text):
                    bad.append(f'{p.relative_to(ROOT)}: mentions {m.group(0)!r}')
        self.assertEqual(bad, [], 'third-party requests in templates; vendor the asset or add the origin to the CSP deliberately')

    def pages(self):
        for fe in FRONTENDS:
            yield fe + '/index.html', ROOT / fe / 'index.html'
            if (ROOT / fe / 'dist/index.html').exists():
                yield fe + '/dist/index.html', ROOT / fe / 'dist/index.html'
        yield UNIFIED_STATIC + '/index.html', ROOT / UNIFIED_STATIC / 'index.html'

    def test_pages_run_under_script_src_self(self):
        bad = []
        for name, p in self.pages():
            text = re.sub(r'<!--.*?-->', '', p.read_text(), flags=re.S)  # comments are not markup
            for m in re.finditer(r'<script\b([^>]*)>(.*?)</script>', text, re.S | re.I):
                if 'src=' not in m.group(1) or m.group(2).strip():
                    bad.append(f'{name}: inline <script>')
            if re.search(r'\son[a-z]+\s*=', text, re.I):
                bad.append(f'{name}: inline event handler attribute')
            if re.search(r'<style\b', text, re.I) or re.search(r'\sstyle\s*=', text, re.I):
                bad.append(f'{name}: inline style (needs style-src unsafe-inline)')
            for ref in external_refs(text):
                bad.append(f'{name}: external {ref}')
        self.assertEqual(bad, [])

    def test_built_css_has_no_external_urls(self):
        bad = []
        for fe in FRONTENDS:
            for css in (ROOT / fe / 'dist').glob('**/*.css'):
                bad += [f'{css.relative_to(ROOT)}: {r}' for r in external_refs(css.read_text())]
        self.assertEqual(bad, [])


if __name__ == '__main__':
    unittest.main()
