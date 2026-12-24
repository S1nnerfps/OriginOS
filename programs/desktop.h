/* Two surfaces inside the display process. The framebuffer owner and the
   bounds check stay in the kernel. Focus is also the top of the paint order. */
enum { PLAN, CALC, PANEL_H = 200, TOP_EDGE = 32, BOTTOM_EDGE = 280 };
struct surface { int x, y, width, hidden; };
struct desktop_state {
    struct surface windows[2];
    unsigned focus;
    int bright;
    struct calculator calc;
};

static const char *step_label(char state) {
    switch (state) {
    case 'D': return "DONE";
    case 'F': return "FAILED";
    case 'S': return "SKIPPED";
    case 'C': return "CANCEL";
    default: return 0;
    }
}

static int valid_rows(const char *rows) {
    unsigned n = text_length(rows);
    if (n > 12 || n % 3) return 0;
    for (unsigned i = 0; i < n; i += 3) {
        if ((rows[i] != 'L' && rows[i] != 'R') || !step_label(rows[i+1])) return 0;
        int prefix = rows[i+2] - '0';
        if (prefix != (int)i / 3 &&
            !(i && prefix == (int)i / 3 - 1 && rows[i-1] == rows[i+2])) return 0;
    }
    return 1;
}

static void arrange(struct desktop_state *d) {
    d->windows[PLAN] = (struct surface){14, 48, 250, 0};
    d->windows[CALC] = (struct surface){282, 64, 184, 0};
}

static int draw_plan(unsigned x, unsigned y, const struct colors *c, const char *rows) {
    unsigned n = text_length(rows) / 3, done = 0;
    for (unsigned i = 0; i < n; i++) done += rows[3*i+1] == 'D';
    if (!n) {
        return text(x+30, y+79, "NO PLAN YET", 2, c->ink) ||
               text(x+30, y+112, "RUN A PLAN IN HUGINN", 1, c->muted);
    }
    char count[] = {(char)('0'+done), '/', (char)('0'+n), 0};
    if (text(x+14, y+43, count, 2, c->ink) || text(x+60, y+48, "STEPS COMPLETE", 1, c->muted)) return -1;
    unsigned segment = 224 / n;
    for (unsigned i = 0; i < n; i++) {
        const char *r = rows + 3*i;
        unsigned color = r[1] == 'D' ? c->focus :
                         r[1] == 'F' ? (c == &light ? 0xab3537 : 0xff997c) : c->muted;
        unsigned top = y+77+29*i;
        char number[] = {(char)('1'+i), 0};
        char after[] = {'A','F','T','E','R',' ',r[2],0};
        if (rectangle(x+14+i*segment, y+64, segment-3, 4, color) ||
            rectangle(x+14, top, 20, 20, c->button) ||
            text(x+21, top+6, number, 1, c->ink) ||
            text(x+44, top+6, r[0] == 'R' ? "READ FILE" : "LIST DEMO", 1, c->ink) ||
            text(x+114, top+6, r[2] == '0' ? "START" : after, 1, c->muted) ||
            text(x+190, top+6, step_label(r[1]), 1, color)) return -1;
    }
    return 0;
}

static int draw_value(const struct desktop_state *d, const struct colors *c) {
    char value[8];
    calculator_value(&d->calc, value);
    unsigned x = d->windows[CALC].x, y = d->windows[CALC].y;
    char op[] = {d->calc.operation, 0};
    return rectangle(x+10, y+36, 164, 40, c->desk) ||
           text(x+16, y+52, op, 1, c->focus) ||
           text(x+166-18*text_length(value), y+45, value, 3, c->ink);
}

static int draw_surface(const struct desktop_state *d, unsigned id, const struct colors *c, const char *rows) {
    const struct surface *w = &d->windows[id];
    if (w->hidden) return 0;
    unsigned x = w->x, y = w->y, width = w->width;
    int active = id == d->focus;
    unsigned accent = active ? c->focus : c->edge;
    if (rectangle(x+4, y+4, width, PANEL_H, d->bright ? 0xbacdc9 : 0x060b10) ||
        rectangle(x, y, width, PANEL_H, accent) ||
        rectangle(x+1, y+1, width-2, PANEL_H-2, c->panel) ||
        rectangle(x+1, y+1, width-2, 28, active ? c->selected : c->button) ||
        rectangle(x+10, y+10, 7, 7, accent) ||
        text(x+25, y+8, id == PLAN ? "TASK PLAN" : "CALCULATOR", 2, c->ink) ||
        rectangle(x+width-20, y+15, 10, 2, c->muted)) return -1;
    if (id == PLAN) return draw_plan(x, y, c, rows);
    if (draw_value(d, c)) return -1;
    const char keys[] = "789/456*123-C0=+";
    for (unsigned i = 0; i < 16; i++) {
        unsigned left = x+10+i%4*42, top = y+83+i/4*28;
        char key[] = {keys[i], 0};
        if (rectangle(left, top, 38, 24, i == 14 ? c->focus : i%4 == 3 ? c->selected : c->button) ||
            text(left+14, top+5, key, 2, i == 14 ? c->desk : c->ink)) return -1;
    }
    return 0;
}

static int draw_desktop(const struct desktop_state *d, const struct colors *c, const char *rows) {
    if (rectangle(0, 0, WIDTH, HEIGHT, c->desk) ||
        rectangle(0, 0, WIDTH, 26, c->panel) ||
        rectangle(12, 6, 5, 14, c->focus) || rectangle(20, 6, 5, 9, c->focus) ||
        text(34, 6, "ORIGIN OS", 2, c->ink) || text(162, 10, "HUGINN   /   RAMFB", 1, c->muted) ||
        rectangle(0, 289, WIDTH, 31, c->panel) ||
        text(13, 301, "TAB SWITCH   WASD/ARROWS MOVE   M HIDE   R RESET   T THEME   Q EXIT", 1, c->ink))
        return -1;
    for (unsigned i = 0; i < 2; i++) {
        unsigned x = 326+74*i;
        if (rectangle(x, 4, 66, 18, i == d->focus ? c->selected : c->desk) ||
            text(x+9, 9, i ? "CALC" : "PLAN", 1, i == d->focus ? c->focus : c->muted) ||
            rectangle(x+52, 10, 6, d->windows[i].hidden ? 1 : 5, c->muted)) return -1;
    }
    return draw_surface(d, 1-d->focus, c, rows) || draw_surface(d, d->focus, c, rows);
}

static int clamp_coord(int x, int low, int high) {
    return x < low ? low : x > high ? high : x;
}

static int desktop_session(const char *rows) {
    struct desktop_state d = {0};
    arrange(&d);
    print_fd(1, "Desktop active. Tab switches or restores, WASD or arrows move, M hides, R resets layout, T changes theme, Q exits.\n");
    int value_only = 0;
    for (;;) {
        const struct colors *c = d.bright ? &light : &dark;
        if (value_only ? draw_value(&d, c) : draw_desktop(&d, c, rows))
            return failure("desktop", "drawing failed");
        struct surface *w = &d.windows[d.focus];
        char value[8];
        calculator_value(&d.calc, value);
        print_fd(1, d.focus ? "Desktop focus=calc x=" : "Desktop focus=plan x=");
        print_number(1, w->x); print_fd(1, " y="); print_number(1, w->y);
        print_fd(1, " value="); print_fd(1, value);
        print_fd(1, d.bright ? " light\n" : " dark\n");
        value_only = 0;
        char key;
        int escape = 0;
        for (;;) {
            long count = os_read(0, &key, 1);
            if (count < 0) return failure("desktop", "input failed");
            if (!count || key == 4) return 0;
            /* Decode CSI and SS3 before case folding. In particular ESC [ C
               must move right, not clear the calculator. */
            if (key == 27) { escape = 1; continue; }
            if (escape == 1) {
                escape = key == '[' || key == 'O' ? 2 : 0;
                if (escape) continue;
            }
            if (escape == 2) {
                if (key >= ' ' && key <= '?') continue;
                escape = 0;
                if (key < 'A' || key > 'D') continue;
                key = "wsda"[key - 'A'];
            }
            key = ascii_lower(key);
            if (key == 'q') return 0;
            if (key == '\t' || key == 'm') {
                if (key == 'm') w->hidden = 1;
                d.focus = 1-d.focus;
                d.windows[d.focus].hidden = 0;
            } else if (key == 'r') arrange(&d);
            else if (key == 't') d.bright = !d.bright;
            else if (key == 'w' || key == 's' || key == 'a' || key == 'd') {
                w->x = clamp_coord(w->x + (key == 'd' ? 16 : key == 'a' ? -16 : 0), 4, WIDTH-w->width-4);
                w->y = clamp_coord(w->y + (key == 's' ? 16 : key == 'w' ? -16 : 0), TOP_EDGE, BOTTOM_EDGE-PANEL_H);
            } else if (d.focus == CALC) {
                if (key == 'c') key = 'C';
                if (key == '\r' || key == '\n') key = '=';
                unsigned i = 0;
                while (i < KEY_COUNT && calculator_keys[i] != key) i++;
                if (i == KEY_COUNT) continue;
                calculate(&d.calc, key);
                value_only = 1;
            } else continue;
            break;
        }
    }
}
