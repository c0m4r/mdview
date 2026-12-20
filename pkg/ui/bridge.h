#ifndef MDVIEW_BRIDGE_H
#define MDVIEW_BRIDGE_H

#include <gtk/gtk.h>

/* Callbacks implemented in Go (app.go). All run on the GTK main thread. */
extern void go_on_reload(void);
extern void go_on_back(void);
extern void go_on_forward(void);
extern void go_on_toggle_auto_reload(void);
extern void go_on_zoom(int delta);
extern void go_on_toggle_theme(void);
extern void go_on_security_info(void);
/* box is -1 for the main view, or the index of a table or code box. */
extern void go_on_link_clicked(int box, int offset);
/* What the pointer is over: a link (at offset, >= 0) or the copy button of a
 * code block (code, >= 0, an index in the order of ui_buffer_add_code). */
extern void go_on_hover(int box, int offset, int code);
extern void go_on_copy_code(int code);
extern void go_on_file_selected(char *path);
extern void go_on_copy_markdown(void);
extern void go_on_file_changed(void);
extern void go_on_view_width(int width);
extern void go_on_quit(void);

/* Style of a GtkTextTag; zero/NULL fields leave a property unset. */
typedef struct {
    const char *foreground;
    const char *background;
    const char *paragraph_background;
    const char *family;
    int bold, italic, underline, strike, no_wrap;
    double scale;
    int pixels_above, pixels_below;
    int rise;
    int tight; /* no extra spacing between lines (tables, code) */
} UiTagStyle;

/* Colors and sizes of what the views draw themselves: the frame, header and
 * line numbers of code blocks and the bars of block quotes. */
typedef struct {
    const char *code_bg, *code_header_bg, *code_border;
    const char *code_label; /* the language and the copy button */
    const char *line_number;
    const char *button_hover_bg, *button_hover_fg;
    const char *success;       /* the copy button after it was used */
    const char *quote_bars[6]; /* of a plain quote, then of the alerts */
    int code_pad;              /* room above and below the lines of a code block */
} UiStyle;

typedef struct AppUI AppUI;

AppUI *ui_init(int side_margin, gboolean bus_blocked);
void ui_run(void);
void ui_quit(void);

void ui_set_title(AppUI *app, const char *title, const char *subtitle);
void ui_set_nav_buttons(AppUI *app, gboolean back, gboolean forward);
void ui_set_status(AppUI *app, const char *file, const char *meta, const char *security);
void ui_set_auto_reload(AppUI *app, gboolean active);
void ui_set_theme(AppUI *app, const char *css, gboolean dark, const char *search_bg, const char *search_fg,
                  const char *active_bg, const char *active_fg, const UiStyle *style);
int ui_monospace_width(AppUI *app);
int ui_line_height(AppUI *app);

void ui_define_tag(AppUI *app, const char *name, const UiTagStyle *style);
void ui_buffer_set(AppUI *app, const char *text);
/* spans holds (start, end, index into names) triples in character offsets. */
void ui_buffer_apply_tags(AppUI *app, char **names, int nnames, const int *spans, int nspans);
/* Replaces the placeholder character at offset with a horizontally
 * scrolling box showing text. Boxes must be added in document order, after
 * ui_buffer_set and before ui_buffer_apply_tags. The lines of a code box
 * are numbered in a gutter of the given width. */
void ui_buffer_add_box(AppUI *app, int offset, gboolean code, int gutter, const char *text, char **names,
                       int nnames, const int *spans, int nspans);
/* A code block of the main buffer, in document order: the empty line at
 * header gets the label and a copy button, the lines [start, end) get line
 * numbers in the gutter left of them, and a frame goes around it all. With
 * box >= 0 that box holds the lines and start is the offset of its line. */
void ui_buffer_add_code(AppUI *app, int header, int start, int end, int box, int gutter, const char *label);
/* A block quote, in the order of start: a bar in color (an index into
 * UiStyle.quote_bars) x pixels from the left, along the lines [start, end). */
void ui_buffer_add_quote(AppUI *app, int start, int end, int x, int color);
/* Sizes the boxes to the width of the window; call after the tags. */
void ui_layout_boxes(AppUI *app);
/* Width of the main view in pixels (the window's before it is shown). */
int ui_view_width(AppUI *app);

int ui_top_offset(AppUI *app);
void ui_scroll_to_offset(AppUI *app, int offset);

void ui_toc_clear(AppUI *app);
void ui_toc_add(AppUI *app, int level, const char *title, int offset);
void ui_toggle_toc(AppUI *app);

void ui_watch_file(AppUI *app, const char *path);
void ui_copy_text(AppUI *app, const char *text);
void ui_show_open_dialog(AppUI *app);
void ui_process_events(int ms);
gboolean ui_snapshot(AppUI *app, const char *path);
int ui_test_box_count(AppUI *app);
int ui_test_box_width(AppUI *app, int box);
int ui_test_view_width(AppUI *app);
void ui_test_box_height(AppUI *app, int box, int *allocated, int *line);
int ui_test_box_line_at(AppUI *app, int box, int y);
void ui_test_scroll_to_box(AppUI *app, int box, int y, int at);
void ui_test_hscroll(AppUI *app, double *value, double *overflow, double *vvalue);
void ui_test_scroll_box(AppUI *app, int box, double dx, double dy, double *page, double *inner);
void ui_test_select(AppUI *app, int box, int start, int end, gboolean copy);
char *ui_test_clipboard(AppUI *app, gboolean primary);
void ui_test_code_frame(AppUI *app, int code, int *x, int *y, int *width, int *height, int *button_x, int *button_y);
void ui_test_pointer(AppUI *app, int x, int y, gboolean click);
void ui_test_resize(AppUI *app, int width, int height);
gboolean ui_confirm_link(AppUI *app, const char *url, const char *host);
void ui_show_message(AppUI *app, gboolean error, const char *title, const char *text);

#endif
