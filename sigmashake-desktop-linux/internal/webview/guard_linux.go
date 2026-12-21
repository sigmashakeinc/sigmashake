//go:build linux

package webview

/*
#cgo linux pkg-config: gtk+-3.0
#cgo !webkit2_41 pkg-config: webkit2gtk-4.0
#cgo webkit2_41 pkg-config: webkit2gtk-4.1

#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <gtk/gtk.h>
#include <webkit2/webkit2.h>

extern void goGuardTerminated(int reason);
extern void goGuardLoadFinished(char *uri);
extern char *goGuardLoadFailed(char *uri, char *domain, int code);
extern void goGuardScriptDone(uintptr_t handle, char *result);

#define GUARD_RELOAD 0
#define GUARD_LOAD_URI 1
#define GUARD_SHOW_HTML 2
#define GUARD_RUN_SCRIPT 3

static WebKitWebView *guardView = NULL;

static void onGuardTerminated(WebKitWebView *wv, WebKitWebProcessTerminationReason reason,
                              gpointer user_data) {
    goGuardTerminated((int)reason);
}

static void onGuardLoadChanged(WebKitWebView *wv, WebKitLoadEvent event, gpointer user_data) {
    if (event != WEBKIT_LOAD_FINISHED) {
        return;
    }
    const gchar *uri = webkit_web_view_get_uri(wv);
    char *dup = g_strdup(uri != NULL ? uri : "");
    goGuardLoadFinished(dup);
    g_free(dup);
}

static gboolean onGuardLoadFailed(WebKitWebView *wv, WebKitLoadEvent event, gchar *failing_uri,
                                  GError *error, gpointer user_data) {
    if (error == NULL || failing_uri == NULL) {
        return FALSE;
    }
    const gchar *domainName = g_quark_to_string(error->domain);
    char *dup = g_strdup(failing_uri);
    char *domain = g_strdup(domainName != NULL ? domainName : "");
    char *html = goGuardLoadFailed(dup, domain, (int)error->code);
    g_free(dup);
    g_free(domain);
    if (html == NULL) {
        return FALSE;
    }
    webkit_web_view_load_alternate_html(wv, html, failing_uri, NULL);
    free(html);
    return TRUE;
}

static WebKitWebView *findGuardWebView(GtkWidget *widget) {
    if (widget == NULL) {
        return NULL;
    }
    if (WEBKIT_IS_WEB_VIEW(widget)) {
        return WEBKIT_WEB_VIEW(widget);
    }
    if (GTK_IS_CONTAINER(widget)) {
        GList *children = gtk_container_get_children(GTK_CONTAINER(widget));
        WebKitWebView *found = NULL;
        for (GList *l = children; l != NULL; l = l->next) {
            found = findGuardWebView(GTK_WIDGET(l->data));
            if (found != NULL) {
                break;
            }
        }
        g_list_free(children);
        return found;
    }
    return NULL;
}

static gboolean connectGuard(gpointer user_data) {
    GList *tops = gtk_window_list_toplevels();
    for (GList *l = tops; l != NULL; l = l->next) {
        WebKitWebView *wv = findGuardWebView(GTK_WIDGET(l->data));
        if (wv == NULL || g_object_get_data(G_OBJECT(wv), "ssg-guard-wired") != NULL) {
            continue;
        }
        g_object_set_data(G_OBJECT(wv), "ssg-guard-wired", GINT_TO_POINTER(1));
        g_signal_connect(G_OBJECT(wv), "web-process-terminated", G_CALLBACK(onGuardTerminated), NULL);
        g_signal_connect(G_OBJECT(wv), "load-changed", G_CALLBACK(onGuardLoadChanged), NULL);
        g_signal_connect(G_OBJECT(wv), "load-failed", G_CALLBACK(onGuardLoadFailed), NULL);
        guardView = wv;
        g_object_add_weak_pointer(G_OBJECT(wv), (gpointer *)&guardView);
    }
    g_list_free(tops);
    return G_SOURCE_REMOVE;
}

static void scheduleGuardConnectC(void) {
    g_idle_add((GSourceFunc)connectGuard, NULL);
}

static void onGuardScriptFinished(GObject *source, GAsyncResult *res, gpointer user_data) {
    uintptr_t handle = (uintptr_t)user_data;
    char *text = NULL;
    GError *error = NULL;
#if WEBKIT_CHECK_VERSION(2, 40, 0)
    JSCValue *value = webkit_web_view_evaluate_javascript_finish(WEBKIT_WEB_VIEW(source), res, &error);
    if (value != NULL) {
        if (jsc_value_is_string(value)) {
            text = jsc_value_to_string(value);
        }
        g_object_unref(value);
    }
#else
    WebKitJavascriptResult *result =
        webkit_web_view_run_javascript_finish(WEBKIT_WEB_VIEW(source), res, &error);
    if (result != NULL) {
        JSCValue *value = webkit_javascript_result_get_js_value(result);
        if (value != NULL && jsc_value_is_string(value)) {
            text = jsc_value_to_string(value);
        }
        webkit_javascript_result_unref(result);
    }
#endif
    if (error != NULL) {
        g_error_free(error);
    }
    goGuardScriptDone(handle, text != NULL ? text : (char *)"");
    g_free(text);
}

typedef struct {
    int kind;
    char *text;
    uintptr_t handle;
} GuardJob;

static gboolean runGuardJob(gpointer data) {
    GuardJob *job = (GuardJob *)data;
    WebKitWebView *wv = guardView;
    int scriptStarted = 0;
    if (wv != NULL) {
        switch (job->kind) {
        case GUARD_RELOAD:
            webkit_web_view_reload(wv);
            break;
        case GUARD_LOAD_URI:
            webkit_web_view_load_uri(wv, job->text);
            break;
        case GUARD_SHOW_HTML:
            webkit_web_view_load_html(wv, job->text, NULL);
            break;
        case GUARD_RUN_SCRIPT:
#if WEBKIT_CHECK_VERSION(2, 40, 0)
            webkit_web_view_evaluate_javascript(wv, job->text, -1, NULL, NULL, NULL,
                                                onGuardScriptFinished, (gpointer)job->handle);
#else
            webkit_web_view_run_javascript(wv, job->text, NULL, onGuardScriptFinished,
                                           (gpointer)job->handle);
#endif
            scriptStarted = 1;
            break;
        }
    }
    if (job->kind == GUARD_RUN_SCRIPT && !scriptStarted) {
        goGuardScriptDone(job->handle, (char *)"");
    }
    free(job->text);
    free(job);
    return G_SOURCE_REMOVE;
}

static void postGuardJob(int kind, char *text, uintptr_t handle) {
    GuardJob *job = (GuardJob *)malloc(sizeof(GuardJob));
    job->kind = kind;
    job->text = text;
    job->handle = handle;
    g_idle_add((GSourceFunc)runGuardJob, job);
}

static unsigned guardMajorVersion(void) { return webkit_get_major_version(); }
static unsigned guardMinorVersion(void) { return webkit_get_minor_version(); }

static const char *guardNetworkDomain(void) { return g_quark_to_string(WEBKIT_NETWORK_ERROR); }
static const char *guardPolicyDomain(void) { return g_quark_to_string(WEBKIT_POLICY_ERROR); }
static const char *guardPluginDomain(void) { return g_quark_to_string(WEBKIT_PLUGIN_ERROR); }
static const char *guardGIODomain(void) { return g_quark_to_string(G_IO_ERROR); }
static int guardGIOCancelled(void) { return G_IO_ERROR_CANCELLED; }
static int guardNetworkCancelled(void) { return WEBKIT_NETWORK_ERROR_CANCELLED; }
*/
import "C"

func init() {
	scheduleGuardConnect = cgoScheduleGuardConnect
	cgoReloadView = func() { C.postGuardJob(C.GUARD_RELOAD, nil, 0) }
	cgoLoadURI = func(uri string) { C.postGuardJob(C.GUARD_LOAD_URI, C.CString(uri), 0) }
	cgoShowHTML = func(html string) { C.postGuardJob(C.GUARD_SHOW_HTML, C.CString(html), 0) }
	cgoRunScript = cgoRunGuardScript
	cgoEngineVersion = cgoGuardEngineVersion
}

func cgoScheduleGuardConnect() { C.scheduleGuardConnectC() }

func cgoRunGuardScript(script string, handle uintptr) {
	C.postGuardJob(C.GUARD_RUN_SCRIPT, C.CString(script), C.uintptr_t(handle))
}

func cgoGuardEngineVersion() (major, minor uint) {
	return uint(C.guardMajorVersion()), uint(C.guardMinorVersion())
}

func guardLinkedErrors() (network, policy, plugin, gio string, networkCancelled, gioCancelled int) {
	return C.GoString(C.guardNetworkDomain()), C.GoString(C.guardPolicyDomain()),
		C.GoString(C.guardPluginDomain()), C.GoString(C.guardGIODomain()),
		int(C.guardNetworkCancelled()), int(C.guardGIOCancelled())
}

//export goGuardTerminated
func goGuardTerminated(reason C.int) { handleWebProcessTerminated(int(reason)) }

//export goGuardLoadFinished
func goGuardLoadFinished(uri *C.char) { handleLoadFinished(C.GoString(uri)) }

//export goGuardLoadFailed
func goGuardLoadFailed(uri, domain *C.char, code C.int) *C.char {
	return guardCString(handleLoadFailed(C.GoString(uri), C.GoString(domain), int(code)))
}

//export goGuardScriptDone
func goGuardScriptDone(handle C.uintptr_t, result *C.char) {
	finishScript(uintptr(handle), C.GoString(result))
}

func guardCString(page string) *C.char {
	if page == "" {
		return nil
	}
	return C.CString(page)
}
