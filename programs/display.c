#include "common.h"

enum { WIDTH = 480, HEIGHT = 320, BUTTON_X = 64, BUTTON_Y = 170, BUTTON_STEP = 124 };
static const char *const controls[] = {"LIGHT", "DARK", "EXIT"};
static const char *const focus_names[] = {"Light", "Dark", "Exit"};

static const struct {
    char letter;
    unsigned char rows[7];
} glyphs[] = {
    {'A', {14, 17, 17, 31, 17, 17, 17}}, {'B', {30, 17, 17, 30, 17, 17, 30}},
    {'C', {14, 17, 16, 16, 16, 17, 14}}, {'D', {30, 17, 17, 17, 17, 17, 30}},
    {'E', {31, 16, 16, 30, 16, 16, 31}}, {'F', {31, 16, 16, 30, 16, 16, 16}},
    {'G', {14, 17, 16, 23, 17, 17, 15}}, {'H', {17, 17, 17, 31, 17, 17, 17}},
    {'I', {14, 4, 4, 4, 4, 4, 14}}, {'K', {17, 18, 20, 24, 20, 18, 17}},
    {'L', {16, 16, 16, 16, 16, 16, 31}}, {'N', {17, 25, 21, 19, 17, 17, 17}},
    {'O', {14, 17, 17, 17, 17, 17, 14}}, {'P', {30, 17, 17, 30, 16, 16, 16}},
    {'R', {30, 17, 17, 30, 20, 18, 17}},
    {'S', {15, 16, 16, 14, 1, 1, 30}}, {'T', {31, 4, 4, 4, 4, 4, 4}},
    {'U', {17, 17, 17, 17, 17, 17, 14}}, {'X', {17, 17, 10, 4, 10, 17, 17}},
    {'Y', {17, 17, 10, 4, 4, 4, 4}},
    {'J', {7, 2, 2, 2, 18, 18, 12}}, {'M', {17, 27, 21, 21, 17, 17, 17}},
    {'Q', {14, 17, 17, 17, 21, 18, 13}}, {'V', {17, 17, 17, 17, 17, 10, 4}},
    {'W', {17, 17, 17, 21, 21, 27, 17}}, {'Z', {31, 1, 2, 4, 8, 16, 31}},
    {'0', {14, 17, 19, 21, 25, 17, 14}}, {'1', {4, 12, 4, 4, 4, 4, 14}},
    {'2', {14, 17, 1, 2, 4, 8, 31}}, {'3', {30, 1, 1, 14, 1, 1, 30}},
    {'4', {2, 6, 10, 18, 31, 2, 2}}, {'5', {31, 16, 16, 30, 1, 1, 30}},
    {'6', {14, 16, 16, 30, 17, 17, 14}}, {'7', {31, 1, 2, 4, 8, 8, 8}},
    {'8', {14, 17, 17, 14, 17, 17, 14}}, {'9', {14, 17, 17, 15, 1, 1, 14}},
    {'+', {0, 4, 4, 31, 4, 4, 0}}, {'-', {0, 0, 0, 31, 0, 0, 0}},
    {'*', {0, 17, 10, 31, 10, 17, 0}}, {'/', {1, 1, 2, 4, 8, 16, 16}},
    {'=', {0, 0, 31, 0, 31, 0, 0}},
};

struct colors {
    unsigned desk, panel, edge, ink, button, muted, focus, selected;
};

static const struct colors dark = {0x0c1118, 0x16222c, 0x394e5a, 0xedf5f7, 0x23333e, 0xadc0c9, 0x9bdfc9, 0x233f40};
static const struct colors light = {0xeaf0ed, 0xfdfdfa, 0xb5c7c7, 0x182c30, 0xe6eeea, 0x41575d, 0x176451, 0xcdebe2};

static int rectangle(unsigned x, unsigned y, unsigned width, unsigned height, unsigned color) {
    /* The syscall bounds pixel work. Split large fills into row strips. */
    unsigned rows = 16384 / width;
    while (height) {
        unsigned chunk = height < rows ? height : rows;
        if (os_display(DISPLAY_FILL, x, y, width, chunk, color)) return -1;
        height -= chunk;
        y += chunk;
    }
    return 0;
}

static int text(unsigned x, unsigned y, const char *label, unsigned scale, unsigned color) {
    for (; *label; label++, x += 6 * scale) {
        char letter = *label;
        if (letter >= 'a' && letter <= 'z') letter = (char)(letter - 'a' + 'A');
        for (unsigned i = 0; i < sizeof(glyphs) / sizeof(glyphs[0]); i++) {
            if (glyphs[i].letter != letter) continue;
            for (unsigned r = 0; r < 7; r++)
                for (unsigned c = 0; c < 5; c++)
                    if ((glyphs[i].rows[r] & (1 << (4 - c))) &&
                        rectangle(x + c * scale, y + r * scale, scale, scale, color)) return -1;
            break;
        }
    }
    return 0;
}

static int paint(unsigned focus, int is_light) {
    const struct colors *colors = is_light ? &light : &dark;
    if (rectangle(0, 0, WIDTH, HEIGHT, colors->desk) ||
        rectangle(32, 32, 416, 256, colors->edge) ||
        rectangle(33, 33, 414, 254, colors->panel) ||
        text(60, 60, "ORIGIN", 3, colors->ink) ||
        text(60, 108, "DISPLAY", 2, colors->muted) ||
        text(60, 251, "TAB TO FOCUS   ENTER TO SELECT", 1, colors->muted)) return -1;
    for (unsigned i = 0; i < sizeof(controls) / sizeof(controls[0]); i++) {
        unsigned x = BUTTON_X + i * BUTTON_STEP;
        unsigned border = i == focus ? colors->focus : colors->edge;
        unsigned fill = i == focus ? colors->selected : colors->button;
        unsigned inset = i == focus ? 3 : 1;
        if (rectangle(x, BUTTON_Y, 104, 52, border) ||
            rectangle(x + inset, BUTTON_Y + inset, 104 - 2 * inset, 52 - 2 * inset, fill) ||
            text(x + (104 - text_length(controls[i]) * 12) / 2, BUTTON_Y + 19,
                 controls[i], 2, colors->ink)) return -1;
    }
    return 0;
}

static int display_demo(void) {
    unsigned focus = 0;
    int is_light = 0, status = 0;
    print_fd(1, "Display active. Tab moves focus, Enter selects, q returns to Huginn.\n");
    for (;;) {
        if (paint(focus, is_light)) {
            status = failure("display", "drawing failed");
            break;
        }
        print_fd(1, "Display focus: "); print_fd(1, focus_names[focus]); print_fd(1, "\n");
        print_fd(1, is_light ? "Display theme: light\n" : "Display theme: dark\n");
        char key = 0;
        long count;
        do {
            count = os_read(0, &key, 1);
        } while (count == 1 && key != '\t' && key != '\r' && key != '\n' && key != 'q' && key != 4);
        if (count < 0) status = failure("display", "terminal read failed");
        if (count != 1 || key == 'q' || key == 4) break;
        if (key == '\t') focus = (focus + 1) % 3;
        else if (focus == 2) break;
        else is_light = focus == 0;
    }
    return status;
}

static const char calculator_keys[] = "0123456789+-*/=C";
enum { KEY_COUNT = sizeof(calculator_keys) - 1, CALCULATOR_LIMIT = 999999 };
struct calculator {
    long value, left;
    char operation;
    int entering, error;
};

static void calculate(struct calculator *calc, char key) {
    if (key == 'C') {
        *calc = (struct calculator){0};
        return;
    }
    if (calc->error) return;
    if (key >= '0' && key <= '9') {
        long number = (calc->entering ? calc->value * 10 : 0) + key - '0';
        if (number > CALCULATOR_LIMIT) calc->error = 1;
        else calc->value = number;
        calc->entering = 1;
        return;
    }
    if (calc->operation && calc->entering) {
        long result = calc->value;
        switch (calc->operation) {
        case '+': result = calc->left + result; break;
        case '-': result = calc->left - result; break;
        case '*': result = calc->left * result; break;
        case '/':
            if (!result) {
                calc->error = 1;
                return;
            }
            result = calc->left / result;
            break;
        }
        if (result < -CALCULATOR_LIMIT || result > CALCULATOR_LIMIT) {
            calc->error = 1;
            return;
        }
        calc->value = result;
    }
    if (key == '=' && calc->operation && !calc->entering) return;
    calc->left = calc->value;
    calc->operation = key == '=' ? 0 : key;
    calc->entering = 0;
}

static void calculator_value(const struct calculator *calc, char value[8]) {
    if (calc->error) {
        for (unsigned i = 0; i < sizeof("ERROR"); i++) value[i] = "ERROR"[i];
        return;
    }
    unsigned digits = 0;
    long number = calc->value;
    if (number < 0) {
        *value++ = '-';
        number = -number;
    }
    char reverse[6];
    do {
        reverse[digits++] = (char)('0' + number % 10);
        number /= 10;
    } while (number);
    while (digits) *value++ = reverse[--digits];
    *value = 0;
}

static int paint_calculator(unsigned focus, const struct colors *colors, const char *value, const char *title) {
    if (rectangle(0, 0, WIDTH, HEIGHT, colors->desk) ||
        rectangle(32, 16, 416, 288, colors->panel) ||
        text(64, 32, title, 3, colors->ink) ||
        rectangle(64, 64, 352, 44, colors->button) ||
        text(80, 74, value, 3, colors->ink) ||
        text(64, 284, "TAB TO FOCUS   ENTER TO SELECT", 1, colors->muted)) return -1;
    for (unsigned i = 0; i < KEY_COUNT; i++) {
        unsigned x = 64 + i % 4 * 90, y = 118 + i / 4 * 40;
        char label[] = {calculator_keys[i], 0};
        unsigned inset = i == focus ? 3 : 1;
        if (rectangle(x, y, 82, 34, i == focus ? colors->focus : colors->edge) ||
            rectangle(x + inset, y + inset, 82 - 2 * inset, 34 - 2 * inset,
                      i == focus ? colors->selected : colors->button) ||
            text(x + 36, y + 10, label, 2, colors->ink)) return -1;
    }
    return 0;
}

static int calculator_session(int is_light, const char *title) {
    struct calculator calc = {0};
    unsigned focus = 0;
    print_fd(1, is_light ? "Calculator active (light).\n" : "Calculator active (dark).\n");
    print_fd(1, "Window title: "); print_fd(1, title); print_fd(1, "\n");
    print_fd(1, "Tab moves focus, Enter selects, digits and operators also work, q returns to Huginn.\n");
    for (;;) {
        char value[8];
        calculator_value(&calc, value);
        if (paint_calculator(focus, is_light ? &light : &dark, value, title))
            return failure("display", "drawing failed");
        char label[] = {calculator_keys[focus], 0};
        print_fd(1, "Calculator focus: "); print_fd(1, label); print_fd(1, "\n");
        print_fd(1, "Calculator value: "); print_fd(1, value); print_fd(1, "\n");

        char key = 0;
        long count = os_read(0, &key, 1);
        if (count < 0) return failure("display", "terminal read failed");
        if (count != 1 || key == 'q' || key == 4) return 0;
        if (key == '\t') {
            focus = (focus + 1) % KEY_COUNT;
        } else {
            if (key == '\r' || key == '\n') key = calculator_keys[focus];
            if (key == 'c') key = 'C';
            for (unsigned i = 0; i < KEY_COUNT; i++) {
                if (key == calculator_keys[i]) {
                    calculate(&calc, key);
                    break;
                }
            }
        }
    }
}

#include "desktop.h"

int program_main(long argc, char **argv) {
    int desktop = argc == 3 && text_equal(argv[1], "desktop");
    if (desktop && !valid_rows(argv[2])) return failure("desktop", "invalid plan snapshot");
    int calculator = (argc == 3 || argc == 4) && text_equal(argv[1], "calculator");
    if (!desktop && argc != 1 && (!calculator || (!text_equal(argv[2], "dark") && !text_equal(argv[2], "light"))))
        return failure("display", "usage: display [calculator dark|light [TITLE]]");
    const char *title = argc == 4 ? argv[3] : "Calculator";
    if (!valid_window_title(title)) return failure("display", "invalid calculator title");
    if (os_display(DISPLAY_QUERY, 0, 0, 0, 0, 0) != (WIDTH << 16 | HEIGHT))
        return failure("display", "480x320 display unavailable");
    if (os_display(DISPLAY_CLAIM, 0, 0, 0, 0, 0)) return failure("display", "focus unavailable");
    int status = desktop ? desktop_session(argv[2]) :
                 calculator ? calculator_session(text_equal(argv[2], "light"), title) : display_demo();
    if (os_display(DISPLAY_RELEASE, 0, 0, 0, 0, 0) && !status)
        status = failure("display", "focus release failed");
    return status;
}
