#!/usr/bin/env python3
"""Every template must ship real tests AND declare how to run them.

The platform reads `validation.commands` from moses-app.config.json to know a
generated app is testable (backend/internal/services/dependency_policy.go:
`policy.NoTests = cfg.Tests == nil && !hasValidation`). Without it Moses'
dependency updates are delivered "clearly labelled as untested". Run:
    python3 tests/test_declared_tests.py
"""
import json
import sys
import unittest
from pathlib import Path

sys.dont_write_bytecode = True
ROOT = Path(__file__).resolve().parent.parent
# template -> (frontend dir or None, backend dir or None)
TEMPLATES = {
    'frontend-template': ('.', None),
    'backend-template': (None, '.'),
    'fullstack-unified': (None, '.'),
    'fullstack-simple': ('frontend', 'backend'),
    'fullstack-showcase': ('frontend', 'backend'),
    'fullstack-chat': ('frontend', 'backend'),
    'fullstack-oidc': ('frontend', 'backend'),
}


class DeclaredTests(unittest.TestCase):
    def test_each_template_declares_and_ships_tests(self):
        for name, (fe, be) in TEMPLATES.items():
            with self.subTest(template=name):
                cfg = json.loads((ROOT / name / 'moses-app.config.json').read_text())
                v = cfg.get('validation') or {}
                self.assertTrue(v.get('enabled'), 'validation.enabled must be true')
                runs = ' && '.join(c['run'] for c in v.get('commands', []) if c.get('required', True))
                if be:
                    self.assertIn('go test ./...', runs)
                    self.assertTrue(list((ROOT / name / be).rglob('*_test.go')), 'no Go tests shipped')
                if fe:
                    self.assertIn('npm test', runs)
                    pkg = json.loads((ROOT / name / fe / 'package.json').read_text())
                    self.assertEqual(pkg['scripts']['test'], 'vitest run')
                    self.assertTrue(list((ROOT / name / fe / 'src').rglob('*.test.ts*')), 'no frontend tests shipped')


if __name__ == '__main__':
    unittest.main()
