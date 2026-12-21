//go:build linux && webkit2_41 && ssgrtev

package webview

/*
#cgo linux pkg-config: gtk+-3.0
#cgo webkit2_41 pkg-config: webkit2gtk-4.1
#cgo CFLAGS: -Wno-deprecated-declarations

#include <stdlib.h>
#include <string.h>
#include <gtk/gtk.h>
#include <webkit2/webkit2.h>

typedef struct {
	GtkWidget *win;
	GtkWidget *wv;
	GCancellable *cancel;
	int loaded;
	int eval_done;
	char *eval_res;
	char *eval_err;
	unsigned gen;
	unsigned pending;
	int n_press;
	int n_release;
	GPtrArray *msgs;
} ssgH;

typedef struct {
	ssgH *h;
	char *name;
} ssgHandler;

static void ssg_h_on_message(WebKitUserContentManager *m, WebKitJavascriptResult *r, gpointer d) {
	ssgHandler *hd = (ssgHandler *)d;
	char *text = NULL;
	if (r != NULL) {
		JSCValue *v = webkit_javascript_result_get_js_value(r);
		if (v != NULL && jsc_value_is_string(v)) text = jsc_value_to_string(v);
	}
	if (hd->h->msgs == NULL) hd->h->msgs = g_ptr_array_new_with_free_func(g_free);
	g_ptr_array_add(hd->h->msgs, g_strdup_printf("%s|%s", hd->name, text != NULL ? text : ""));
	g_free(text);
}

static gboolean ssg_h_on_button(GtkWidget *w, GdkEvent *e, gpointer d) {
	ssgH *h = (ssgH *)d;
	if (e->type == GDK_BUTTON_PRESS) h->n_press++;
	if (e->type == GDK_BUTTON_RELEASE) h->n_release++;
	return FALSE;
}

typedef struct {
	ssgH *h;
	unsigned gen;
} ssgCall;

static void ssg_h_on_load(WebKitWebView *wv, WebKitLoadEvent ev, gpointer d) {
	if (ev == WEBKIT_LOAD_FINISHED) ((ssgH *)d)->loaded = 1;
}

static void ssg_h_js_done(GObject *src, GAsyncResult *res, gpointer d) {
	ssgCall *c = (ssgCall *)d;
	ssgH *h = c->h;
	int current = (c->gen == h->gen);
	GError *err = NULL;
	WebKitJavascriptResult *r = webkit_web_view_run_javascript_finish(WEBKIT_WEB_VIEW(src), res, &err);
	if (err != NULL) {
		if (current) {
			g_free(h->eval_err);
			h->eval_err = g_strdup(err->message);
		}
		g_error_free(err);
	} else if (r != NULL) {
		if (current) {
			g_free(h->eval_res);
			h->eval_res = jsc_value_to_string(webkit_javascript_result_get_js_value(r));
		}
		webkit_javascript_result_unref(r);
	}
	if (current) h->eval_done = 1;
	h->pending--;
	free(c);
}

static int ssg_h_init(void) { return gtk_init_check(NULL, NULL); }

static ssgH *ssg_h_new(int w, int h) {
	ssgH *s = (ssgH *)calloc(1, sizeof(ssgH));
	if (s == NULL) return NULL;
	s->cancel = g_cancellable_new();
	WebKitWebContext *ctx = webkit_web_context_new_ephemeral();
	s->wv = webkit_web_view_new_with_context(ctx);
	g_object_unref(ctx);
	s->win = gtk_window_new(GTK_WINDOW_TOPLEVEL);
	gtk_window_set_default_size(GTK_WINDOW(s->win), w, h);
	gtk_container_add(GTK_CONTAINER(s->win), s->wv);
	g_signal_connect(s->wv, "load-changed", G_CALLBACK(ssg_h_on_load), s);
	g_signal_connect(s->wv, "button-press-event", G_CALLBACK(ssg_h_on_button), s);
	g_signal_connect(s->wv, "button-release-event", G_CALLBACK(ssg_h_on_button), s);
	gtk_widget_show_all(s->win);
	return s;
}

static int ssg_h_mock_capture(ssgH *s) {
	WebKitSettings *st = webkit_web_view_get_settings(WEBKIT_WEB_VIEW(s->wv));
	if (st == NULL) return 0;
	webkit_settings_set_enable_mock_capture_devices(st, TRUE);
	return webkit_settings_get_enable_mock_capture_devices(st) ? 1 : 0;
}

static int ssg_h_register_handler(ssgH *s, const char *name) {
	WebKitUserContentManager *m = webkit_web_view_get_user_content_manager(WEBKIT_WEB_VIEW(s->wv));
	ssgHandler *hd = (ssgHandler *)calloc(1, sizeof(ssgHandler));
	if (hd == NULL) return 0;
	hd->h = s;
	hd->name = g_strdup(name);
	char *sig = g_strdup_printf("script-message-received::%s", name);
	g_signal_connect(m, sig, G_CALLBACK(ssg_h_on_message), hd);
	g_free(sig);
	return webkit_user_content_manager_register_script_message_handler(m, name) ? 1 : 0;
}

static guint ssg_h_msg_count(ssgH *s) { return s->msgs != NULL ? s->msgs->len : 0; }

static const char *ssg_h_msg_at(ssgH *s, guint i) { return (const char *)g_ptr_array_index(s->msgs, i); }

static void ssg_h_user_script(ssgH *s, const char *js) {
	WebKitUserContentManager *m = webkit_web_view_get_user_content_manager(WEBKIT_WEB_VIEW(s->wv));
	WebKitUserScript *u = webkit_user_script_new(js, WEBKIT_USER_CONTENT_INJECT_ALL_FRAMES,
		WEBKIT_USER_SCRIPT_INJECT_AT_DOCUMENT_START, NULL, NULL);
	webkit_user_content_manager_add_script(m, u);
	webkit_user_script_unref(u);
}

static void ssg_h_load_html(ssgH *s, const char *html, const char *base) {
	s->loaded = 0;
	webkit_web_view_load_html(WEBKIT_WEB_VIEW(s->wv), html, base);
}

static void ssg_h_load_uri(ssgH *s, const char *uri) {
	s->loaded = 0;
	webkit_web_view_load_uri(WEBKIT_WEB_VIEW(s->wv), uri);
}

static void ssg_h_run_js(ssgH *s, const char *js) {
	ssgCall *c = (ssgCall *)malloc(sizeof(ssgCall));
	if (c == NULL) {
		g_free(s->eval_res);
		g_free(s->eval_err);
		s->eval_res = NULL;
		s->eval_err = g_strdup("out of memory");
		s->eval_done = 1;
		return;
	}
	s->gen++;
	c->h = s;
	c->gen = s->gen;
	s->pending++;
	s->eval_done = 0;
	g_free(s->eval_res);
	g_free(s->eval_err);
	s->eval_res = NULL;
	s->eval_err = NULL;
	webkit_web_view_run_javascript(WEBKIT_WEB_VIEW(s->wv), js, s->cancel, ssg_h_js_done, c);
}

static GdkWindow *ssg_h_target(ssgH *s, int own) {
	if (own) {
		GdkWindow *w = gtk_widget_get_window(s->wv);
		if (w != NULL) return w;
	}
	return gtk_widget_get_window(s->win);
}

static void ssg_h_target_xy(ssgH *s, int own, int tx, int ty, int *ox, int *oy) {
	GdkWindow *top = gtk_widget_get_window(s->win);
	GdkWindow *tg = ssg_h_target(s, own);
	*ox = tx;
	*oy = ty;
	if (top != NULL && tg != NULL && tg != top) {
		int ax, ay, bx, by;
		gdk_window_get_origin(top, &ax, &ay);
		gdk_window_get_origin(tg, &bx, &by);
		*ox = tx - (bx - ax);
		*oy = ty - (by - ay);
	}
}

static int ssg_h_button(ssgH *s, int own, int x, int y, int press) {
	GdkWindow *gw = ssg_h_target(s, own);
	if (gw == NULL) return 0;
	GdkSeat *seat = gdk_display_get_default_seat(gdk_window_get_display(gw));
	GdkDevice *ptr = seat != NULL ? gdk_seat_get_pointer(seat) : NULL;
	if (ptr == NULL) return 0;
	GdkEvent *ev = gdk_event_new(press ? GDK_BUTTON_PRESS : GDK_BUTTON_RELEASE);
	ev->button.window = g_object_ref(gw);
	ev->button.send_event = TRUE;
	ev->button.time = (guint32)(g_get_monotonic_time() / 1000);
	ev->button.x = x;
	ev->button.y = y;
	int rx = 0, ry = 0;
	gdk_window_get_origin(gw, &rx, &ry);
	ev->button.x_root = rx + x;
	ev->button.y_root = ry + y;
	ev->button.state = press ? 0 : GDK_BUTTON1_MASK;
	ev->button.button = 1;
	gdk_event_set_device(ev, ptr);
	gdk_event_set_source_device(ev, ptr);
	gdk_event_put(ev);
	gdk_event_free(ev);
	return 1;
}

static int ssg_h_press(ssgH *s, int own, int x, int y) { return ssg_h_button(s, own, x, y, 1); }

static int ssg_h_release(ssgH *s, int own, int x, int y) { return ssg_h_button(s, own, x, y, 0); }

static int ssg_h_to_toplevel(ssgH *s, double x, double y, int *ox, int *oy) {
	return gtk_widget_translate_coordinates(s->wv, s->win, (int)x, (int)y, ox, oy);
}

static void ssg_h_collect(GtkWidget *w, gpointer data) {
	g_ptr_array_add((GPtrArray *)data, w);
	if (GTK_IS_CONTAINER(w)) gtk_container_forall(GTK_CONTAINER(w), ssg_h_collect, data);
}

static void ssg_h_collect_child(GtkWidget *w, gpointer data) {
	g_ptr_array_add((GPtrArray *)data, w);
}

static GPtrArray *ssg_h_all(void) {
	GPtrArray *a = g_ptr_array_new();
	GList *tops = gtk_window_list_toplevels();
	for (GList *l = tops; l != NULL; l = l->next) ssg_h_collect(GTK_WIDGET(l->data), a);
	g_list_free(tops);
	return a;
}

static GPtrArray *ssg_h_children(GtkWidget *w) {
	GPtrArray *a = g_ptr_array_new();
	if (GTK_IS_CONTAINER(w)) gtk_container_forall(GTK_CONTAINER(w), ssg_h_collect_child, a);
	return a;
}

static GtkWidget *ssg_h_at(GPtrArray *a, int i) { return (GtkWidget *)g_ptr_array_index(a, i); }

static const char *ssg_h_text(GtkWidget *w) {
	const char *t = NULL;
	if (GTK_IS_LABEL(w)) t = gtk_label_get_text(GTK_LABEL(w));
	else if (GTK_IS_BUTTON(w)) t = gtk_button_get_label(GTK_BUTTON(w));
	return t != NULL ? t : "";
}

static const char *ssg_h_type(GtkWidget *w) { return G_OBJECT_TYPE_NAME(w); }

static int ssg_h_is_button(GtkWidget *w) { return GTK_IS_BUTTON(w); }

static void ssg_h_button_click(GtkWidget *w) { gtk_button_clicked(GTK_BUTTON(w)); }

static void ssg_h_close(ssgH *s) {
	s->gen++;
	g_cancellable_cancel(s->cancel);
	gtk_widget_destroy(s->win);
	gint64 deadline = g_get_monotonic_time() + 2 * G_USEC_PER_SEC;
	while (s->pending != 0 && g_get_monotonic_time() < deadline) {
		if (!g_main_context_iteration(NULL, FALSE)) g_usleep(1000);
	}
	for (int i = 0; i < 20; i++) g_main_context_iteration(NULL, FALSE);
	if (s->pending != 0) {
		return;
	}
	g_object_unref(s->cancel);
	if (s->msgs != NULL) g_ptr_array_free(s->msgs, TRUE);
	g_free(s->eval_res);
	g_free(s->eval_err);
	free(s);
}
*/
import "C"

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"
)

type gtkJob struct {
	fn   func() error
	done chan error
}

var (
	gtkStart  sync.Once
	gtkJobs   chan gtkJob
	gtkTid    atomic.Int64
	gtkInitOK bool
)

func startGTK() {
	gtkStart.Do(func() {
		gtkJobs = make(chan gtkJob)
		ready := make(chan struct{})
		go func() {
			runtime.LockOSThread()
			gtkTid.Store(int64(syscall.Gettid()))
			close(ready)
			for j := range gtkJobs {
				j.done <- runRecovered(j.fn)
			}
		}()
		<-ready
	})
}

func onGTKGoroutine() bool {
	tid := gtkTid.Load()
	return tid != 0 && tid == int64(syscall.Gettid())
}

func runRecovered(fn func() error) (err error) {
	defer func() {
		if r := recover(); r != nil {
			if e, ok := r.(error); ok {
				err = fmt.Errorf("rtev harness: panic on the GTK goroutine: %w", e)
				return
			}
			err = fmt.Errorf("rtev harness: panic on the GTK goroutine: %v", r)
		}
	}()
	return fn()
}

func OnGTK(fn func() error) error {
	if onGTKGoroutine() {
		return runRecovered(fn)
	}
	startGTK()
	done := make(chan error, 1)
	gtkJobs <- gtkJob{fn: fn, done: done}
	return <-done
}

func WithHarness(w, h int, fn func(*HarnessView) error) error {
	return OnGTK(func() error {
		v, err := NewHarnessView(w, h)
		if err != nil {
			return err
		}
		var fnErr error
		func() {
			defer func() {
				if cerr := v.Close(); cerr != nil && fnErr == nil {
					fnErr = cerr
				}
			}()
			fnErr = fn(v)
		}()
		return fnErr
	})
}

func checkHarnessEnv() error {
	if os.Getenv("DISPLAY") == "" {
		return errors.New("rtev harness: DISPLAY is not set; run under xvfb-run")
	}
	if os.Getenv("GDK_BACKEND") != "x11" {
		return fmt.Errorf("rtev harness: GDK_BACKEND is %q, it must be \"x11\"", os.Getenv("GDK_BACKEND"))
	}
	if os.Getenv("WAYLAND_DISPLAY") != "" {
		return errors.New("rtev harness: WAYLAND_DISPLAY is set; the window would open on the real desktop")
	}
	return nil
}

type HarnessView struct {
	h *C.ssgH
}

type Widget struct {
	w *C.GtkWidget
}

func NewHarnessView(w, h int) (*HarnessView, error) {
	if !onGTKGoroutine() {
		return nil, errors.New("rtev harness: NewHarnessView called off the GTK goroutine; use OnGTK or WithHarness")
	}
	if err := checkHarnessEnv(); err != nil {
		return nil, err
	}
	if !gtkInitOK {
		gtkInitOK = C.ssg_h_init() != 0
	}
	if !gtkInitOK {
		return nil, errors.New("rtev harness: gtk_init_check failed")
	}
	s := C.ssg_h_new(C.int(w), C.int(h))
	if s == nil {
		return nil, errors.New("rtev harness: out of memory")
	}
	return &HarnessView{h: s}, nil
}

func (v *HarnessView) EnableMockCaptureDevices() error {
	if v.h == nil {
		return errors.New("rtev harness: EnableMockCaptureDevices on a closed view")
	}
	if C.ssg_h_mock_capture(v.h) == 0 {
		return errors.New("rtev harness: WebKit did not turn on the mock capture devices")
	}
	return nil
}

func (v *HarnessView) RegisterMessageHandler(name string) error {
	c := C.CString(name)
	defer C.free(unsafe.Pointer(c))
	if C.ssg_h_register_handler(v.h, c) == 0 {
		return fmt.Errorf("rtev harness: WebKit refused the %q message handler", name)
	}
	return nil
}

func (v *HarnessView) Messages(name string) []string {
	var out []string
	prefix := name + "|"
	for i := C.guint(0); i < C.ssg_h_msg_count(v.h); i++ {
		m := C.GoString(C.ssg_h_msg_at(v.h, i))
		if strings.HasPrefix(m, prefix) {
			out = append(out, strings.TrimPrefix(m, prefix))
		}
	}
	return out
}

func (v *HarnessView) AddUserScriptAtStart(js string) {
	c := C.CString(js)
	defer C.free(unsafe.Pointer(c))
	C.ssg_h_user_script(v.h, c)
}

func (v *HarnessView) LoadHTML(html, baseURI string) {
	ch := C.CString(html)
	defer C.free(unsafe.Pointer(ch))
	var cb *C.char
	if baseURI != "" {
		cb = C.CString(baseURI)
		defer C.free(unsafe.Pointer(cb))
	}
	C.ssg_h_load_html(v.h, ch, cb)
}

func (v *HarnessView) LoadURI(uri string) {
	c := C.CString(uri)
	defer C.free(unsafe.Pointer(c))
	C.ssg_h_load_uri(v.h, c)
}

func (v *HarnessView) WaitLoaded(timeout time.Duration) error {
	if !v.PumpUntil(func() bool { return v.h.loaded != 0 }, timeout) {
		return fmt.Errorf("rtev harness: load not finished after %v", timeout)
	}
	return nil
}

func (v *HarnessView) PumpUntil(cond func() bool, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if cond() {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		if C.g_main_context_iteration(nil, C.FALSE) == 0 {
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func (v *HarnessView) RunJS(js string) {
	c := C.CString(js)
	defer C.free(unsafe.Pointer(c))
	C.ssg_h_run_js(v.h, c)
}

func (v *HarnessView) EvalString(js string, timeout time.Duration) (string, error) {
	v.RunJS(js)
	if !v.PumpUntil(func() bool { return v.h.eval_done != 0 }, timeout) {
		return "", fmt.Errorf("rtev harness: script did not finish after %v", timeout)
	}
	if v.h.eval_err != nil {
		return "", errors.New(C.GoString(v.h.eval_err))
	}
	if v.h.eval_res == nil {
		return "", nil
	}
	return C.GoString(v.h.eval_res), nil
}

func (v *HarnessView) ClickCSS(selector string) error {
	q, err := json.Marshal(selector)
	if err != nil {
		return err
	}
	js := `(function(){var e=document.querySelector(` + string(q) + `);if(!e)return "";` +
		`var r=e.getBoundingClientRect();return (r.left+r.width/2)+","+(r.top+r.height/2);})()`
	res, err := v.EvalString(js, 5*time.Second)
	if err != nil {
		return err
	}
	xs, ys, ok := strings.Cut(res, ",")
	if !ok {
		return fmt.Errorf("rtev harness: no element matches %q", selector)
	}
	x, errx := strconv.ParseFloat(xs, 64)
	y, erry := strconv.ParseFloat(ys, 64)
	if errx != nil || erry != nil {
		return fmt.Errorf("rtev harness: bad rect %q", res)
	}
	var tx, ty C.int
	if C.ssg_h_to_toplevel(v.h, C.double(x), C.double(y), &tx, &ty) == 0 {
		return errors.New("rtev harness: cannot convert to window coordinates")
	}
	return v.clickAt(int(tx), int(ty))
}

func (v *HarnessView) clickAt(tx, ty int) error {
	var ox, oy C.int
	C.ssg_h_target_xy(v.h, 1, C.int(tx), C.int(ty), &ox, &oy)
	v.PumpUntil(func() bool { return false }, 100*time.Millisecond)
	pressed, released := v.h.n_press, v.h.n_release
	if C.ssg_h_press(v.h, 1, ox, oy) == 0 {
		return errors.New("rtev harness: cannot queue a button press event")
	}
	if !v.PumpUntil(func() bool { return v.h.n_press != pressed }, 2*time.Second) {
		return errors.New("rtev harness: the button press did not reach the web view widget")
	}
	if C.ssg_h_release(v.h, 1, ox, oy) == 0 {
		return errors.New("rtev harness: cannot queue a button release event")
	}
	if !v.PumpUntil(func() bool { return v.h.n_release != released }, 2*time.Second) {
		return errors.New("rtev harness: the button release did not reach the web view widget")
	}
	return nil
}

func (v *HarnessView) ClickPoint(x, y int) error {
	var tx, ty C.int
	if C.ssg_h_to_toplevel(v.h, C.double(x), C.double(y), &tx, &ty) == 0 {
		return errors.New("rtev harness: cannot convert to window coordinates")
	}
	return v.clickAt(int(tx), int(ty))
}

func widgets(a *C.GPtrArray) []Widget {
	n := int(a.len)
	out := make([]Widget, 0, n)
	for i := 0; i < n; i++ {
		out = append(out, Widget{w: C.ssg_h_at(a, C.int(i))})
	}
	C.g_ptr_array_free(a, C.TRUE)
	return out
}

func (v *HarnessView) FindWidgets(pred func(Widget) bool) []Widget {
	var out []Widget
	for _, w := range widgets(C.ssg_h_all()) {
		if pred(w) {
			out = append(out, w)
		}
	}
	return out
}

func (v *HarnessView) Close() error {
	if !onGTKGoroutine() {
		return errors.New("rtev harness: Close called off the GTK goroutine; use OnGTK or WithHarness")
	}
	if v.h == nil {
		return nil
	}
	C.ssg_h_close(v.h)
	v.h = nil
	return nil
}

func (w Widget) TypeName() string { return C.GoString(C.ssg_h_type(w.w)) }

func (w Widget) Text() string { return C.GoString(C.ssg_h_text(w.w)) }

func (w Widget) IsButton() bool { return C.ssg_h_is_button(w.w) != 0 }

func (w Widget) Children() []Widget { return widgets(C.ssg_h_children(w.w)) }

func (w Widget) Parent() (Widget, bool) {
	p := C.gtk_widget_get_parent(w.w)
	return Widget{w: p}, p != nil
}

func (w Widget) Click() error {
	if !w.IsButton() {
		return errors.New("rtev harness: widget is not a button")
	}
	C.ssg_h_button_click(w.w)
	return nil
}
