//go:build linux

package ssfwview

/*
#cgo linux pkg-config: gtk+-3.0
#cgo !webkit2_41 pkg-config: webkit2gtk-4.0
#cgo webkit2_41 pkg-config: webkit2gtk-4.1

#include <stdint.h>
#include <stdlib.h>
#include <string.h>
#include <gtk/gtk.h>
#include <webkit2/webkit2.h>

extern void goSsfwMessage(char *body, char *pageURI, uintptr_t view);
extern void goSsfwInstallDone(uintptr_t handle, int ok);

#define SSFW_PEEK_BYTES (16 * 1024 * 1024 + 16 * 1024 + 1 + 33)

static void onSsfwMessage(WebKitUserContentManager *manager,
                          WebKitJavascriptResult *result,
                          gpointer user_data) {
    char *body = NULL;
    if (result != NULL) {
        JSCValue *value = webkit_javascript_result_get_js_value(result);
        if (value != NULL && jsc_value_is_string(value)) {
            char *text = jsc_value_to_string(value);
            if (text != NULL) {
                body = g_strndup(text, SSFW_PEEK_BYTES);
                g_free(text);
            }
        }
    }
    WebKitWebView *wv = WEBKIT_WEB_VIEW(user_data);
    const gchar *uri = webkit_web_view_get_uri(wv);
    char *dupUri = g_strdup(uri != NULL ? uri : "");
    char *dupBody = body != NULL ? body : g_strdup("");
    goSsfwMessage(dupBody, dupUri, (uintptr_t)g_object_ref(wv));
    g_free(dupBody);
    g_free(dupUri);
}

static WebKitWebView *findWebViewForSsfw(GtkWidget *widget) {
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
            found = findWebViewForSsfw(GTK_WIDGET(l->data));
            if (found != NULL) {
                break;
            }
        }
        g_list_free(children);
        return found;
    }
    return NULL;
}

typedef struct {
    uintptr_t handle;
    char *script;
} SsfwInstallJob;

static void runSsfwScriptNow(WebKitWebView *wv, const char *script) {
#if WEBKIT_CHECK_VERSION(2, 40, 0)
    webkit_web_view_evaluate_javascript(wv, script, -1, NULL, NULL, NULL, NULL, NULL);
#else
    webkit_web_view_run_javascript(wv, script, NULL, NULL, NULL);
#endif
}

static WebKitWebView *findAnyWebViewForSsfw(void) {
    WebKitWebView *wv = NULL;
    GList *tops = gtk_window_list_toplevels();
    for (GList *l = tops; l != NULL && wv == NULL; l = l->next) {
        wv = findWebViewForSsfw(GTK_WIDGET(l->data));
    }
    g_list_free(tops);
    return wv;
}

static int ensureFrameScript(WebKitWebView *wv, WebKitUserContentManager *ucm, const char *script) {
    if (script == NULL || script[0] == '\0') {
        return 0;
    }
    if (g_object_get_data(G_OBJECT(ucm), "ssfw-frame-script") == NULL) {
        WebKitUserScript *us = webkit_user_script_new(
            script, WEBKIT_USER_CONTENT_INJECT_TOP_FRAME,
            WEBKIT_USER_SCRIPT_INJECT_AT_DOCUMENT_START, NULL, NULL);
        webkit_user_content_manager_add_script(ucm, us);
        webkit_user_script_unref(us);
        g_object_set_data(G_OBJECT(ucm), "ssfw-frame-script", GINT_TO_POINTER(1));
    }
    runSsfwScriptNow(wv, script);
    return 1;
}

static gboolean installSsfwHandler(gpointer data) {
    SsfwInstallJob *job = (SsfwInstallJob *)data;
    uintptr_t handle = job->handle;
    int ok = 0;
    WebKitWebView *wv = findAnyWebViewForSsfw();
    WebKitUserContentManager *ucm =
        wv != NULL ? webkit_web_view_get_user_content_manager(wv) : NULL;
    if (ucm != NULL) {
        if (g_object_get_data(G_OBJECT(ucm), "ssfw-connected") == NULL) {
            g_object_set_data(G_OBJECT(ucm), "ssfw-connected", GINT_TO_POINTER(1));
            g_signal_connect_object(G_OBJECT(ucm), "script-message-received::ssfw",
                                    G_CALLBACK(onSsfwMessage), wv, 0);
        }
        if (g_object_get_data(G_OBJECT(ucm), "ssfw-registered") == NULL &&
            webkit_user_content_manager_register_script_message_handler(ucm, "ssfw")) {
            g_object_set_data(G_OBJECT(ucm), "ssfw-registered", GINT_TO_POINTER(1));
        }
        ok = g_object_get_data(G_OBJECT(ucm), "ssfw-registered") != NULL;
        if (ok) {
            ok = ensureFrameScript(wv, ucm, job->script);
        }
    }
    free(job->script);
    free(job);
    goSsfwInstallDone(handle, ok);
    return G_SOURCE_REMOVE;
}

static void scheduleSsfwInstall(uintptr_t handle, char *script) {
    SsfwInstallJob *job = (SsfwInstallJob *)malloc(sizeof(SsfwInstallJob));
    job->handle = handle;
    job->script = script;
    g_idle_add((GSourceFunc)installSsfwHandler, job);
}

static gboolean installFrameGuard(gpointer data) {
    SsfwInstallJob *job = (SsfwInstallJob *)data;
    uintptr_t handle = job->handle;
    int ok = 0;
    WebKitWebView *wv = findAnyWebViewForSsfw();
    WebKitUserContentManager *ucm =
        wv != NULL ? webkit_web_view_get_user_content_manager(wv) : NULL;
    if (ucm != NULL) {
        ok = ensureFrameScript(wv, ucm, job->script);
    }
    free(job->script);
    free(job);
    goSsfwInstallDone(handle, ok);
    return G_SOURCE_REMOVE;
}

static void scheduleFrameGuardInstall(uintptr_t handle, char *script) {
    SsfwInstallJob *job = (SsfwInstallJob *)malloc(sizeof(SsfwInstallJob));
    job->handle = handle;
    job->script = script;
    g_idle_add_full(G_PRIORITY_HIGH, (GSourceFunc)installFrameGuard, job, NULL);
}

typedef struct {
    WebKitWebView *view;
    char *script;
} SsfwReplyJob;

static gboolean runSsfwReply(gpointer data) {
    SsfwReplyJob *job = (SsfwReplyJob *)data;
    if (job->script != NULL && job->script[0] != '\0') {
#if WEBKIT_CHECK_VERSION(2, 40, 0)
        webkit_web_view_evaluate_javascript(job->view, job->script, -1, NULL, NULL,
                                            NULL, NULL, NULL);
#else
        webkit_web_view_run_javascript(job->view, job->script, NULL, NULL, NULL);
#endif
    }
    g_object_unref(job->view);
    free(job->script);
    free(job);
    return G_SOURCE_REMOVE;
}

static void scheduleSsfwReply(uintptr_t view, char *script) {
    SsfwReplyJob *job = (SsfwReplyJob *)malloc(sizeof(SsfwReplyJob));
    job->view = (WebKitWebView *)view;
    job->script = script;
    g_idle_add((GSourceFunc)runSsfwReply, job);
}
*/
import "C"

func init() {
	scheduleInstall = cgoScheduleInstall
	scheduleGuardInstall = cgoScheduleGuardInstall
	scheduleReply = cgoScheduleReply
}

func cgoScheduleInstall(done func(ok bool)) {
	C.scheduleSsfwInstall(C.uintptr_t(newJobHandle(done)), C.CString(wrapperScript()))
}

func cgoScheduleGuardInstall(done func(ok bool)) {
	C.scheduleFrameGuardInstall(C.uintptr_t(newJobHandle(done)), C.CString(wrapperScript()))
}

func cgoScheduleReply(token uintptr, script string) {
	C.scheduleSsfwReply(C.uintptr_t(token), C.CString(script))
}

//export goSsfwInstallDone
func goSsfwInstallDone(handle C.uintptr_t, ok C.int) {
	completeJob(uintptr(handle), ok != 0)
}

//export goSsfwMessage
func goSsfwMessage(body *C.char, pageURI *C.char, view C.uintptr_t) {
	handleMessage(C.GoString(body), C.GoString(pageURI), uintptr(view))
}
