import unittest

from manual_window import calculate, run_action


class ManualWindowTest(unittest.TestCase):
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
