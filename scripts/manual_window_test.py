import json
from pathlib import Path
import tempfile
import unittest
from unittest.mock import patch

from manual_services import ClockReceipts
from manual_window import calculate, run_action


class ManualWindowTest(unittest.TestCase):
    def test_only_consecutive_ticks_for_current_clock_count(self):
        with tempfile.TemporaryDirectory() as folder:
            draft = Path(folder) / 'window.json'
            receipt = Path(folder) / 'window.json.tick'
            clock = {'source': 'browser-local', 'face': 'analog-digital', 'tick_ms': 1000}
            draft.write_text(json.dumps({'revision': 3, 'clock': clock}))
            tracker = ClockReceipts(draft)
            for bad in (None, {}, {'revision': 3, 'second': True}, {'revision': 3, 'second': 60},
                        {'revision': 2, 'second': 1}, {'revision': 3, 'second': 5, 'extra': 1}):
                with self.assertRaises(ValueError):
                    tracker.record(bad)
            with patch('manual_services.time.monotonic', side_effect=[0, .01, .4, 6, 7, 8, 9]):
                for second in (56, 57, 57, 58):
                    self.assertFalse(tracker.record({'revision': 3, 'second': second}))
                self.assertFalse(receipt.exists())
                for second in (59, 0):
                    self.assertTrue(tracker.record({'revision': 3, 'second': second}))
                self.assertEqual(receipt.read_text(), '3')
                draft.write_text(json.dumps({'revision': 4, 'clock': clock}))
                self.assertFalse(tracker.record({'revision': 4, 'second': 1}))
                draft.write_text(json.dumps({'revision': 5, 'inputs': []}))
                with self.assertRaises(ValueError):
                    tracker.record({'revision': 5, 'second': 2})
                self.assertEqual(receipt.read_text(), '3')

    def test_clock_has_no_formula_actions(self):
        with self.assertRaisesRegex(ValueError, 'clock'):
            run_action({'revision': 1, 'clock': {}}, {'revision': 1, 'action': 0, 'values': {}})

    def test_scientific_and_generic_forms(self):
        self.assertAlmostEqual(float(calculate('derivative(f,x)', {'f': 'x^3', 'x': '2'})), 12)
        self.assertEqual(calculate('c * 9 / 5 + 32', {'c': '100'}), '212')
        self.assertEqual(calculate('f', {'f': 'x^2+1', 'x': '3'}), '10')

    def test_invalid_expressions(self):
        for formula in ('a.__class__', 'open(x)', 'x[0]', 'x//2', 'x', 'exp(1000000)'):
            with self.subTest(formula=formula):
                with self.assertRaises((ValueError, OverflowError)):
                    calculate(formula, {'x': 'x'})

    def test_old_revision_and_unlisted_inputs_are_rejected(self):
        window = {'revision': 3, 'actions': [{'formula': 'a'}], 'inputs': [{'id': 'a'}]}
        valid = {'revision': 3, 'action': 0, 'values': {'a': '2'}}
        self.assertEqual(run_action(window, valid), '2')
        for invalid in ({**valid, 'revision': 1}, {**valid, 'values': {'a': '2', 'b': '3'}}):
            with self.assertRaises(ValueError):
                run_action(window, invalid)


if __name__ == '__main__':
    unittest.main()
