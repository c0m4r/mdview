// GTK 3 front end of mdview. The Go side (app.go) owns the document state
// and lays out text (pkg/render); this file builds the window and applies
// the laid-out text, tags and widgets to a read-only GtkTextView.
//
// Tables and code blocks are "boxes": each one is a GtkTextView of its own
// in a horizontally scrolling GtkScrolledWindow that is anchored in the main
// view, so a wide table scrolls by itself instead of widening the whole
// document. Box views share the tag table of the main buffer, so the theme,
// links and search highlighting work in them as well. A very tall box gets
// only the part of its height near the window (see MdSlice).
//
// The buffers hold only the text of the document. What decorates it is drawn
// by the views (MdView below): the frame, the header with its copy button and
// the line numbers of code blocks, and the bars of block quotes. None of it
// can be selected, so a selection is copied as it reads in the document.

#include "bridge.h"

#include <math.h>
#include <stdlib.h>
#include <string.h>

#define MAX_SEARCH_MATCHES 5000
#define MIN_BOX_WIDTH 120
#define CODE_RADIUS 6  /* of the corners of a code block */
#define CODE_BORDER 1  /* width of its frame */
#define COPIED_MS 1500 /* how long a copy button says so */
#define SLICE_MIN_HEIGHT 4096 /* a box taller than this is shown in slices */
#define SLICE_MARGIN 256      /* of a slice, above and below the window */

typedef struct {
    AppUI *app; /* AppUI is declared in bridge.h */
    GtkWidget *holder; /* MdSlice anchored in the main view */
    GtkWidget *scroll; /* GtkScrolledWindow inside it */
    GtkWidget *view;   /* GtkTextView inside that */
    GtkTextBuffer *buffer;
    GtkTextChildAnchor *anchor;
    gboolean code;
    int gutter; /* width of the line numbers of a code box, with the frame */
    int width, height;
    gboolean resized; /* height changed since the main view laid out its line */
} Box;

/* A code block of the main buffer. */
typedef struct {
    int header;     /* offset of its header line, which is empty */
    int start, end; /* its lines, [start, end), or the line of its box */
    int box;        /* index of the box with the lines, or -1 */
    int gutter;     /* width of the line numbers left of the lines */
    char *label;
} Code;

/* A block quote of the main buffer: a bar along the lines [start, end). */
typedef struct {
    int start, end;
    int x;     /* left edge of the bar */
    int color; /* index into AppUI.quote_bars */
} Quote;

/* A search match in the main buffer (box < 0) or in a box. Matches are
 * sorted by key, the offset in the main buffer (for a box: of its anchor),
 * which is document order. */
typedef struct {
    int key, box, start, end;
} Match;

struct AppUI {
    GtkWidget *window;
    GtkWidget *header;
    GtkWidget *btn_back, *btn_fwd, *btn_auto_reload, *btn_toc, *btn_security;
    GtkWidget *toc_popover, *toc_list;
    GtkWidget *search_bar, *search_entry, *search_label;
    GtkWidget *view;
    GtkTextBuffer *buffer;
    GtkTextTag *search_tag, *search_active_tag;
    GtkTextTag *relayout_tag; /* re-applied to make the main view lay out a line again */
    GtkTextMark *scroll_mark;
    GtkWidget *status_file, *status_meta, *status_security;
    GtkCssProvider *css;
    GArray *matches; /* Match */
    int match_index;
    GPtrArray *boxes; /* Box *, in document order */
    GArray *codes;    /* Code, in document order */
    GArray *quotes;   /* Quote, sorted by start */
    int side_margin;
    /* Measured by ui_monospace_width for the font size of the theme. */
    PangoFontDescription *font_mono, *font_label, *font_button;
    int mono_width, mono_line_height;
    int button_text_width[2], button_text_height; /* "Copy" and "Copied" */
    /* Set by ui_set_theme. */
    GdkRGBA code_bg, code_header_bg, code_border, code_label, line_number;
    GdkRGBA button_hover_bg, button_hover_fg, success, quote_bars[6];
    int code_pad;
    int layout_width; /* main view width the boxes were sized for */
    guint layout_idle, relayout_idle;
    guint generation; /* incremented whenever the content is replaced */
    GFileMonitor *monitor;
    guint reload_timer;
    gboolean fullscreen;
    GdkCursor *hand_cursor;
    /* Under the pointer: a link at hover_offset of hover_view, or the copy
     * button of the code block hover_code (-1: neither). */
    GtkWidget *hover_view;
    int hover_offset, hover_code;
    int pressed_code; /* copy button the mouse button went down on */
    int copied_code;  /* copy button that was just used */
    guint copied_timer;
};

/* The text views: the main one (box NULL) and those of the boxes. */
typedef struct {
    GtkTextView parent;
    AppUI *app;
    Box *box;
} MdView;

typedef struct {
    GtkTextViewClass parent_class;
} MdViewClass;

GType md_view_get_type(void);

/* ---------------------------------------------------------------------------
 * Small helpers
 * ------------------------------------------------------------------------- */

static GtkWidget *icon_button(const char *icon, const char *tooltip, GCallback cb, gpointer data) {
    GtkWidget *b = gtk_button_new_from_icon_name(icon, GTK_ICON_SIZE_BUTTON);
    gtk_widget_set_tooltip_text(b, tooltip);
    gtk_widget_set_focus_on_click(b, FALSE);
    g_signal_connect_swapped(b, "clicked", cb, data);
    return b;
}

static void raise_search_tags(AppUI *app) {
    GtkTextTagTable *table = gtk_text_buffer_get_tag_table(app->buffer);
    int top = gtk_text_tag_table_get_size(table) - 1;
    gtk_text_tag_set_priority(app->search_tag, top);
    gtk_text_tag_set_priority(app->search_active_tag, top);
}

static Box *get_box(AppUI *app, int index) { return g_ptr_array_index(app->boxes, index); }

/* Returns the index of the box a text view shows, or -1 for the main view. */
static int view_box(GObject *view) { return GPOINTER_TO_INT(g_object_get_data(view, "mdview-box")) - 1; }

/* Scrolls the main view to an iterator. Navigation passes xalign 1.0 to
 * scroll vertically only: it asks for the iterator at the right edge, and
 * GTK clamps the resulting negative horizontal position to 0, so the left
 * margin of the document never scrolls out of view. */
static void scroll_to_iter(AppUI *app, GtkTextIter *it, double xalign, double yalign) {
    gtk_text_buffer_move_mark(app->buffer, app->scroll_mark, it);
    gtk_text_view_scroll_to_mark(GTK_TEXT_VIEW(app->view), app->scroll_mark, 0.0, TRUE, xalign, yalign);
}

/* Shows a position inside a box: the main view scrolls vertically to the
 * line of the box, the box horizontally to the position. */
static void scroll_to_box_iter(AppUI *app, Box *bx, GtkTextIter *it, double yalign) {
    GtkTextIter at;
    GdkRectangle anchor, pos, visible;
    gtk_text_buffer_get_iter_at_child_anchor(app->buffer, &at, bx->anchor);
    gtk_text_view_get_iter_location(GTK_TEXT_VIEW(app->view), &at, &anchor);
    gtk_text_view_get_iter_location(GTK_TEXT_VIEW(bx->view), it, &pos);
    gtk_text_view_get_visible_rect(GTK_TEXT_VIEW(app->view), &visible);
    GtkAdjustment *adj = gtk_scrollable_get_vadjustment(GTK_SCROLLABLE(app->view));
    double y = anchor.y + pos.y + pos.height / 2.0;
    gtk_adjustment_set_value(adj, gtk_adjustment_get_value(adj) + y - visible.y - yalign * visible.height);
    gtk_text_view_scroll_to_iter(GTK_TEXT_VIEW(bx->view), it, 0.0, FALSE, 0.0, 0.0);
}

/* ---------------------------------------------------------------------------
 * Search (entirely on the C side; matches are stored as offsets)
 * ------------------------------------------------------------------------- */

static GtkTextBuffer *match_buffer(AppUI *app, const Match *m) {
    return m->box < 0 ? app->buffer : get_box(app, m->box)->buffer;
}

static void match_iters(AppUI *app, const Match *m, GtkTextIter *s, GtkTextIter *e) {
    GtkTextBuffer *buf = match_buffer(app, m);
    gtk_text_buffer_get_iter_at_offset(buf, s, m->start);
    gtk_text_buffer_get_iter_at_offset(buf, e, m->end);
}

static void search_label(AppUI *app) {
    int n = (int)app->matches->len;
    char buf[64];
    if (n == 0) {
        const char *q = gtk_entry_get_text(GTK_ENTRY(app->search_entry));
        snprintf(buf, sizeof(buf), "%s", q && *q ? "No matches" : "");
    } else {
        snprintf(buf, sizeof(buf), "%d of %d%s", app->match_index + 1, n, n >= MAX_SEARCH_MATCHES ? "+" : "");
    }
    gtk_label_set_text(GTK_LABEL(app->search_label), buf);
}

static void clear_search_tags(AppUI *app, GtkTextBuffer *buf) {
    GtkTextIter s, e;
    gtk_text_buffer_get_bounds(buf, &s, &e);
    gtk_text_buffer_remove_tag(buf, app->search_tag, &s, &e);
    gtk_text_buffer_remove_tag(buf, app->search_active_tag, &s, &e);
}

static void search_clear(AppUI *app) {
    clear_search_tags(app, app->buffer);
    for (guint i = 0; i < app->boxes->len; i++) {
        clear_search_tags(app, get_box(app, (int)i)->buffer);
    }
    g_array_set_size(app->matches, 0);
    app->match_index = -1;
}

static void search_goto(AppUI *app, int index) {
    int n = (int)app->matches->len;
    if (n == 0) {
        search_label(app);
        return;
    }
    GtkTextIter s, e;
    if (app->match_index >= 0 && app->match_index < n) {
        const Match *old = &g_array_index(app->matches, Match, app->match_index);
        match_iters(app, old, &s, &e);
        gtk_text_buffer_remove_tag(match_buffer(app, old), app->search_active_tag, &s, &e);
    }
    app->match_index = ((index % n) + n) % n;
    const Match *m = &g_array_index(app->matches, Match, app->match_index);
    match_iters(app, m, &s, &e);
    gtk_text_buffer_apply_tag(match_buffer(app, m), app->search_active_tag, &s, &e);
    if (m->box < 0) {
        scroll_to_iter(app, &s, 0.5, 0.4);
    } else {
        scroll_to_box_iter(app, get_box(app, m->box), &s, 0.4);
    }
    search_label(app);
}

static void search_buffer(AppUI *app, GtkTextBuffer *buf, int box, int key, const char *q) {
    GtkTextIter it, ms, me;
    gtk_text_buffer_get_start_iter(buf, &it);
    while (app->matches->len < MAX_SEARCH_MATCHES &&
           gtk_text_iter_forward_search(&it, q, GTK_TEXT_SEARCH_CASE_INSENSITIVE | GTK_TEXT_SEARCH_TEXT_ONLY, &ms, &me, NULL)) {
        Match m = {key, box, gtk_text_iter_get_offset(&ms), gtk_text_iter_get_offset(&me)};
        if (box < 0) {
            m.key = m.start;
        }
        g_array_append_val(app->matches, m);
        gtk_text_buffer_apply_tag(buf, app->search_tag, &ms, &me);
        it = me;
    }
}

static int match_cmp(gconstpointer a, gconstpointer b) {
    const Match *x = a, *y = b;
    if (x->key != y->key) {
        return x->key < y->key ? -1 : 1;
    }
    if (x->box != y->box) {
        return x->box < y->box ? -1 : 1;
    }
    return (x->start > y->start) - (x->start < y->start);
}

static void search_run(AppUI *app) {
    search_clear(app);
    const char *q = gtk_entry_get_text(GTK_ENTRY(app->search_entry));
    if (q != NULL && *q != '\0') {
        search_buffer(app, app->buffer, -1, 0, q);
        for (guint i = 0; i < app->boxes->len; i++) {
            Box *bx = get_box(app, (int)i);
            GtkTextIter at;
            gtk_text_buffer_get_iter_at_child_anchor(app->buffer, &at, bx->anchor);
            search_buffer(app, bx->buffer, (int)i, gtk_text_iter_get_offset(&at), q);
        }
        g_array_sort(app->matches, match_cmp);
    }
    if (app->matches->len > 0) {
        search_goto(app, 0);
    } else {
        search_label(app);
    }
}

static void on_search_changed(AppUI *app) { search_run(app); }
static void on_search_next(AppUI *app) { search_goto(app, app->match_index + 1); }
static void on_search_prev(AppUI *app) { search_goto(app, app->match_index - 1); }

static gboolean on_search_key(GtkWidget *w, GdkEventKey *ev, AppUI *app) {
    (void)w;
    if ((ev->keyval == GDK_KEY_Return || ev->keyval == GDK_KEY_KP_Enter) && (ev->state & GDK_SHIFT_MASK)) {
        on_search_prev(app);
        return TRUE;
    }
    return FALSE;
}

static void on_search_mode(GObject *bar, GParamSpec *p, AppUI *app) {
    (void)p;
    if (!gtk_search_bar_get_search_mode(GTK_SEARCH_BAR(bar))) {
        search_clear(app);
        search_label(app);
        gtk_widget_grab_focus(app->view);
    }
}

static void toggle_search(AppUI *app) {
    GtkSearchBar *bar = GTK_SEARCH_BAR(app->search_bar);
    gboolean on = !gtk_search_bar_get_search_mode(bar);
    gtk_search_bar_set_search_mode(bar, on);
    if (on) {
        gtk_widget_grab_focus(app->search_entry);
    }
}

/* ---------------------------------------------------------------------------
 * Links: one shared "link" tag; Go maps (box, offset) to targets
 * ------------------------------------------------------------------------- */

static gboolean is_link(AppUI *app, GtkTextIter *it) {
    GtkTextTag *link = gtk_text_tag_table_lookup(gtk_text_buffer_get_tag_table(app->buffer), "link");
    return link != NULL && gtk_text_iter_has_tag(it, link);
}

/* Converts the position of an event in a window of a text view to buffer
 * coordinates. FALSE if it is not over the text (but over line numbers). */
static gboolean event_to_buffer(GtkWidget *view, GdkWindow *window, double x, double y, int *bx, int *by) {
    GtkTextView *tv = GTK_TEXT_VIEW(view);
    if (window == NULL || gtk_text_view_get_window_type(tv, window) != GTK_TEXT_WINDOW_TEXT) {
        return FALSE;
    }
    gtk_text_view_window_to_buffer_coords(tv, GTK_TEXT_WINDOW_TEXT, (int)x, (int)y, bx, by);
    return TRUE;
}

static void set_view_cursor(GtkWidget *view, GdkCursor *cursor) {
    GdkWindow *win = gtk_text_view_get_window(GTK_TEXT_VIEW(view), GTK_TEXT_WINDOW_TEXT);
    if (win != NULL) {
        gdk_window_set_cursor(win, cursor);
    }
}

/* Tracks what is under the pointer: a link at an offset of a view, or the
 * copy button of a code block of the main view (-1: not that). */
static void set_hover(AppUI *app, GtkWidget *view, int offset, int code) {
    if (offset < 0 && code < 0) {
        view = NULL;
    }
    if (view == app->hover_view && offset == app->hover_offset && code == app->hover_code) {
        return;
    }
    if (view != app->hover_view) {
        if (app->hover_view != NULL) {
            set_view_cursor(app->hover_view, NULL);
        }
        if (view != NULL) {
            set_view_cursor(view, app->hand_cursor);
        }
    }
    if (code != app->hover_code) {
        gtk_widget_queue_draw(app->view);
    }
    app->hover_view = view;
    app->hover_offset = offset;
    app->hover_code = code;
    go_on_hover(view != NULL ? view_box(G_OBJECT(view)) : -1, offset, code);
}

static int copy_button_at(AppUI *app, int x, int y);

static gboolean on_motion(GtkWidget *w, GdkEventMotion *ev, AppUI *app) {
    GtkTextIter it;
    int x, y, offset = -1, code = -1;
    if (event_to_buffer(w, ev->window, ev->x, ev->y, &x, &y)) {
        if (w == app->view) {
            code = copy_button_at(app, x, y);
        }
        if (code < 0 && gtk_text_view_get_iter_at_location(GTK_TEXT_VIEW(w), &it, x, y) && is_link(app, &it)) {
            offset = gtk_text_iter_get_offset(&it);
        }
    }
    set_hover(app, w, offset, code);
    return FALSE;
}

static gboolean on_leave(GtkWidget *w, GdkEventCrossing *ev, AppUI *app) {
    (void)ev;
    if (app->hover_view == w) {
        set_hover(app, NULL, -1, -1);
    }
    return FALSE;
}

typedef struct {
    AppUI *app;
    guint generation;
    int box, offset;
} LinkClick;

/* Clicks are handled once the event is over: following a link replaces
 * the content, which destroys the box view the click happened in. */
static gboolean deliver_link_click(gpointer data) {
    LinkClick *c = data;
    if (c->generation == c->app->generation) {
        go_on_link_clicked(c->box, c->offset);
    }
    g_free(c);
    return G_SOURCE_REMOVE;
}

static gboolean on_link_event(GtkTextTag *tag, GObject *obj, GdkEvent *ev, GtkTextIter *it, AppUI *app) {
    (void)tag;
    if (ev->type == GDK_BUTTON_RELEASE && ev->button.button == 1 &&
        !gtk_text_buffer_get_has_selection(gtk_text_iter_get_buffer(it))) {
        LinkClick *c = g_new0(LinkClick, 1);
        *c = (LinkClick){app, app->generation, view_box(obj), gtk_text_iter_get_offset(it)};
        g_idle_add(deliver_link_click, c);
        return TRUE;
    }
    return FALSE;
}

/* ---------------------------------------------------------------------------
 * Tags and buffer content
 * ------------------------------------------------------------------------- */

void ui_define_tag(AppUI *app, const char *name, const UiTagStyle *st) {
    GtkTextTagTable *table = gtk_text_buffer_get_tag_table(app->buffer);
    GtkTextTag *tag = gtk_text_tag_table_lookup(table, name);
    gboolean created = tag == NULL;
    if (created) {
        tag = gtk_text_buffer_create_tag(app->buffer, name, NULL);
        if (strcmp(name, "link") == 0) {
            g_signal_connect(tag, "event", G_CALLBACK(on_link_event), app);
        }
    }
    g_object_set(tag,
                 "foreground", st->foreground, "foreground-set", st->foreground != NULL,
                 "background", st->background, "background-set", st->background != NULL,
                 "paragraph-background", st->paragraph_background,
                 "paragraph-background-set", st->paragraph_background != NULL,
                 "family", st->family, "family-set", st->family != NULL,
                 "weight", st->bold ? PANGO_WEIGHT_BOLD : PANGO_WEIGHT_NORMAL, "weight-set", st->bold,
                 "style", st->italic ? PANGO_STYLE_ITALIC : PANGO_STYLE_NORMAL, "style-set", st->italic,
                 "underline", st->underline ? PANGO_UNDERLINE_SINGLE : PANGO_UNDERLINE_NONE, "underline-set", st->underline,
                 "strikethrough", st->strike, "strikethrough-set", st->strike,
                 "scale", st->scale > 0 ? st->scale : 1.0, "scale-set", st->scale > 0,
                 "pixels-above-lines", st->pixels_above, "pixels-above-lines-set", st->pixels_above > 0,
                 "pixels-below-lines", st->pixels_below, "pixels-below-lines-set", st->pixels_below > 0,
                 "rise", st->rise, "rise-set", st->rise != 0,
                 "wrap-mode", GTK_WRAP_NONE, "wrap-mode-set", st->no_wrap,
                 NULL);
    if (st->tight) {
        g_object_set(tag, "pixels-above-lines", 0, "pixels-below-lines", 0, "pixels-inside-wrap", 0, NULL);
    }
    if (created) {
        raise_search_tags(app);
    }
}

/* Margin tags are generated by the renderer: "lm:<px>" and "ind:<px>". */
static GtkTextTag *lookup_or_make_tag(AppUI *app, const char *name) {
    GtkTextTagTable *table = gtk_text_buffer_get_tag_table(app->buffer);
    GtkTextTag *tag = gtk_text_tag_table_lookup(table, name);
    if (tag != NULL) {
        return tag;
    }
    char *end = NULL;
    if (strncmp(name, "lm:", 3) == 0) {
        long v = strtol(name + 3, &end, 10);
        if (*end == '\0' && v >= 0 && v < 100000) {
            tag = gtk_text_buffer_create_tag(app->buffer, name, "left-margin", (int)v, NULL);
        }
    } else if (strncmp(name, "ind:", 4) == 0) {
        long v = strtol(name + 4, &end, 10);
        if (*end == '\0' && v > -100000 && v < 100000) {
            tag = gtk_text_buffer_create_tag(app->buffer, name, "indent", (int)v, NULL);
        }
    }
    if (tag != NULL) {
        raise_search_tags(app);
    }
    return tag;
}

static void apply_tags(AppUI *app, GtkTextBuffer *buf, char **names, int nnames, const int *spans, int nspans) {
    GtkTextTag **tags = g_new0(GtkTextTag *, nnames > 0 ? nnames : 1);
    for (int i = 0; i < nnames; i++) {
        tags[i] = lookup_or_make_tag(app, names[i]);
    }
    for (int i = 0; i < nspans; i++) {
        int start = spans[3 * i], end = spans[3 * i + 1], idx = spans[3 * i + 2];
        if (idx < 0 || idx >= nnames || tags[idx] == NULL) {
            continue;
        }
        GtkTextIter s, e;
        gtk_text_buffer_get_iter_at_offset(buf, &s, start);
        gtk_text_buffer_get_iter_at_offset(buf, &e, end);
        gtk_text_buffer_apply_tag(buf, tags[idx], &s, &e);
    }
    g_free(tags);
}

static void destroy_child(GtkWidget *w, gpointer data) {
    (void)data;
    gtk_widget_destroy(w);
}

void ui_buffer_set(AppUI *app, const char *text) {
    search_clear(app);
    set_hover(app, NULL, -1, -1);
    app->pressed_code = app->copied_code = -1;
    if (app->copied_timer != 0) {
        g_source_remove(app->copied_timer);
        app->copied_timer = 0;
    }
    g_array_set_size(app->codes, 0);
    g_array_set_size(app->quotes, 0);
    app->generation++;
    if (app->layout_idle != 0) {
        g_source_remove(app->layout_idle);
        app->layout_idle = 0;
    }
    if (app->relayout_idle != 0) {
        g_source_remove(app->relayout_idle);
        app->relayout_idle = 0;
    }
    g_ptr_array_set_size(app->boxes, 0);
    gtk_container_foreach(GTK_CONTAINER(app->view), destroy_child, NULL);
    gtk_text_buffer_set_text(app->buffer, text, -1);
    /* set_text leaves the (invisible) cursor at the end, and GTK scrolls to
     * the cursor when the view is laid out again. */
    GtkTextIter start;
    gtk_text_buffer_get_start_iter(app->buffer, &start);
    gtk_text_buffer_place_cursor(app->buffer, &start);
}

void ui_buffer_apply_tags(AppUI *app, char **names, int nnames, const int *spans, int nspans) {
    apply_tags(app, app->buffer, names, nnames, spans, nspans);
    if (gtk_search_bar_get_search_mode(GTK_SEARCH_BAR(app->search_bar))) {
        search_run(app);
    }
}

/* ---------------------------------------------------------------------------
 * Boxes
 * ------------------------------------------------------------------------- */

/* The widget anchored in the main view for a box. It is as tall as the box,
 * but when that is more than SLICE_MIN_HEIGHT it gives the scrolled window
 * of the box only the part near the window, a slice, and scrolls the text
 * of the box to the same place. A text view that scrolls sideways draws
 * through a cache as large as its window, and cairo makes no image taller
 * than 32767 pixels (fewer on HiDPI screens): a block of a few thousand
 * lines could not be drawn, and with it the rest of the window.
 *
 * GtkTextView allocates its children again whenever it scrolls, relative to
 * the window that shows its visible part, so the slice follows the page. */
typedef struct {
    GtkBin parent;
    int top; /* where the slice starts in the box */
} MdSlice;

typedef struct {
    GtkBinClass parent_class;
} MdSliceClass;

GType md_slice_get_type(void);
G_DEFINE_TYPE(MdSlice, md_slice, GTK_TYPE_BIN)

static GtkWidget *slice_view(MdSlice *slice) {
    GtkWidget *scroll = gtk_bin_get_child(GTK_BIN(slice));
    return scroll != NULL ? gtk_bin_get_child(GTK_BIN(scroll)) : NULL;
}

/* Keeps the text of the box scrolled to the slice: GtkTextView moves it
 * when lines above change height, and when it scrolls to a position. */
static void slice_scroll_text(MdSlice *slice) {
    GtkWidget *view = slice_view(slice);
    if (view == NULL) {
        return;
    }
    GtkAdjustment *adj = gtk_scrollable_get_vadjustment(GTK_SCROLLABLE(view));
    if (adj != NULL && gtk_adjustment_get_value(adj) != slice->top) {
        gtk_adjustment_set_value(adj, slice->top);
    }
}

static GtkSizeRequestMode md_slice_get_request_mode(GtkWidget *widget) {
    (void)widget;
    return GTK_SIZE_REQUEST_CONSTANT_SIZE;
}

static void md_slice_get_preferred_width(GtkWidget *widget, int *minimum, int *natural) {
    GtkWidget *child = gtk_bin_get_child(GTK_BIN(widget));
    *minimum = *natural = 0;
    if (child != NULL && gtk_widget_get_visible(child)) {
        gtk_widget_get_preferred_width(child, minimum, natural);
    }
}

/* The height of the whole box: its scrolled window does not scroll
 * vertically, so it asks for all of its text. */
static void md_slice_get_preferred_height(GtkWidget *widget, int *minimum, int *natural) {
    GtkWidget *child = gtk_bin_get_child(GTK_BIN(widget));
    *minimum = *natural = 0;
    if (child != NULL && gtk_widget_get_visible(child)) {
        gtk_widget_get_preferred_height(child, minimum, natural);
    }
}

static void md_slice_size_allocate(GtkWidget *widget, GtkAllocation *alloc) {
    MdSlice *slice = (MdSlice *)widget;
    GtkWidget *child = gtk_bin_get_child(GTK_BIN(widget));
    gtk_widget_set_allocation(widget, alloc);
    if (child == NULL || !gtk_widget_get_visible(child)) {
        return;
    }
    GtkAllocation part = *alloc;
    int top = 0;
    if (alloc->height > SLICE_MIN_HEIGHT) {
        /* The allocation is relative to the window that shows the visible
         * part of the main view; before that window exists, the slice
         * starts at the top of the box. */
        GdkWindow *window = gtk_widget_get_parent_window(widget);
        int visible = window != NULL ? gdk_window_get_height(window) : 0;
        if (visible <= 1) {
            visible = SLICE_MIN_HEIGHT / 2;
        }
        part.height = MIN(alloc->height, visible + 2 * SLICE_MARGIN);
        top = CLAMP(-alloc->y - SLICE_MARGIN, 0, alloc->height - part.height);
        part.y += top;
    }
    /* Set first, so that the text view scrolls to the new place right away
     * if it adjusts its position while it gets its new size. */
    slice->top = top;
    /* The scrolled window asked for the whole height and gets the slice:
     * its text view shows the part it is scrolled to. */
    gtk_widget_size_allocate(child, &part);
    slice_scroll_text(slice);
}

static void md_slice_init(MdSlice *slice) { gtk_widget_set_has_window(GTK_WIDGET(slice), FALSE); }

static void md_slice_class_init(MdSliceClass *klass) {
    GtkWidgetClass *widget_class = GTK_WIDGET_CLASS(klass);
    widget_class->get_request_mode = md_slice_get_request_mode;
    widget_class->get_preferred_width = md_slice_get_preferred_width;
    widget_class->get_preferred_height = md_slice_get_preferred_height;
    widget_class->size_allocate = md_slice_size_allocate;
}

/* Makes the main view lay out the line of a box again: applying a tag that
 * affects sizes to the anchor invalidates that line. The main view does not
 * always do so by itself when the size of a box changes: it only looks at
 * boxes that still wait for their allocation when it gets its own, and a
 * box may have got its allocation before, when its line was drawn. */
static void relayout_anchor(AppUI *app, Box *bx) {
    GtkTextIter s, e;
    gtk_text_buffer_get_iter_at_child_anchor(app->buffer, &s, bx->anchor);
    e = s;
    gtk_text_iter_forward_char(&e);
    gtk_text_buffer_apply_tag(app->buffer, app->relayout_tag, &s, &e);
}

/* Sizes every box to the room left of its anchor in the main view, so the
 * main view never needs to scroll horizontally. */
static void layout_boxes(AppUI *app) {
    GtkTextView *tv = GTK_TEXT_VIEW(app->view);
    int width = gtk_widget_get_allocated_width(app->view);
    if (width <= 1) {
        return;
    }
    app->layout_width = width;
    int right = gtk_text_view_get_right_margin(tv);
    for (guint i = 0; i < app->boxes->len; i++) {
        Box *bx = get_box(app, (int)i);
        GtkTextIter at;
        GdkRectangle r;
        gtk_text_buffer_get_iter_at_child_anchor(app->buffer, &at, bx->anchor);
        gtk_text_view_get_iter_location(tv, &at, &r);
        /* The frame of a code block goes around its box. */
        int w = MAX(width - r.x - right - (bx->code ? 2 * CODE_BORDER : 1), MIN_BOX_WIDTH);
        if (w != bx->width) {
            bx->width = w;
            gtk_widget_set_size_request(bx->scroll, w, -1);
            /* Or the line may stay as wide as the box was, and the page
             * would scroll sideways after its window got narrower. */
            relayout_anchor(app, bx);
        }
    }
}

/* The Go side decides whether the new width changes which blocks are boxes
 * (and lays the document out again) or only resizes the boxes. */
static gboolean width_changed_idle(gpointer data) {
    AppUI *app = data;
    app->layout_idle = 0;
    go_on_view_width(gtk_widget_get_allocated_width(app->view));
    return G_SOURCE_REMOVE;
}

static void on_view_allocate(GtkWidget *w, GdkRectangle *alloc, AppUI *app) {
    (void)w;
    if (alloc->width != app->layout_width && app->layout_idle == 0) {
        app->layout_idle = g_idle_add_full(G_PRIORITY_HIGH_IDLE, width_changed_idle, app, NULL);
    }
}

void ui_layout_boxes(AppUI *app) { layout_boxes(app); }

int ui_view_width(AppUI *app) {
    int width = gtk_widget_get_allocated_width(app->view);
    if (width <= 1) {
        /* Not laid out yet: the window will get its default size. */
        int height;
        gtk_window_get_size(GTK_WINDOW(app->window), &width, &height);
    }
    return width;
}

static gboolean relayout_idle(gpointer data) {
    AppUI *app = data;
    app->relayout_idle = 0;
    for (guint i = 0; i < app->boxes->len; i++) {
        Box *bx = get_box(app, (int)i);
        if (bx->resized) {
            bx->resized = FALSE;
            relayout_anchor(app, bx);
        }
    }
    return G_SOURCE_REMOVE;
}

/* A box grows once its view has laid out its text, usually after the main
 * view placed the line of the box. GTK then allocates the box at its new
 * size but keeps the old height for its line, so the box would cover the
 * text below it: the line is laid out again. */
static void on_box_allocate(GtkWidget *w, GdkRectangle *alloc, Box *bx) {
    (void)w;
    if (alloc->height != bx->height) {
        bx->height = alloc->height;
        bx->resized = TRUE;
        if (bx->app->relayout_idle == 0) {
            bx->app->relayout_idle = g_idle_add_full(G_PRIORITY_HIGH_IDLE, relayout_idle, bx->app, NULL);
        }
    }
}

/* A mostly vertical scroll over a box scrolls the page, not the box: the
 * box only takes the horizontal part of the gesture. */
static gboolean on_box_scroll(GtkWidget *w, GdkEventScroll *ev, AppUI *app) {
    (void)w;
    (void)app;
    if (ev->direction == GDK_SCROLL_SMOOTH) {
        if (fabs(ev->delta_y) >= fabs(ev->delta_x)) {
            ev->delta_x = 0;
        } else {
            ev->delta_y = 0;
        }
    }
    return FALSE;
}

/* Vertical keyboard navigation belongs to the page even after a click in a
 * box gave it the focus; Left and Right scroll the box. */
static gboolean on_box_key(GtkWidget *w, GdkEventKey *ev, AppUI *app) {
    (void)w;
    switch (ev->keyval) {
    case GDK_KEY_Up:
    case GDK_KEY_Down:
    case GDK_KEY_KP_Up:
    case GDK_KEY_KP_Down:
    case GDK_KEY_Page_Up:
    case GDK_KEY_Page_Down:
    case GDK_KEY_KP_Page_Up:
    case GDK_KEY_KP_Page_Down:
    case GDK_KEY_Home:
    case GDK_KEY_End:
    case GDK_KEY_KP_Home:
    case GDK_KEY_KP_End:
    case GDK_KEY_space:
        gtk_widget_grab_focus(app->view);
        gtk_widget_event(app->view, (GdkEvent *)ev);
        return TRUE;
    }
    return FALSE;
}

void ui_buffer_add_box(AppUI *app, int offset, gboolean code, int gutter, const char *text, char **names,
                       int nnames, const int *spans, int nspans) {
    GtkTextIter at, end;
    gtk_text_buffer_get_iter_at_offset(app->buffer, &at, offset);
    if (gtk_text_iter_get_char(&at) != 0xFFFC) {
        g_warning("mdview: no box placeholder at offset %d", offset);
        return;
    }
    /* The anchor takes the place of the placeholder, so later offsets do
     * not move. */
    end = at;
    gtk_text_iter_forward_char(&end);
    gtk_text_buffer_delete(app->buffer, &at, &end);

    Box *bx = g_new0(Box, 1);
    bx->app = app;
    bx->code = code;
    bx->gutter = code ? MAX(gutter, 0) : 0;
    bx->anchor = gtk_text_buffer_create_child_anchor(app->buffer, &at);
    relayout_anchor(app, bx);
    bx->buffer = gtk_text_buffer_new(gtk_text_buffer_get_tag_table(app->buffer));
    gtk_text_buffer_set_text(bx->buffer, text, -1);
    apply_tags(app, bx->buffer, names, nnames, spans, nspans);

    bx->view = g_object_new(md_view_get_type(), "buffer", bx->buffer, NULL);
    ((MdView *)bx->view)->app = app;
    ((MdView *)bx->view)->box = bx;
    g_object_unref(bx->buffer);
    GtkTextView *tv = GTK_TEXT_VIEW(bx->view);
    gtk_text_view_set_editable(tv, FALSE);
    gtk_text_view_set_cursor_visible(tv, FALSE);
    gtk_text_view_set_wrap_mode(tv, GTK_WRAP_NONE);
    /* Room for the overlay scrollbar below the last line. */
    int top = code ? app->code_pad : 0, bottom = code ? 6 : 4;
    gtk_text_view_set_top_margin(tv, top);
    gtk_text_view_set_bottom_margin(tv, bottom);
    gtk_text_view_set_right_margin(tv, code ? 12 : 4);
    if (bx->gutter > CODE_BORDER) {
        /* The line numbers stay in place when the code scrolls sideways. */
        gtk_text_view_set_border_window_size(tv, GTK_TEXT_WINDOW_LEFT, bx->gutter - CODE_BORDER);
    }
    gtk_style_context_add_class(gtk_widget_get_style_context(bx->view), code ? "mdview-code" : "mdview-table");
    gtk_widget_add_events(bx->view, GDK_POINTER_MOTION_MASK | GDK_LEAVE_NOTIFY_MASK);
    g_signal_connect(bx->view, "motion-notify-event", G_CALLBACK(on_motion), app);
    g_signal_connect(bx->view, "leave-notify-event", G_CALLBACK(on_leave), app);
    g_signal_connect(bx->view, "key-press-event", G_CALLBACK(on_box_key), app);

    bx->scroll = gtk_scrolled_window_new(NULL, NULL);
    gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(bx->scroll), GTK_POLICY_AUTOMATIC, GTK_POLICY_NEVER);
    g_signal_connect(bx->scroll, "scroll-event", G_CALLBACK(on_box_scroll), app);
    gtk_container_add(GTK_CONTAINER(bx->scroll), bx->view);
    bx->holder = g_object_new(md_slice_get_type(), NULL);
    gtk_container_add(GTK_CONTAINER(bx->holder), bx->scroll);
    g_signal_connect(bx->holder, "size-allocate", G_CALLBACK(on_box_allocate), bx);
    g_signal_connect_object(gtk_scrolled_window_get_vadjustment(GTK_SCROLLED_WINDOW(bx->scroll)), "value-changed",
                            G_CALLBACK(slice_scroll_text), bx->holder, G_CONNECT_SWAPPED);
    if (code) {
        /* The box lies inside the frame that the main view draws: next to
         * its left side and above its rounded bottom corners. (The line of
         * the box has 2 more pixels below it, as every line.) */
        gtk_widget_set_margin_start(bx->holder, CODE_BORDER);
        gtk_widget_set_margin_bottom(bx->holder, CODE_RADIUS - 2);
    }
    bx->width = MAX(gtk_widget_get_allocated_width(app->view) - 2 * app->side_margin, MIN_BOX_WIDTH);
    /* Start at about the final height (all lines are monospace), so the
     * view lays out all its lines at once instead of growing in steps,
     * each of which makes the main view lay out the line of the box again. */
    int lines = 1;
    for (const char *c = text; *c; c++) {
        lines += *c == '\n';
    }
    int height = app->mono_line_height > 0 ? lines * app->mono_line_height + top + bottom : -1;
    gtk_widget_set_size_request(bx->scroll, bx->width, height);
    bx->height = height; /* the main view lays out the line at this height */

    g_ptr_array_add(app->boxes, bx);
    g_object_set_data(G_OBJECT(bx->view), "mdview-box", GINT_TO_POINTER((int)app->boxes->len));
    gtk_text_view_add_child_at_anchor(GTK_TEXT_VIEW(app->view), bx->holder, bx->anchor);
    gtk_widget_show_all(bx->holder);
}

int ui_top_offset(AppUI *app) {
    GdkRectangle rect;
    GtkTextIter it;
    gtk_text_view_get_visible_rect(GTK_TEXT_VIEW(app->view), &rect);
    gtk_text_view_get_iter_at_location(GTK_TEXT_VIEW(app->view), &it, rect.x, rect.y);
    return gtk_text_iter_get_offset(&it);
}

void ui_scroll_to_offset(AppUI *app, int offset) {
    if (offset <= 0) {
        /* The very top, including the top margin of the view. Setting an
         * unchanged value emits nothing, but GtkTextView only updates its
         * record of the first visible line on "value-changed"; a stale
         * record makes it scroll away from the top when boxes grow. */
        GtkAdjustment *adjustments[] = {gtk_scrollable_get_vadjustment(GTK_SCROLLABLE(app->view)),
                                        gtk_scrollable_get_hadjustment(GTK_SCROLLABLE(app->view))};
        for (int i = 0; i < 2; i++) {
            gtk_adjustment_set_value(adjustments[i], 0);
            g_signal_emit_by_name(adjustments[i], "value-changed");
        }
        return;
    }
    GtkTextIter it;
    gtk_text_buffer_get_iter_at_offset(app->buffer, &it, offset);
    scroll_to_iter(app, &it, 1.0, 0.0);
}

/* ---------------------------------------------------------------------------
 * Code blocks and block quotes: what the views draw around the text
 * ------------------------------------------------------------------------- */

static const char *const copy_labels[] = {"Copy", "Copied"};

static void clear_code(gpointer data) { g_free(((Code *)data)->label); }

void ui_buffer_add_code(AppUI *app, int header, int start, int end, int box, int gutter, const char *label) {
    Code c = {header, start, end, box >= 0 && box < (int)app->boxes->len ? box : -1, MAX(gutter, 0), g_strdup(label)};
    if (c.box < 0 && c.end <= c.start) {
        c.end = c.start + 1;
    }
    g_array_append_val(app->codes, c);
}

void ui_buffer_add_quote(AppUI *app, int start, int end, int x, int color) {
    Quote q = {start, end, x, CLAMP(color, 0, (int)G_N_ELEMENTS(app->quote_bars) - 1)};
    g_array_append_val(app->quotes, q);
}

/* Offset of (a character of) the last line of a code block. */
static int code_last(const Code *c) { return c->box >= 0 ? c->start : c->end - 1; }

/* Index of the first code block that does not end before an offset. */
static guint first_code_from(AppUI *app, int offset) {
    guint lo = 0, hi = app->codes->len;
    while (lo < hi) {
        guint mid = lo + (hi - lo) / 2;
        if (code_last(&g_array_index(app->codes, Code, mid)) < offset) {
            lo = mid + 1;
        } else {
            hi = mid;
        }
    }
    return lo;
}

/* Where the main view shows a code block, in buffer coordinates. */
typedef struct {
    int x0, x1; /* left and right edge of the frame */
    int y0, y1; /* top and bottom */
    int header; /* height of the header */
} CodeGeom;

static void code_geometry(AppUI *app, const Code *c, CodeGeom *g) {
    GtkTextView *tv = GTK_TEXT_VIEW(app->view);
    GtkTextIter it;
    GdkRectangle r;
    int y, height;
    gtk_text_buffer_get_iter_at_offset(app->buffer, &it, c->header);
    gtk_text_view_get_iter_location(tv, &it, &r);
    gtk_text_view_get_line_yrange(tv, &it, &g->y0, &g->header);
    g->x0 = r.x;
    GdkWindow *win = gtk_text_view_get_window(tv, GTK_TEXT_WINDOW_TEXT);
    int width = win != NULL ? gdk_window_get_width(win) : gtk_widget_get_allocated_width(app->view);
    g->x1 = MAX(width - gtk_text_view_get_right_margin(tv), g->x0 + 4 * CODE_RADIUS);
    gtk_text_buffer_get_iter_at_offset(app->buffer, &it, code_last(c));
    gtk_text_view_get_line_yrange(tv, &it, &y, &height);
    g->y1 = y + height;
}

/* Sizes of the parts of a copy button, from the height of its text. */
static int button_pad(int th) { return th * 2 / 5; }
static int button_icon(int th) { return th * 7 / 10; }
static int button_gap(int th) { return th * 3 / 10; }

/* The copy button, at the right of the header. It is as wide as its text,
 * which is longer just after it was used. */
static void copy_button_rect(AppUI *app, const CodeGeom *g, gboolean copied, GdkRectangle *r) {
    int th = app->button_text_height;
    int room = g->header - CODE_BORDER; /* above the line below the header */
    r->height = MIN(th + 2 * (th / 6), room - 2);
    r->width = 2 * button_pad(th) + button_icon(th) + button_gap(th) + app->button_text_width[copied ? 1 : 0];
    int inset = (room - r->height) / 2;
    r->x = g->x1 - CODE_BORDER - MAX(inset, th / 3) - r->width;
    r->y = g->y0 + inset;
}

/* Returns the index of the code block whose copy button is at a point of
 * the main view (in buffer coordinates), or -1. */
static int copy_button_at(AppUI *app, int x, int y) {
    if (app->codes->len == 0 || app->font_button == NULL) {
        return -1;
    }
    GtkTextIter it;
    gtk_text_view_get_line_at_y(GTK_TEXT_VIEW(app->view), &it, y, NULL);
    int offset = gtk_text_iter_get_offset(&it);
    guint i = first_code_from(app, offset);
    if (i >= app->codes->len || g_array_index(app->codes, Code, i).header != offset) {
        return -1;
    }
    CodeGeom g;
    GdkRectangle r;
    code_geometry(app, &g_array_index(app->codes, Code, i), &g);
    copy_button_rect(app, &g, app->copied_code == (int)i, &r);
    return x >= r.x && x < r.x + r.width && y >= r.y && y < r.y + r.height ? (int)i : -1;
}

static gboolean copied_timeout(gpointer data) {
    AppUI *app = data;
    app->copied_timer = 0;
    app->copied_code = -1;
    gtk_widget_queue_draw(app->view);
    return G_SOURCE_REMOVE;
}

/* A click on a copy button: the button goes down and comes up on it. The
 * text view does not get these events, so they neither start nor clear a
 * selection. */
static gboolean on_button(GtkWidget *w, GdkEventButton *ev, AppUI *app) {
    int x, y, code = -1;
    if (ev->button != 1) {
        return FALSE;
    }
    if (event_to_buffer(w, ev->window, ev->x, ev->y, &x, &y)) {
        code = copy_button_at(app, x, y);
    }
    if (ev->type == GDK_BUTTON_RELEASE) {
        int pressed = app->pressed_code;
        if (pressed < 0) {
            return FALSE;
        }
        app->pressed_code = -1;
        if (code == pressed) {
            go_on_copy_code(code);
            app->copied_code = code;
            if (app->copied_timer != 0) {
                g_source_remove(app->copied_timer);
            }
            app->copied_timer = g_timeout_add(COPIED_MS, copied_timeout, app);
        }
        gtk_widget_queue_draw(app->view);
        return TRUE;
    }
    if (code < 0) {
        return FALSE;
    }
    if (ev->type == GDK_BUTTON_PRESS) {
        app->pressed_code = code;
        gtk_widget_queue_draw(app->view);
    }
    return TRUE; /* also the second press of a double click */
}

static void rounded_rect(cairo_t *cr, double x, double y, double w, double h, double r) {
    r = MIN(r, MIN(w, h) / 2);
    cairo_new_sub_path(cr);
    cairo_arc(cr, x + w - r, y + r, r, -G_PI / 2, 0);
    cairo_arc(cr, x + w - r, y + h - r, r, 0, G_PI / 2);
    cairo_arc(cr, x + r, y + h - r, r, G_PI / 2, G_PI);
    cairo_arc(cr, x + r, y + r, r, G_PI, 3 * G_PI / 2);
    cairo_close_path(cr);
}

/* The icons of the copy button are drawn rather than loaded, on a grid of
 * 16 x 16: two sheets of paper, and a check mark. */
static void begin_icon(cairo_t *cr, double x, double y, double size) {
    cairo_save(cr);
    cairo_translate(cr, x, y);
    cairo_scale(cr, size / 16, size / 16);
    cairo_set_line_width(cr, 1.5);
    cairo_set_line_cap(cr, CAIRO_LINE_CAP_ROUND);
    cairo_set_line_join(cr, CAIRO_LINE_JOIN_ROUND);
}

static void draw_copy_icon(cairo_t *cr, double x, double y, double size) {
    begin_icon(cr, x, y, size);
    rounded_rect(cr, 5.75, 0.75, 9.5, 9.5, 1.25);
    cairo_move_to(cr, 3.25, 5.75); /* the sheet behind: what shows of it */
    cairo_line_to(cr, 2, 5.75);
    cairo_arc_negative(cr, 2, 7, 1.25, -G_PI / 2, -G_PI);
    cairo_arc_negative(cr, 2, 14, 1.25, G_PI, G_PI / 2);
    cairo_arc_negative(cr, 9, 14, 1.25, G_PI / 2, 0);
    cairo_line_to(cr, 10.25, 12.75);
    cairo_stroke(cr);
    cairo_restore(cr);
}

static void draw_check_icon(cairo_t *cr, double x, double y, double size) {
    begin_icon(cr, x, y, size);
    cairo_set_line_width(cr, 1.75);
    cairo_move_to(cr, 2.75, 8.5);
    cairo_line_to(cr, 6, 11.75);
    cairo_line_to(cr, 13.25, 4.5);
    cairo_stroke(cr);
    cairo_restore(cr);
}

static void draw_copy_button(AppUI *app, cairo_t *cr, const CodeGeom *g, int index) {
    gboolean copied = app->copied_code == index;
    gboolean active = app->hover_code == index || app->pressed_code == index;
    GdkRectangle r;
    copy_button_rect(app, g, copied, &r);
    if (active) {
        rounded_rect(cr, r.x, r.y, r.width, r.height, 4);
        gdk_cairo_set_source_rgba(cr, &app->button_hover_bg);
        cairo_fill(cr);
    }
    gdk_cairo_set_source_rgba(cr, copied ? &app->success : active ? &app->button_hover_fg : &app->code_label);
    int th = app->button_text_height, icon = button_icon(th);
    double x = r.x + button_pad(th), y = r.y + (r.height - icon) / 2.0;
    if (copied) {
        draw_check_icon(cr, x, y, icon);
    } else {
        draw_copy_icon(cr, x, y, icon);
    }
    PangoLayout *layout = gtk_widget_create_pango_layout(app->view, copy_labels[copied ? 1 : 0]);
    pango_layout_set_font_description(layout, app->font_button);
    cairo_move_to(cr, x + icon + button_gap(th), r.y + (r.height - th) / 2);
    pango_cairo_show_layout(cr, layout);
    g_object_unref(layout);
}

/* The language of a code block, at the left of the header and no further
 * than right. */
static void draw_code_label(AppUI *app, cairo_t *cr, const Code *c, const CodeGeom *g, int right) {
    int x = g->x0 + CODE_BORDER + app->mono_width, w, h;
    if (right <= x) {
        return;
    }
    PangoLayout *layout = gtk_widget_create_pango_layout(app->view, c->label);
    pango_layout_set_font_description(layout, app->font_label);
    PangoAttrList *attrs = pango_attr_list_new();
    pango_attr_list_insert(attrs, pango_attr_letter_spacing_new(PANGO_SCALE / 2));
    pango_layout_set_attributes(layout, attrs);
    pango_attr_list_unref(attrs);
    pango_layout_set_width(layout, (right - x) * PANGO_SCALE);
    pango_layout_set_ellipsize(layout, PANGO_ELLIPSIZE_END);
    pango_layout_get_pixel_size(layout, &w, &h);
    cairo_move_to(cr, x, g->y0 + (g->header - CODE_BORDER - h) / 2);
    gdk_cairo_set_source_rgba(cr, &app->code_label);
    pango_cairo_show_layout(cr, layout);
    g_object_unref(layout);
}

/* Numbers the lines of a view from the one at offset start (line 1) up to
 * offset end (-1: all of them), as far as they lie between top and bottom
 * (in buffer coordinates). The numbers end at x = right; dy is added to the
 * buffer coordinates of the lines to get where to draw. */
static void draw_line_numbers(AppUI *app, GtkTextView *tv, cairo_t *cr, int top, int bottom, int start, int end,
                              int right, int dy) {
    GtkTextBuffer *buf = gtk_text_view_get_buffer(tv);
    GtkTextIter it, stop, at;
    gtk_text_buffer_get_iter_at_offset(buf, &it, start);
    gtk_text_buffer_get_iter_at_offset(buf, &stop, end);
    int first = gtk_text_iter_get_line(&it);
    gtk_text_view_get_line_at_y(tv, &at, top, NULL);
    if (gtk_text_iter_compare(&at, &it) > 0) {
        it = at;
    }
    PangoLayout *layout = gtk_widget_create_pango_layout(GTK_WIDGET(tv), NULL);
    pango_layout_set_font_description(layout, app->font_mono);
    gdk_cairo_set_source_rgba(cr, &app->line_number);
    while (end < 0 || gtk_text_iter_compare(&it, &stop) < 0) {
        GdkRectangle r;
        char number[16];
        int w, h, line = gtk_text_iter_get_line(&it);
        gtk_text_view_get_iter_location(tv, &it, &r);
        if (r.y > bottom) {
            break;
        }
        g_snprintf(number, sizeof(number), "%d", line - first + 1);
        pango_layout_set_text(layout, number, -1);
        pango_layout_get_pixel_size(layout, &w, &h);
        cairo_move_to(cr, right - w, r.y + dy + (r.height - h) / 2);
        pango_cairo_show_layout(cr, layout);
        gtk_text_iter_forward_line(&it);
        if (gtk_text_iter_get_line(&it) == line) {
            break; /* that was the last line of the buffer */
        }
    }
    g_object_unref(layout);
}

/* The part of a code block that a clip rectangle can show: frames are not
 * drawn any higher than needed, their lines may be far away. */
static gboolean clip_code(const CodeGeom *g, const GdkRectangle *clip, int *top, int *bottom) {
    *top = MAX(g->y0, clip->y - 4 * CODE_RADIUS);
    *bottom = MIN(g->y1, clip->y + clip->height + 4 * CODE_RADIUS);
    return *bottom > *top;
}

/* Below the text: the background of a code block. */
static void draw_code_below(AppUI *app, cairo_t *cr, const GdkRectangle *clip, int index) {
    CodeGeom g;
    int top, bottom;
    code_geometry(app, &g_array_index(app->codes, Code, index), &g);
    if (!clip_code(&g, clip, &top, &bottom)) {
        return;
    }
    rounded_rect(cr, g.x0, top, g.x1 - g.x0, bottom - top, CODE_RADIUS);
    gdk_cairo_set_source_rgba(cr, &app->code_bg);
    cairo_fill(cr);
}

/* Above the text: the header, the line numbers and the frame. */
static void draw_code_above(AppUI *app, cairo_t *cr, const GdkRectangle *clip, int index) {
    const Code *c = &g_array_index(app->codes, Code, index);
    CodeGeom g;
    int top, bottom;
    code_geometry(app, c, &g);
    if (!clip_code(&g, clip, &top, &bottom)) {
        return;
    }
    int width = g.x1 - g.x0, body = g.y0 + g.header;

    if (body > clip->y) {
        /* The header is opaque: it hides the selection of its (empty) line. */
        GdkRectangle button;
        cairo_save(cr);
        rounded_rect(cr, g.x0, g.y0, width, g.header + CODE_RADIUS, CODE_RADIUS);
        cairo_clip(cr);
        cairo_rectangle(cr, g.x0, g.y0, width, g.header);
        gdk_cairo_set_source_rgba(cr, &app->code_header_bg);
        cairo_fill(cr);
        cairo_rectangle(cr, g.x0, body - CODE_BORDER, width, CODE_BORDER);
        gdk_cairo_set_source_rgba(cr, &app->code_border);
        cairo_fill(cr);
        cairo_restore(cr);
        copy_button_rect(app, &g, app->copied_code == index, &button);
        draw_code_label(app, cr, c, &g, button.x - app->mono_width);
        draw_copy_button(app, cr, &g, index);
    }

    /* Line numbers, and a line between them and the code. The numbers of a
     * box are drawn by its own view; below it there is some of the line. */
    int text = g.x0 + c->gutter;
    if (c->gutter > app->mono_width && bottom > MAX(body, top)) {
        cairo_rectangle(cr, text - app->mono_width, MAX(body, top), CODE_BORDER, bottom - MAX(body, top));
        gdk_cairo_set_source_rgba(cr, &app->code_border);
        cairo_fill(cr);
    }
    if (c->box < 0) {
        draw_line_numbers(app, GTK_TEXT_VIEW(app->view), cr, clip->y, clip->y + clip->height, c->start, c->end,
                          text - 2 * app->mono_width, 0);
    }

    rounded_rect(cr, g.x0 + CODE_BORDER / 2.0, top + CODE_BORDER / 2.0, width - CODE_BORDER, bottom - top - CODE_BORDER,
                 CODE_RADIUS - CODE_BORDER / 2.0);
    cairo_set_line_width(cr, CODE_BORDER);
    gdk_cairo_set_source_rgba(cr, &app->code_border);
    cairo_stroke(cr);
}

/* The bars of the block quotes that have lines between the offsets first
 * and last. */
static void draw_quotes(AppUI *app, cairo_t *cr, const GdkRectangle *clip, int first, int last) {
    GtkTextView *tv = GTK_TEXT_VIEW(app->view);
    int width = MAX(app->mono_width / 3, 3);
    for (guint i = 0; i < app->quotes->len; i++) {
        const Quote *q = &g_array_index(app->quotes, Quote, i);
        if (q->start > last) {
            break;
        }
        if (q->end <= first) {
            continue;
        }
        GtkTextIter it;
        int top, bottom, height;
        gtk_text_buffer_get_iter_at_offset(app->buffer, &it, q->start);
        gtk_text_view_get_line_yrange(tv, &it, &top, &height);
        gtk_text_buffer_get_iter_at_offset(app->buffer, &it, q->end - 1);
        gtk_text_view_get_line_yrange(tv, &it, &bottom, &height);
        top = MAX(top, clip->y - width);
        bottom = MIN(bottom + height, clip->y + clip->height + width);
        if (bottom > top) {
            rounded_rect(cr, q->x, top, width, bottom - top, width / 2.0);
            gdk_cairo_set_source_rgba(cr, &app->quote_bars[q->color]);
            cairo_fill(cr);
        }
    }
}

G_DEFINE_TYPE(MdView, md_view, GTK_TYPE_TEXT_VIEW)

/* The main view draws below and above its text, in buffer coordinates. */
static void md_view_draw_layer(GtkTextView *tv, GtkTextViewLayer layer, cairo_t *cr) {
    AppUI *app = ((MdView *)tv)->app;
    gboolean below = layer == GTK_TEXT_VIEW_LAYER_BELOW_TEXT;
    GdkRectangle clip;
    if (app == NULL || ((MdView *)tv)->box != NULL || app->font_mono == NULL ||
        (!below && layer != GTK_TEXT_VIEW_LAYER_ABOVE_TEXT) || (app->codes->len == 0 && app->quotes->len == 0) ||
        !gdk_cairo_get_clip_rectangle(cr, &clip)) {
        return;
    }
    GtkTextIter it;
    gtk_text_view_get_line_at_y(tv, &it, clip.y, NULL);
    int first = gtk_text_iter_get_offset(&it);
    gtk_text_view_get_line_at_y(tv, &it, clip.y + clip.height, NULL);
    int last = gtk_text_iter_get_offset(&it);
    cairo_save(cr);
    if (below) {
        draw_quotes(app, cr, &clip, first, last);
    }
    for (guint i = first_code_from(app, first); i < app->codes->len; i++) {
        if (g_array_index(app->codes, Code, i).header > last) {
            break;
        }
        if (below) {
            draw_code_below(app, cr, &clip, (int)i);
        } else {
            draw_code_above(app, cr, &clip, (int)i);
        }
    }
    cairo_restore(cr);
}

/* The view of a code box numbers its lines in the window left of the text. */
static gboolean md_view_draw(GtkWidget *widget, cairo_t *cr) {
    gboolean stop = GTK_WIDGET_CLASS(md_view_parent_class)->draw(widget, cr);
    MdView *view = (MdView *)widget;
    GtkTextView *tv = GTK_TEXT_VIEW(widget);
    GdkWindow *left = gtk_text_view_get_window(tv, GTK_TEXT_WINDOW_LEFT);
    GdkRectangle clip;
    if (view->box == NULL || view->app->font_mono == NULL || left == NULL || !gtk_cairo_should_draw_window(cr, left)) {
        return stop;
    }
    AppUI *app = view->app;
    cairo_save(cr);
    gtk_cairo_transform_to_window(cr, widget, left);
    if (gdk_cairo_get_clip_rectangle(cr, &clip)) {
        int width = gdk_window_get_width(left), top, bottom;
        gtk_text_view_window_to_buffer_coords(tv, GTK_TEXT_WINDOW_LEFT, 0, clip.y, NULL, &top);
        gtk_text_view_window_to_buffer_coords(tv, GTK_TEXT_WINDOW_LEFT, 0, clip.y + clip.height, NULL, &bottom);
        cairo_rectangle(cr, width - app->mono_width, clip.y, CODE_BORDER, clip.height);
        gdk_cairo_set_source_rgba(cr, &app->code_border);
        cairo_fill(cr);
        draw_line_numbers(app, tv, cr, top, bottom, 0, -1, width - 2 * app->mono_width, clip.y - top);
    }
    cairo_restore(cr);
    return stop;
}

static void md_view_class_init(MdViewClass *klass) {
    GTK_TEXT_VIEW_CLASS(klass)->draw_layer = md_view_draw_layer;
    GTK_WIDGET_CLASS(klass)->draw = md_view_draw;
}

static void md_view_init(MdView *view) { (void)view; }

/* ---------------------------------------------------------------------------
 * Window chrome
 * ------------------------------------------------------------------------- */

void ui_set_title(AppUI *app, const char *title, const char *subtitle) {
    gtk_header_bar_set_title(GTK_HEADER_BAR(app->header), title);
    gtk_header_bar_set_subtitle(GTK_HEADER_BAR(app->header), subtitle);
    gtk_window_set_title(GTK_WINDOW(app->window), title);
}

void ui_set_nav_buttons(AppUI *app, gboolean back, gboolean forward) {
    gtk_widget_set_sensitive(app->btn_back, back);
    gtk_widget_set_sensitive(app->btn_fwd, forward);
}

void ui_set_status(AppUI *app, const char *file, const char *meta, const char *security) {
    if (file != NULL) {
        gtk_label_set_text(GTK_LABEL(app->status_file), file);
    }
    if (meta != NULL) {
        gtk_label_set_text(GTK_LABEL(app->status_meta), meta);
    }
    if (security != NULL) {
        gtk_label_set_text(GTK_LABEL(app->status_security), security);
        gtk_widget_set_tooltip_text(app->btn_security, security);
    }
}

void ui_set_auto_reload(AppUI *app, gboolean active) {
    GtkStyleContext *ctx = gtk_widget_get_style_context(app->btn_auto_reload);
    if (active) {
        gtk_style_context_add_class(ctx, "suggested-action");
        gtk_widget_set_tooltip_text(app->btn_auto_reload, "Auto-reload is on (Ctrl+Shift+R)");
    } else {
        gtk_style_context_remove_class(ctx, "suggested-action");
        gtk_widget_set_tooltip_text(app->btn_auto_reload, "Reload automatically when the file changes (Ctrl+Shift+R)");
    }
}

static void parse_color(GdkRGBA *color, const char *spec) {
    if (spec == NULL || !gdk_rgba_parse(color, spec)) {
        *color = (GdkRGBA){0.5, 0.5, 0.5, 1.0};
    }
}

void ui_set_theme(AppUI *app, const char *css, gboolean dark, const char *search_bg, const char *search_fg,
                  const char *active_bg, const char *active_fg, const UiStyle *style) {
    gtk_css_provider_load_from_data(app->css, css, -1, NULL);
    g_object_set(gtk_settings_get_default(), "gtk-application-prefer-dark-theme", dark, NULL);
    g_object_set(app->search_tag, "background", search_bg, "foreground", search_fg, NULL);
    g_object_set(app->search_active_tag, "background", active_bg, "foreground", active_fg, NULL);
    parse_color(&app->code_bg, style->code_bg);
    parse_color(&app->code_header_bg, style->code_header_bg);
    parse_color(&app->code_border, style->code_border);
    parse_color(&app->code_label, style->code_label);
    parse_color(&app->line_number, style->line_number);
    parse_color(&app->button_hover_bg, style->button_hover_bg);
    parse_color(&app->button_hover_fg, style->button_hover_fg);
    parse_color(&app->success, style->success);
    for (guint i = 0; i < G_N_ELEMENTS(app->quote_bars); i++) {
        parse_color(&app->quote_bars[i], style->quote_bars[i]);
    }
    app->code_pad = MAX(style->code_pad, 0);
    gtk_widget_queue_draw(app->view);
}

static PangoFontDescription *derive_font(const PangoFontDescription *base, const char *family, double scale) {
    PangoFontDescription *desc = pango_font_description_copy(base);
    if (family != NULL) {
        pango_font_description_set_family(desc, family);
    }
    int size = (int)(pango_font_description_get_size(desc) * scale);
    if (pango_font_description_get_size_is_absolute(desc)) {
        pango_font_description_set_absolute_size(desc, size);
    } else {
        pango_font_description_set_size(desc, size);
    }
    return desc;
}

/* Measures the monospace font of the view and sets up the fonts of what the
 * views draw. The line height is also used to estimate the height of boxes. */
int ui_monospace_width(AppUI *app) {
    PangoFontDescription *base = NULL;
    gtk_style_context_get(gtk_widget_get_style_context(app->view), GTK_STATE_FLAG_NORMAL, "font", &base, NULL);
    if (base == NULL) {
        return 0;
    }
    g_clear_pointer(&app->font_mono, pango_font_description_free);
    g_clear_pointer(&app->font_label, pango_font_description_free);
    g_clear_pointer(&app->font_button, pango_font_description_free);
    app->font_mono = derive_font(base, "monospace", 1.0);
    app->font_label = derive_font(base, NULL, 0.8);
    pango_font_description_set_weight(app->font_label, PANGO_WEIGHT_BOLD);
    app->font_button = derive_font(base, NULL, 0.85);
    pango_font_description_free(base);

    PangoLayout *layout = gtk_widget_create_pango_layout(app->view, "0000000000");
    pango_layout_set_font_description(layout, app->font_mono);
    int w = 0, h = 0;
    pango_layout_get_pixel_size(layout, &w, &h);
    app->mono_width = w / 10;
    app->mono_line_height = h;
    pango_layout_set_font_description(layout, app->font_button);
    for (int i = 0; i < 2; i++) {
        pango_layout_set_text(layout, copy_labels[i], -1);
        pango_layout_get_pixel_size(layout, &app->button_text_width[i], &app->button_text_height);
    }
    g_object_unref(layout);
    return app->mono_width;
}

/* The height of a line of monospace text, measured by ui_monospace_width. */
int ui_line_height(AppUI *app) { return app->mono_line_height; }

/* Table of contents */
void ui_toc_clear(AppUI *app) {
    gtk_container_foreach(GTK_CONTAINER(app->toc_list), destroy_child, NULL);
}

void ui_toc_add(AppUI *app, int level, const char *title, int offset) {
    GtkWidget *row = gtk_list_box_row_new();
    GtkWidget *label = gtk_label_new(title);
    gtk_label_set_xalign(GTK_LABEL(label), 0.0);
    gtk_label_set_ellipsize(GTK_LABEL(label), PANGO_ELLIPSIZE_END);
    gtk_widget_set_margin_start(label, 8 + (level - 1) * 16);
    gtk_widget_set_margin_end(label, 8);
    gtk_widget_set_margin_top(label, 4);
    gtk_widget_set_margin_bottom(label, 4);
    if (level == 1) {
        gtk_style_context_add_class(gtk_widget_get_style_context(label), "heading");
    }
    gtk_container_add(GTK_CONTAINER(row), label);
    g_object_set_data(G_OBJECT(row), "offset", GINT_TO_POINTER(offset));
    gtk_widget_set_sensitive(row, offset >= 0);
    gtk_widget_show_all(row);
    gtk_list_box_insert(GTK_LIST_BOX(app->toc_list), row, -1);
}

static void on_toc_row(GtkListBox *box, GtkListBoxRow *row, AppUI *app) {
    (void)box;
    int offset = GPOINTER_TO_INT(g_object_get_data(G_OBJECT(row), "offset"));
    gtk_popover_popdown(GTK_POPOVER(app->toc_popover));
    if (offset >= 0) {
        ui_scroll_to_offset(app, offset);
    }
}

void ui_toggle_toc(AppUI *app) {
    if (gtk_widget_get_visible(app->toc_popover)) {
        gtk_popover_popdown(GTK_POPOVER(app->toc_popover));
    } else {
        gtk_popover_popup(GTK_POPOVER(app->toc_popover));
    }
}

/* File monitoring (GFileMonitor, debounced) */
static gboolean on_reload_timeout(gpointer data) {
    AppUI *app = data;
    app->reload_timer = 0;
    go_on_file_changed();
    return G_SOURCE_REMOVE;
}

static void on_file_event(GFileMonitor *m, GFile *f, GFile *other, GFileMonitorEvent ev, AppUI *app) {
    (void)m;
    (void)f;
    (void)other;
    if (ev == G_FILE_MONITOR_EVENT_ATTRIBUTE_CHANGED || ev == G_FILE_MONITOR_EVENT_PRE_UNMOUNT ||
        ev == G_FILE_MONITOR_EVENT_UNMOUNTED) {
        return;
    }
    if (app->reload_timer != 0) {
        g_source_remove(app->reload_timer);
    }
    app->reload_timer = g_timeout_add(200, on_reload_timeout, app); /* editors write in several steps */
}

void ui_watch_file(AppUI *app, const char *path) {
    if (app->reload_timer != 0) {
        g_source_remove(app->reload_timer);
        app->reload_timer = 0;
    }
    if (app->monitor != NULL) {
        g_file_monitor_cancel(app->monitor);
        g_object_unref(app->monitor);
        app->monitor = NULL;
    }
    if (path == NULL) {
        return;
    }
    GFile *file = g_file_new_for_path(path);
    app->monitor = g_file_monitor_file(file, G_FILE_MONITOR_WATCH_MOVES, NULL, NULL);
    g_object_unref(file);
    if (app->monitor != NULL) {
        g_signal_connect(app->monitor, "changed", G_CALLBACK(on_file_event), app);
    }
}

void ui_copy_text(AppUI *app, const char *text) {
    GtkClipboard *clip = gtk_widget_get_clipboard(app->window, GDK_SELECTION_CLIPBOARD);
    gtk_clipboard_set_text(clip, text, -1);
    gtk_clipboard_store(clip);
}

/* ---------------------------------------------------------------------------
 * Dialogs
 * ------------------------------------------------------------------------- */

static void add_filter(GtkFileChooser *chooser, const char *name, const char *const *patterns) {
    GtkFileFilter *f = gtk_file_filter_new();
    gtk_file_filter_set_name(f, name);
    for (; *patterns; patterns++) {
        gtk_file_filter_add_pattern(f, *patterns);
    }
    gtk_file_chooser_add_filter(chooser, f);
}

void ui_show_open_dialog(AppUI *app) {
    GtkWidget *d = gtk_file_chooser_dialog_new("Open Markdown File", GTK_WINDOW(app->window), GTK_FILE_CHOOSER_ACTION_OPEN,
                                               "_Cancel", GTK_RESPONSE_CANCEL, "_Open", GTK_RESPONSE_ACCEPT, NULL);
    static const char *const md[] = {"*.md", "*.markdown", "*.mdown", "*.mkd", "*.mkdn", "*.MD", NULL};
    static const char *const txt[] = {"*.txt", NULL};
    static const char *const all[] = {"*", NULL};
    add_filter(GTK_FILE_CHOOSER(d), "Markdown files", md);
    add_filter(GTK_FILE_CHOOSER(d), "Text files", txt);
    add_filter(GTK_FILE_CHOOSER(d), "All files", all);
    gtk_file_chooser_set_create_folders(GTK_FILE_CHOOSER(d), FALSE);
    if (gtk_dialog_run(GTK_DIALOG(d)) == GTK_RESPONSE_ACCEPT) {
        char *name = gtk_file_chooser_get_filename(GTK_FILE_CHOOSER(d));
        gtk_widget_destroy(d);
        if (name != NULL) {
            go_on_file_selected(name);
            g_free(name);
        }
        return;
    }
    gtk_widget_destroy(d);
}

gboolean ui_confirm_link(AppUI *app, const char *url, const char *host) {
    GtkWidget *d = gtk_message_dialog_new(GTK_WINDOW(app->window), GTK_DIALOG_MODAL | GTK_DIALOG_DESTROY_WITH_PARENT,
                                          GTK_MESSAGE_QUESTION, GTK_BUTTONS_NONE, "Open this link in your browser?");
    if (host != NULL && *host != '\0') {
        gtk_message_dialog_format_secondary_text(GTK_MESSAGE_DIALOG(d), "Website: %s\n\nFull address:\n%s", host, url);
    } else {
        gtk_message_dialog_format_secondary_text(GTK_MESSAGE_DIALOG(d), "Address:\n%s", url);
    }
    gtk_dialog_add_buttons(GTK_DIALOG(d), "_Cancel", GTK_RESPONSE_CANCEL, "_Open Link", GTK_RESPONSE_ACCEPT, NULL);
    gtk_dialog_set_default_response(GTK_DIALOG(d), GTK_RESPONSE_CANCEL);
    int res = gtk_dialog_run(GTK_DIALOG(d));
    gtk_widget_destroy(d);
    return res == GTK_RESPONSE_ACCEPT;
}

void ui_show_message(AppUI *app, gboolean error, const char *title, const char *text) {
    GtkWidget *d = gtk_message_dialog_new(GTK_WINDOW(app->window), GTK_DIALOG_MODAL | GTK_DIALOG_DESTROY_WITH_PARENT,
                                          error ? GTK_MESSAGE_ERROR : GTK_MESSAGE_INFO, GTK_BUTTONS_CLOSE, "%s", title);
    gtk_message_dialog_format_secondary_text(GTK_MESSAGE_DIALOG(d), "%s", text);
    gtk_dialog_run(GTK_DIALOG(d));
    gtk_widget_destroy(d);
}

/* ---------------------------------------------------------------------------
 * Input
 * ------------------------------------------------------------------------- */

static void toggle_fullscreen(AppUI *app) {
    if (app->fullscreen) {
        gtk_window_unfullscreen(GTK_WINDOW(app->window));
    } else {
        gtk_window_fullscreen(GTK_WINDOW(app->window));
    }
}

static gboolean on_window_state(GtkWidget *w, GdkEventWindowState *ev, AppUI *app) {
    (void)w;
    app->fullscreen = (ev->new_window_state & GDK_WINDOW_STATE_FULLSCREEN) != 0;
    return FALSE;
}

static gboolean on_key(GtkWidget *w, GdkEventKey *ev, AppUI *app) {
    (void)w;
    guint mods = ev->state & gtk_accelerator_get_default_mod_mask();
    guint key = gdk_keyval_to_lower(ev->keyval);
    if (mods == (GDK_CONTROL_MASK | GDK_SHIFT_MASK)) {
        switch (key) {
        case GDK_KEY_r: go_on_toggle_auto_reload(); return TRUE;
        case GDK_KEY_c: go_on_copy_markdown(); return TRUE;
        case GDK_KEY_plus: go_on_zoom(1); return TRUE;
        }
    }
    if (mods == GDK_CONTROL_MASK) {
        switch (key) {
        case GDK_KEY_q:
        case GDK_KEY_w: go_on_quit(); return TRUE;
        case GDK_KEY_o: ui_show_open_dialog(app); return TRUE;
        case GDK_KEY_r: go_on_reload(); return TRUE;
        case GDK_KEY_t: ui_toggle_toc(app); return TRUE;
        case GDK_KEY_f: toggle_search(app); return TRUE;
        case GDK_KEY_plus:
        case GDK_KEY_equal:
        case GDK_KEY_KP_Add: go_on_zoom(1); return TRUE;
        case GDK_KEY_minus:
        case GDK_KEY_KP_Subtract: go_on_zoom(-1); return TRUE;
        case GDK_KEY_0:
        case GDK_KEY_KP_0: go_on_zoom(0); return TRUE;
        }
    }
    if (mods == GDK_MOD1_MASK) {
        switch (ev->keyval) {
        case GDK_KEY_Left: go_on_back(); return TRUE;
        case GDK_KEY_Right: go_on_forward(); return TRUE;
        }
    }
    if (mods == 0) {
        switch (ev->keyval) {
        case GDK_KEY_F5: go_on_reload(); return TRUE;
        case GDK_KEY_F11: toggle_fullscreen(app); return TRUE;
        case GDK_KEY_Escape:
            if (gtk_search_bar_get_search_mode(GTK_SEARCH_BAR(app->search_bar))) {
                gtk_search_bar_set_search_mode(GTK_SEARCH_BAR(app->search_bar), FALSE);
                return TRUE;
            }
            if (app->fullscreen) {
                toggle_fullscreen(app);
                return TRUE;
            }
            break;
        }
    }
    /* Type to search. */
    if ((mods == 0 || mods == GDK_SHIFT_MASK) && !gtk_widget_has_focus(app->search_entry)) {
        return gtk_search_bar_handle_event(GTK_SEARCH_BAR(app->search_bar), (GdkEvent *)ev);
    }
    return FALSE;
}

static gboolean on_delete(GtkWidget *w, GdkEvent *ev, gpointer data) {
    (void)w;
    (void)ev;
    (void)data;
    go_on_quit();
    return TRUE;
}

static void on_drag_data(GtkWidget *w, GdkDragContext *ctx, int x, int y, GtkSelectionData *data, guint info,
                         guint time, gpointer user) {
    (void)w;
    (void)x;
    (void)y;
    (void)info;
    (void)user;
    gchar **uris = gtk_selection_data_get_uris(data);
    gboolean ok = FALSE;
    if (uris != NULL && uris[0] != NULL) {
        gchar *path = g_filename_from_uri(uris[0], NULL, NULL);
        if (path != NULL) {
            go_on_file_selected(path);
            g_free(path);
            ok = TRUE;
        }
    }
    g_strfreev(uris);
    gtk_drag_finish(ctx, ok, FALSE, time);
}

static void on_fullscreen_item(AppUI *app) { toggle_fullscreen(app); }
static void on_toc_button(AppUI *app) { ui_toggle_toc(app); }
static void on_search_button(AppUI *app) { toggle_search(app); }
static void on_open_button(AppUI *app) { ui_show_open_dialog(app); }
static void cb_reload(gpointer d) { (void)d; go_on_reload(); }
static void cb_back(gpointer d) { (void)d; go_on_back(); }
static void cb_forward(gpointer d) { (void)d; go_on_forward(); }
static void cb_auto_reload(gpointer d) { (void)d; go_on_toggle_auto_reload(); }
static void cb_zoom_in(gpointer d) { (void)d; go_on_zoom(1); }
static void cb_zoom_out(gpointer d) { (void)d; go_on_zoom(-1); }
static void cb_theme(gpointer d) { (void)d; go_on_toggle_theme(); }
static void cb_security(gpointer d) { (void)d; go_on_security_info(); }
static void cb_copy(gpointer d) { (void)d; go_on_copy_markdown(); }

static void menu_item(GtkWidget *menu, const char *label, GCallback cb, gpointer data) {
    GtkWidget *item = gtk_menu_item_new_with_mnemonic(label);
    g_signal_connect_swapped(item, "activate", cb, data);
    gtk_menu_shell_append(GTK_MENU_SHELL(menu), item);
}

/* ---------------------------------------------------------------------------
 * Construction
 * ------------------------------------------------------------------------- */

/* A reading-friendly default size: about 900 px wide (a comfortable line
 * length) and most of the screen height. Wayland does not report the
 * panels, so the height leaves room for them and for the header bar. */
static void set_default_size(GtkWindow *win) {
    int w = 900, h = 720;
    GdkDisplay *display = gdk_display_get_default();
    GdkMonitor *mon = gdk_display_get_primary_monitor(display);
    if (mon == NULL && gdk_display_get_n_monitors(display) > 0) {
        mon = gdk_display_get_monitor(display, 0);
    }
    if (mon != NULL) {
        GdkRectangle area;
        gdk_monitor_get_workarea(mon, &area);
        if (area.width > 0 && area.height > 0) {
            w = MIN(CLAMP(area.width * 6 / 10, 720, 900), area.width * 95 / 100);
            h = MIN(CLAMP(area.height * 85 / 100 - 60, 480, 1100), area.height * 90 / 100);
        }
    }
    gtk_window_set_default_size(win, w, h);
}

static void free_box(gpointer data) { g_free(data); }

/* Value of a nul-terminated field of a structured log message, or NULL. */
static const char *log_field(const GLogField *fields, gsize n, const char *key) {
    for (gsize i = 0; i < n; i++) {
        if (fields[i].length < 0 && strcmp(fields[i].key, key) == 0) {
            return fields[i].value;
        }
    }
    return NULL;
}

/* With the session bus out of reach dconf cannot save settings, and GTK
 * saves some whenever the file dialog closes (its size, sort order...).
 * Every attempt fails as intended; only the warning about it is dropped. */
static GLogWriterOutput quiet_dconf_writer(GLogLevelFlags level, const GLogField *fields, gsize n, gpointer data) {
    if (level & G_LOG_LEVEL_WARNING) {
        const char *domain = log_field(fields, n, "GLIB_DOMAIN");
        const char *message = log_field(fields, n, "MESSAGE");
        if (g_strcmp0(domain, "dconf") == 0 && message != NULL &&
            g_str_has_prefix(message, "failed to commit changes to dconf")) {
            return G_LOG_WRITER_HANDLED;
        }
    }
    return g_log_writer_default(level, fields, n, data);
}

/* Replaces GtkRecentManager's handler of its "changed" signal, which saves
 * the list of recently used files (see ui_init). */
static void recent_changed(GtkRecentManager *manager) {}

AppUI *ui_init(int side_margin, gboolean bus_blocked) {
    static gboolean writer_set = FALSE; /* GLib allows one writer per process */
    if (bus_blocked && !writer_set) {
        g_log_set_writer_func(quiet_dconf_writer, NULL, NULL);
        writer_set = TRUE;
    }
    if (!gtk_init_check(NULL, NULL)) {
        return NULL;
    }
    /* A viewer has no business recording "recently used" files. */
    g_object_set(gtk_settings_get_default(), "gtk-recent-files-enabled", FALSE, NULL);
    /* With that setting off, GTK saves an empty list whenever it saves the
     * list, as if the user wanted the history forgotten, and the file
     * dialog saves it after every file chosen. The recent manager therefore
     * never saves; ui_run avoids the save gtk_main() does on exit. */
    static gboolean recent_patched = FALSE;
    if (!recent_patched) {
        GTK_RECENT_MANAGER_CLASS(g_type_class_ref(GTK_TYPE_RECENT_MANAGER))->changed = recent_changed;
        recent_patched = TRUE;
    }

    AppUI *app = g_new0(AppUI, 1);
    app->side_margin = side_margin;
    app->matches = g_array_new(FALSE, FALSE, sizeof(Match));
    app->match_index = -1;
    app->boxes = g_ptr_array_new_with_free_func(free_box);
    app->codes = g_array_new(FALSE, FALSE, sizeof(Code));
    g_array_set_clear_func(app->codes, clear_code);
    app->quotes = g_array_new(FALSE, FALSE, sizeof(Quote));
    app->hover_offset = app->hover_code = app->pressed_code = app->copied_code = -1;

    app->window = gtk_window_new(GTK_WINDOW_TOPLEVEL);
    set_default_size(GTK_WINDOW(app->window));
    gtk_window_set_icon_name(GTK_WINDOW(app->window), "mdview");

    app->header = gtk_header_bar_new();
    gtk_header_bar_set_show_close_button(GTK_HEADER_BAR(app->header), TRUE);
    gtk_header_bar_set_title(GTK_HEADER_BAR(app->header), "mdview");
    gtk_window_set_titlebar(GTK_WINDOW(app->window), app->header);

    GtkWidget *nav = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 0);
    gtk_style_context_add_class(gtk_widget_get_style_context(nav), "linked");
    app->btn_back = icon_button("go-previous-symbolic", "Back (Alt+Left)", G_CALLBACK(cb_back), NULL);
    app->btn_fwd = icon_button("go-next-symbolic", "Forward (Alt+Right)", G_CALLBACK(cb_forward), NULL);
    gtk_widget_set_sensitive(app->btn_back, FALSE);
    gtk_widget_set_sensitive(app->btn_fwd, FALSE);
    gtk_container_add(GTK_CONTAINER(nav), app->btn_back);
    gtk_container_add(GTK_CONTAINER(nav), app->btn_fwd);
    gtk_header_bar_pack_start(GTK_HEADER_BAR(app->header), nav);

    gtk_header_bar_pack_start(GTK_HEADER_BAR(app->header),
                              icon_button("document-open-symbolic", "Open a file (Ctrl+O)", G_CALLBACK(on_open_button), app));
    gtk_header_bar_pack_start(GTK_HEADER_BAR(app->header),
                              icon_button("view-refresh-symbolic", "Reload (Ctrl+R, F5)", G_CALLBACK(cb_reload), NULL));
    app->btn_auto_reload = icon_button("media-playlist-repeat-symbolic", "", G_CALLBACK(cb_auto_reload), NULL);
    gtk_header_bar_pack_start(GTK_HEADER_BAR(app->header), app->btn_auto_reload);
    ui_set_auto_reload(app, FALSE);

    app->btn_toc = icon_button("view-list-symbolic", "Table of contents (Ctrl+T)", G_CALLBACK(on_toc_button), app);
    gtk_header_bar_pack_start(GTK_HEADER_BAR(app->header), app->btn_toc);
    app->toc_popover = gtk_popover_new(app->btn_toc);
    GtkWidget *toc_scroll = gtk_scrolled_window_new(NULL, NULL);
    gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(toc_scroll), GTK_POLICY_NEVER, GTK_POLICY_AUTOMATIC);
    gtk_widget_set_size_request(toc_scroll, 340, 380);
    app->toc_list = gtk_list_box_new();
    gtk_list_box_set_selection_mode(GTK_LIST_BOX(app->toc_list), GTK_SELECTION_NONE);
    gtk_list_box_set_activate_on_single_click(GTK_LIST_BOX(app->toc_list), TRUE);
    g_signal_connect(app->toc_list, "row-activated", G_CALLBACK(on_toc_row), app);
    gtk_container_add(GTK_CONTAINER(toc_scroll), app->toc_list);
    gtk_container_add(GTK_CONTAINER(app->toc_popover), toc_scroll);
    gtk_widget_show_all(toc_scroll);

    GtkWidget *menu = gtk_menu_new();
    menu_item(menu, "_Copy Markdown Source (Ctrl+Shift+C)", G_CALLBACK(cb_copy), NULL);
    gtk_menu_shell_append(GTK_MENU_SHELL(menu), gtk_separator_menu_item_new());
    menu_item(menu, "_Fullscreen (F11)", G_CALLBACK(on_fullscreen_item), app);
    menu_item(menu, "_Security and Sandbox\xe2\x80\xa6", G_CALLBACK(cb_security), NULL);
    gtk_widget_show_all(menu);
    GtkWidget *menu_btn = gtk_menu_button_new();
    gtk_button_set_image(GTK_BUTTON(menu_btn), gtk_image_new_from_icon_name("open-menu-symbolic", GTK_ICON_SIZE_BUTTON));
    gtk_menu_button_set_popup(GTK_MENU_BUTTON(menu_btn), menu);
    gtk_widget_set_tooltip_text(menu_btn, "Menu");
    gtk_header_bar_pack_end(GTK_HEADER_BAR(app->header), menu_btn);

    app->btn_security = icon_button("security-high-symbolic", "Sandbox status", G_CALLBACK(cb_security), NULL);
    gtk_header_bar_pack_end(GTK_HEADER_BAR(app->header), app->btn_security);
    gtk_header_bar_pack_end(GTK_HEADER_BAR(app->header),
                            icon_button("weather-clear-night-symbolic", "Toggle dark/light theme", G_CALLBACK(cb_theme), NULL));
    GtkWidget *zoom = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 0);
    gtk_style_context_add_class(gtk_widget_get_style_context(zoom), "linked");
    gtk_container_add(GTK_CONTAINER(zoom), icon_button("zoom-out-symbolic", "Zoom out (Ctrl+-)", G_CALLBACK(cb_zoom_out), NULL));
    gtk_container_add(GTK_CONTAINER(zoom), icon_button("zoom-in-symbolic", "Zoom in (Ctrl++)", G_CALLBACK(cb_zoom_in), NULL));
    gtk_header_bar_pack_end(GTK_HEADER_BAR(app->header), zoom);
    gtk_header_bar_pack_end(GTK_HEADER_BAR(app->header),
                            icon_button("edit-find-symbolic", "Find (Ctrl+F)", G_CALLBACK(on_search_button), app));

    GtkWidget *vbox = gtk_box_new(GTK_ORIENTATION_VERTICAL, 0);
    gtk_container_add(GTK_CONTAINER(app->window), vbox);

    app->search_bar = gtk_search_bar_new();
    GtkWidget *sbox = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 6);
    app->search_entry = gtk_search_entry_new();
    gtk_entry_set_width_chars(GTK_ENTRY(app->search_entry), 32);
    g_signal_connect_swapped(app->search_entry, "search-changed", G_CALLBACK(on_search_changed), app);
    g_signal_connect_swapped(app->search_entry, "activate", G_CALLBACK(on_search_next), app);
    g_signal_connect_swapped(app->search_entry, "next-match", G_CALLBACK(on_search_next), app);
    g_signal_connect_swapped(app->search_entry, "previous-match", G_CALLBACK(on_search_prev), app);
    g_signal_connect(app->search_entry, "key-press-event", G_CALLBACK(on_search_key), app);
    app->search_label = gtk_label_new("");
    gtk_container_add(GTK_CONTAINER(sbox), app->search_entry);
    gtk_container_add(GTK_CONTAINER(sbox), icon_button("go-up-symbolic", "Previous match (Shift+Enter)", G_CALLBACK(on_search_prev), app));
    gtk_container_add(GTK_CONTAINER(sbox), icon_button("go-down-symbolic", "Next match (Enter)", G_CALLBACK(on_search_next), app));
    gtk_container_add(GTK_CONTAINER(sbox), app->search_label);
    gtk_search_bar_connect_entry(GTK_SEARCH_BAR(app->search_bar), GTK_ENTRY(app->search_entry));
    gtk_search_bar_set_show_close_button(GTK_SEARCH_BAR(app->search_bar), TRUE);
    gtk_container_add(GTK_CONTAINER(app->search_bar), sbox);
    g_signal_connect(app->search_bar, "notify::search-mode-enabled", G_CALLBACK(on_search_mode), app);
    gtk_box_pack_start(GTK_BOX(vbox), app->search_bar, FALSE, FALSE, 0);

    GtkWidget *scroll = gtk_scrolled_window_new(NULL, NULL);
    gtk_scrolled_window_set_policy(GTK_SCROLLED_WINDOW(scroll), GTK_POLICY_AUTOMATIC, GTK_POLICY_AUTOMATIC);
    app->view = g_object_new(md_view_get_type(), NULL);
    ((MdView *)app->view)->app = app;
    GtkTextView *tv = GTK_TEXT_VIEW(app->view);
    gtk_text_view_set_editable(tv, FALSE);
    gtk_text_view_set_cursor_visible(tv, FALSE);
    gtk_text_view_set_wrap_mode(tv, GTK_WRAP_WORD_CHAR);
    gtk_text_view_set_top_margin(tv, 24);
    gtk_text_view_set_bottom_margin(tv, 32);
    /* Margin tags replace this default, so the renderer includes it in them. */
    gtk_text_view_set_left_margin(tv, side_margin);
    gtk_text_view_set_right_margin(tv, side_margin);
    gtk_text_view_set_pixels_below_lines(tv, 2);
    app->buffer = gtk_text_view_get_buffer(tv);
    app->search_tag = gtk_text_buffer_create_tag(app->buffer, "search_match", "background", "#9e6a03", NULL);
    app->search_active_tag = gtk_text_buffer_create_tag(app->buffer, "search_match_active", "background", "#f0883e", NULL);
    /* "scale" 1.0 changes nothing, but marks the tag as affecting sizes. */
    app->relayout_tag = gtk_text_buffer_create_tag(app->buffer, "box_relayout", "scale", 1.0, NULL);
    GtkTextIter start;
    gtk_text_buffer_get_start_iter(app->buffer, &start);
    app->scroll_mark = gtk_text_buffer_create_mark(app->buffer, NULL, &start, TRUE);
    gtk_widget_add_events(app->view, GDK_POINTER_MOTION_MASK | GDK_LEAVE_NOTIFY_MASK);
    g_signal_connect(app->view, "motion-notify-event", G_CALLBACK(on_motion), app);
    g_signal_connect(app->view, "leave-notify-event", G_CALLBACK(on_leave), app);
    g_signal_connect(app->view, "button-press-event", G_CALLBACK(on_button), app);
    g_signal_connect(app->view, "button-release-event", G_CALLBACK(on_button), app);
    g_signal_connect(app->view, "size-allocate", G_CALLBACK(on_view_allocate), app);
    app->hand_cursor = gdk_cursor_new_from_name(gtk_widget_get_display(app->view), "pointer");
    gtk_container_add(GTK_CONTAINER(scroll), app->view);
    gtk_box_pack_start(GTK_BOX(vbox), scroll, TRUE, TRUE, 0);

    GtkWidget *status = gtk_box_new(GTK_ORIENTATION_HORIZONTAL, 12);
    gtk_style_context_add_class(gtk_widget_get_style_context(status), "mdview-status");
    app->status_file = gtk_label_new("");
    gtk_label_set_ellipsize(GTK_LABEL(app->status_file), PANGO_ELLIPSIZE_MIDDLE);
    gtk_label_set_xalign(GTK_LABEL(app->status_file), 0.0);
    app->status_meta = gtk_label_new("");
    gtk_label_set_ellipsize(GTK_LABEL(app->status_meta), PANGO_ELLIPSIZE_END);
    app->status_security = gtk_label_new("");
    gtk_box_pack_start(GTK_BOX(status), app->status_file, TRUE, TRUE, 0);
    gtk_box_pack_start(GTK_BOX(status), app->status_meta, FALSE, FALSE, 0);
    gtk_box_pack_end(GTK_BOX(status), app->status_security, FALSE, FALSE, 0);
    gtk_box_pack_end(GTK_BOX(vbox), status, FALSE, FALSE, 0);

    app->css = gtk_css_provider_new();
    gtk_style_context_add_provider_for_screen(gdk_screen_get_default(), GTK_STYLE_PROVIDER(app->css),
                                              GTK_STYLE_PROVIDER_PRIORITY_APPLICATION);

    static GtkTargetEntry targets[] = {{(gchar *)"text/uri-list", 0, 0}};
    gtk_drag_dest_set(app->window, GTK_DEST_DEFAULT_ALL, targets, 1, GDK_ACTION_COPY);
    g_signal_connect(app->window, "drag-data-received", G_CALLBACK(on_drag_data), NULL);
    g_signal_connect(app->window, "key-press-event", G_CALLBACK(on_key), app);
    g_signal_connect(app->window, "delete-event", G_CALLBACK(on_delete), NULL);
    g_signal_connect(app->window, "window-state-event", G_CALLBACK(on_window_state), app);

    gtk_widget_show_all(app->window);
    gtk_widget_grab_focus(app->view);
    return app;
}

/* Test support: run the main loop for a while, then draw the window into a
 * PNG file (used by the opt-in GUI test). */
void ui_process_events(int ms) {
    gint64 end = g_get_monotonic_time() + (gint64)ms * 1000;
    while (g_get_monotonic_time() < end) {
        while (gtk_events_pending()) {
            gtk_main_iteration_do(FALSE);
        }
        g_usleep(5000);
    }
}

gboolean ui_snapshot(AppUI *app, const char *path) {
    int w = gtk_widget_get_allocated_width(app->window), h = gtk_widget_get_allocated_height(app->window);
    cairo_surface_t *surface = cairo_image_surface_create(CAIRO_FORMAT_ARGB32, w, h);
    cairo_t *cr = cairo_create(surface);
    gtk_widget_draw(app->window, cr);
    /* A widget that fails to draw leaves the context in an error state. */
    gboolean ok = cairo_status(cr) == CAIRO_STATUS_SUCCESS;
    cairo_destroy(cr);
    ok = cairo_surface_write_to_png(surface, path) == CAIRO_STATUS_SUCCESS && ok;
    cairo_surface_destroy(surface);
    return ok;
}

/* Test support: box geometry and scrolling. */
int ui_test_box_count(AppUI *app) { return (int)app->boxes->len; }
int ui_test_box_width(AppUI *app, int box) { return gtk_widget_get_allocated_width(get_box(app, box)->scroll); }

/* Reports the allocated height of a box and the height its line has in the
 * layout of the main view; they differ while the line is stale. */
void ui_test_box_height(AppUI *app, int box, int *allocated, int *line) {
    Box *bx = get_box(app, box);
    GtkTextIter at;
    int y = 0;
    gtk_text_buffer_get_iter_at_child_anchor(app->buffer, &at, bx->anchor);
    gtk_text_view_get_line_yrange(GTK_TEXT_VIEW(app->view), &at, &y, line);
    *allocated = gtk_widget_get_allocated_height(bx->holder);
}
int ui_test_view_width(AppUI *app) { return gtk_widget_get_allocated_width(app->view); }

/* Reports the line of a box drawn at height y of the box (0 is its top),
 * or -1 when that part of the box is not laid out (outside its slice). */
int ui_test_box_line_at(AppUI *app, int box, int y) {
    Box *bx = get_box(app, box);
    int vx = 0, vy = 0, by = 0;
    if (!gtk_widget_translate_coordinates(bx->holder, bx->view, 1, y, &vx, &vy) || vy < 0 ||
        vy >= gtk_widget_get_allocated_height(bx->view)) {
        return -1;
    }
    GtkTextIter it;
    gtk_text_view_window_to_buffer_coords(GTK_TEXT_VIEW(bx->view), GTK_TEXT_WINDOW_WIDGET, vx, vy, NULL, &by);
    gtk_text_view_get_line_at_y(GTK_TEXT_VIEW(bx->view), &it, by, NULL);
    return gtk_text_iter_get_line(&it);
}

/* Scrolls the page so that height y of a box is at height at of the
 * window of the main view. */
void ui_test_scroll_to_box(AppUI *app, int box, int y, int at) {
    GtkAllocation a;
    gtk_widget_get_allocation(get_box(app, box)->holder, &a);
    GtkAdjustment *adj = gtk_scrollable_get_vadjustment(GTK_SCROLLABLE(app->view));
    gtk_adjustment_set_value(adj, gtk_adjustment_get_value(adj) + a.y + y - at);
}

/* Reports the horizontal scroll position of the main view, how far it
 * could scroll horizontally at most, and the vertical position (the top of
 * the visible text in buffer coordinates; negative inside the top margin). */
void ui_test_hscroll(AppUI *app, double *value, double *overflow, double *vvalue) {
    GtkAdjustment *h = gtk_scrollable_get_hadjustment(GTK_SCROLLABLE(app->view));
    *value = gtk_adjustment_get_value(h);
    *overflow = gtk_adjustment_get_upper(h) - gtk_adjustment_get_page_size(h);
    /* What is really shown: GtkTextView can scroll its content without
     * updating the adjustment. */
    GdkRectangle visible;
    gtk_text_view_get_visible_rect(GTK_TEXT_VIEW(app->view), &visible);
    *vvalue = MAX(gtk_adjustment_get_value(gtk_scrollable_get_vadjustment(GTK_SCROLLABLE(app->view))), visible.y);
}

/* Sends a smooth scroll event to a box and reports how far the page
 * (vertically) and the box (horizontally) moved. */
void ui_test_scroll_box(AppUI *app, int box, double dx, double dy, double *page, double *inner) {
    Box *bx = get_box(app, box);
    GtkAdjustment *pv = gtk_scrollable_get_vadjustment(GTK_SCROLLABLE(app->view));
    GtkAdjustment *bh = gtk_scrolled_window_get_hadjustment(GTK_SCROLLED_WINDOW(bx->scroll));
    double p0 = gtk_adjustment_get_value(pv), b0 = gtk_adjustment_get_value(bh);
    GdkWindow *win = gtk_text_view_get_window(GTK_TEXT_VIEW(bx->view), GTK_TEXT_WINDOW_TEXT);
    *page = *inner = 0;
    if (win == NULL) {
        return;
    }
    GdkEvent *ev = gdk_event_new(GDK_SCROLL);
    ev->scroll.window = g_object_ref(win);
    ev->scroll.send_event = TRUE;
    ev->scroll.time = GDK_CURRENT_TIME;
    ev->scroll.x = 10;
    ev->scroll.y = 5;
    ev->scroll.direction = GDK_SCROLL_SMOOTH;
    ev->scroll.delta_x = dx;
    ev->scroll.delta_y = dy;
    gdk_event_set_device(ev, gdk_seat_get_pointer(gdk_display_get_default_seat(gdk_window_get_display(win))));
    gtk_main_do_event(ev);
    gdk_event_free(ev);
    ui_process_events(400);
    *page = gtk_adjustment_get_value(pv) - p0;
    *inner = gtk_adjustment_get_value(bh) - b0;
}

/* Selects the characters [start, end) of the main view (box < 0) or of a
 * box, as dragging over them does; with copy, as Ctrl+C then does. */
void ui_test_select(AppUI *app, int box, int start, int end, gboolean copy) {
    GtkWidget *view = box < 0 ? app->view : get_box(app, box)->view;
    GtkTextBuffer *buf = gtk_text_view_get_buffer(GTK_TEXT_VIEW(view));
    GtkTextIter s, e;
    gtk_text_buffer_get_iter_at_offset(buf, &s, start);
    gtk_text_buffer_get_iter_at_offset(buf, &e, end);
    gtk_text_buffer_select_range(buf, &s, &e);
    if (copy) {
        g_signal_emit_by_name(view, "copy-clipboard");
    }
}

/* Returns the text a paste gets: from the clipboard or, with primary, from
 * the selection (a middle click). */
char *ui_test_clipboard(AppUI *app, gboolean primary) {
    return gtk_clipboard_wait_for_text(gtk_widget_get_clipboard(app->window, primary ? GDK_SELECTION_PRIMARY : GDK_SELECTION_CLIPBOARD));
}

/* Reports the frame of a code block and the middle of its copy button, in
 * the coordinates of the text window of the main view. */
void ui_test_code_frame(AppUI *app, int code, int *x, int *y, int *width, int *height, int *button_x, int *button_y) {
    GtkTextView *tv = GTK_TEXT_VIEW(app->view);
    CodeGeom g;
    GdkRectangle r;
    code_geometry(app, &g_array_index(app->codes, Code, code), &g);
    copy_button_rect(app, &g, app->copied_code == code, &r);
    gtk_text_view_buffer_to_window_coords(tv, GTK_TEXT_WINDOW_TEXT, g.x0, g.y0, x, y);
    gtk_text_view_buffer_to_window_coords(tv, GTK_TEXT_WINDOW_TEXT, r.x + r.width / 2, r.y + r.height / 2, button_x, button_y);
    *width = g.x1 - g.x0;
    *height = g.y1 - g.y0;
}

/* Asks for another size of the window, as a user who drags its border. */
void ui_test_resize(AppUI *app, int width, int height) {
    gtk_window_resize(GTK_WINDOW(app->window), width, height);
}

/* Moves the pointer to a point of the text window of the main view and,
 * with click, presses and releases the left button there. */
void ui_test_pointer(AppUI *app, int x, int y, gboolean click) {
    static const GdkEventType types[] = {GDK_MOTION_NOTIFY, GDK_BUTTON_PRESS, GDK_BUTTON_RELEASE};
    GdkWindow *win = gtk_text_view_get_window(GTK_TEXT_VIEW(app->view), GTK_TEXT_WINDOW_TEXT);
    if (win == NULL) {
        return;
    }
    GdkDevice *pointer = gdk_seat_get_pointer(gdk_display_get_default_seat(gdk_window_get_display(win)));
    for (int i = 0; i < (click ? 3 : 1); i++) {
        GdkEvent *ev = gdk_event_new(types[i]);
        if (types[i] == GDK_MOTION_NOTIFY) {
            ev->motion.window = g_object_ref(win);
            ev->motion.send_event = TRUE;
            ev->motion.time = GDK_CURRENT_TIME;
            ev->motion.x = x;
            ev->motion.y = y;
        } else {
            ev->button.window = g_object_ref(win);
            ev->button.send_event = TRUE;
            ev->button.time = GDK_CURRENT_TIME;
            ev->button.x = x;
            ev->button.y = y;
            ev->button.button = 1;
        }
        gdk_event_set_device(ev, pointer);
        gtk_main_do_event(ev);
        gdk_event_free(ev);
    }
}

/* gtk_main() saves the list of recently used files when it returns, which
 * would erase it (see ui_init). The viewer runs a plain main loop instead
 * and does the other thing gtk_main() does on return itself: offering the
 * clipboard to a clipboard manager, so that copied text outlives the viewer. */
static GMainLoop *main_loop;

void ui_run(void) {
    main_loop = g_main_loop_new(NULL, FALSE);
    g_main_loop_run(main_loop);
    g_clear_pointer(&main_loop, g_main_loop_unref);
    gtk_clipboard_store(gtk_clipboard_get(GDK_SELECTION_CLIPBOARD));
}

void ui_quit(void) {
    if (main_loop != NULL) {
        g_main_loop_quit(main_loop);
    }
}
