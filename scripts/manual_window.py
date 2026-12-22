"""Bounded numeric expressions for browser drafts. All supported operations are pure."""
import ast
import math
import operator
import re


EXPRESSION = re.compile(r'[A-Za-z0-9_+*/^()., -]{1,96}\Z')
BINARY = {
    ast.Add: operator.add, ast.Sub: operator.sub, ast.Mult: operator.mul,
    ast.Div: operator.truediv, ast.Pow: math.pow,
}
FUNCTIONS = {
    name: getattr(math, name) for name in (
        'sqrt', 'exp', 'sin', 'cos', 'tan', 'asin', 'acos', 'atan',
        'log', 'log10', 'floor', 'ceil',
    )
}
FUNCTIONS['abs'] = abs
CONSTANTS = {'pi': math.pi, 'e': math.e}


def calculate(formula, values):
    budget = 256

    def expression(source, active=(), x=None):
        if not isinstance(source, str) or not EXPRESSION.fullmatch(source):
            raise ValueError('Use a short numeric expression.')
        root = ast.parse(source.strip().replace('^', '**'), mode='eval').body
        return visit(root, active, x)

    def visit(node, active, x):
        nonlocal budget
        budget -= 1
        if budget < 0:
            raise ValueError('Expression is too complex.')
        if isinstance(node, ast.Constant) and type(node.value) in (float, int):
            result = float(node.value)
        elif isinstance(node, ast.Name):
            if node.id == 'x' and x is not None:
                result = x
            elif node.id in values and node.id not in active:
                result = expression(values[node.id], (*active, node.id), x)
            elif node.id in CONSTANTS:
                result = CONSTANTS[node.id]
            else:
                raise ValueError('An input is missing or refers to itself.')
        elif isinstance(node, ast.UnaryOp) and type(node.op) in (ast.UAdd, ast.USub):
            operand = visit(node.operand, active, x)
            result = -operand if isinstance(node.op, ast.USub) else operand
        elif isinstance(node, ast.BinOp) and type(node.op) in BINARY:
            result = BINARY[type(node.op)](visit(node.left, active, x), visit(node.right, active, x))
        elif isinstance(node, ast.Call) and isinstance(node.func, ast.Name) and not node.keywords:
            if node.func.id in FUNCTIONS and len(node.args) == 1:
                result = FUNCTIONS[node.func.id](visit(node.args[0], active, x))
            elif (node.func.id == 'derivative' and len(node.args) == 2
                  and isinstance(node.args[0], ast.Name) and node.args[0].id in values
                  and node.args[0].id not in active):
                field = node.args[0].id
                point = visit(node.args[1], active, x)
                step = 1e-5 * max(1.0, abs(point))
                source = values[field]
                result = (expression(source, (*active, field), point + step)
                          - expression(source, (*active, field), point - step)) / (2 * step)
            else:
                raise ValueError('Unsupported function or number of arguments.')
        else:
            raise ValueError('Unsupported expression.')
        if not math.isfinite(result):
            raise ValueError('The result is outside the numeric range.')
        return result

    return format(expression(formula), '.12g')


def run_action(window, request):
    if not isinstance(request, dict) or set(request) != {'revision', 'action', 'values'}:
        raise ValueError('Invalid button request.')
    action, values = request['action'], request['values']
    if not window or request['revision'] != window['revision']:
        raise ValueError('The draft changed. Try the current window.')
    if 'clock' in window:
        raise ValueError('A clock does not accept formula actions.')
    if type(action) is not int or not 0 <= action < len(window['actions']):
        raise ValueError('Invalid button.')
    fields = {field['id'] for field in (window['inputs'] or [])}
    if (not isinstance(values, dict) or set(values) != fields
            or any(not isinstance(value, str) or len(value) > 96 for value in values.values())):
        raise ValueError('Invalid window inputs.')
    try:
        return calculate(window['actions'][action]['formula'], values)
    except (SyntaxError, ArithmeticError):
        raise ValueError('Check the expression and the numeric range.') from None
