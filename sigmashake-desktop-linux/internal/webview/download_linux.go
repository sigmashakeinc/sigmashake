//go:build linux

package webview

/*
#cgo linux pkg-config: gtk+-3.0
#cgo !webkit2_41 pkg-config: webkit2gtk-4.0
#cgo webkit2_41 pkg-config: webkit2gtk-4.1

#include <stdlib.h>
#include <string.h>
#include <gtk/gtk.h>
#include <webkit2/webkit2.h>

extern char *goDownloadDecide(char *suggested, char *uri, void *parent);

extern int goIsAttachment(char *header);

static char *ssgRunSaveDialog(void *parent, const char *name) {
    GtkWidget *dlg = gtk_file_chooser_dialog_new(
        "Save File", (GtkWindow *)parent, GTK_FILE_CHOOSER_ACTION_SAVE,
        "_Cancel", GTK_RESPONSE_CANCEL,
        "_Save", GTK_RESPONSE_ACCEPT, NULL);
    gtk_file_chooser_set_do_overwrite_confirmation(GTK_FILE_CHOOSER(dlg), TRUE);
    gtk_file_chooser_set_current_name(GTK_FILE_CHOOSER(dlg), name);
    char *out = NULL;
    if (gtk_dialog_run(GTK_DIALOG(dlg)) == GTK_RESPONSE_ACCEPT) {
        char *f = gtk_file_chooser_get_filename(GTK_FILE_CHOOSER(dlg));
        if (f != NULL) {
            out = strdup(f);
            g_free(f);
        }
    }
    gtk_widget_destroy(dlg);
    return out;
}

static gboolean onDownloadDecideDestination(WebKitDownload *download,
                                            const gchar *suggested,
                                            gpointer user_data) {
    WebKitURIRequest *req = webkit_download_get_request(download);
    const gchar *uri = req != NULL ? webkit_uri_request_get_uri(req) : NULL;
    GtkWindow *parent = NULL;
    WebKitWebView *wv = webkit_download_get_web_view(download);
    if (wv != NULL) {
        GtkWidget *top = gtk_widget_get_toplevel(GTK_WIDGET(wv));
        if (top != NULL && GTK_IS_WINDOW(top)) {
            parent = GTK_WINDOW(top);
        }
    }
    char *dest = goDownloadDecide((char *)suggested, (char *)uri, parent);
    if (dest == NULL) {
        webkit_download_cancel(download);
        return TRUE;
    }
    webkit_download_set_allow_overwrite(download, TRUE);
    webkit_download_set_destination(download, dest);
    free(dest);
    return TRUE;
}

static void onDownloadStarted(WebKitWebContext *ctx, WebKitDownload *download,
                              gpointer user_data) {
    g_signal_connect(G_OBJECT(download), "decide-destination",
                     G_CALLBACK(onDownloadDecideDestination), NULL);
}

static gboolean onDownloadDecidePolicy(WebKitWebView *web_view,
                                       WebKitPolicyDecision *decision,
                                       WebKitPolicyDecisionType type,
                                       gpointer user_data) {
    if (type != WEBKIT_POLICY_DECISION_TYPE_RESPONSE) {
        return FALSE;
    }
    WebKitResponsePolicyDecision *rd = WEBKIT_RESPONSE_POLICY_DECISION(decision);
    WebKitURIResponse *resp = webkit_response_policy_decision_get_response(rd);
    if (resp == NULL) {
        return FALSE;
    }
    SoupMessageHeaders *headers = webkit_uri_response_get_http_headers(resp);
    if (headers == NULL) {
        return FALSE;
    }
    const char *cd = soup_message_headers_get_one(headers, "Content-Disposition");
    if (cd == NULL || !goIsAttachment((char *)cd)) {
        return FALSE;
    }
    webkit_policy_decision_download(decision);
    return TRUE;
}

static WebKitWebView *dlFindWebView(GtkWidget *widget) {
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
            found = dlFindWebView(GTK_WIDGET(l->data));
            if (found != NULL) {
                break;
            }
        }
        g_list_free(children);
        return found;
    }
    return NULL;
}

static gboolean connectDownloadHandler(gpointer user_data) {
    GList *tops = gtk_window_list_toplevels();
    for (GList *l = tops; l != NULL; l = l->next) {
        WebKitWebView *wv = dlFindWebView(GTK_WIDGET(l->data));
        if (wv == NULL) {
            continue;
        }
        if (g_object_get_data(G_OBJECT(wv), "ssg-download-wired") == NULL) {
            g_object_set_data(G_OBJECT(wv), "ssg-download-wired", GINT_TO_POINTER(1));
            g_signal_connect(G_OBJECT(wv), "decide-policy",
                             G_CALLBACK(onDownloadDecidePolicy), NULL);
        }
        WebKitWebContext *ctx = webkit_web_view_get_context(wv);
        if (ctx != NULL &&
            g_object_get_data(G_OBJECT(ctx), "ssg-download-wired") == NULL) {
            g_object_set_data(G_OBJECT(ctx), "ssg-download-wired", GINT_TO_POINTER(1));
            g_signal_connect(G_OBJECT(ctx), "download-started",
                             G_CALLBACK(onDownloadStarted), NULL);
        }
    }
    g_list_free(tops);
    return G_SOURCE_REMOVE;
}

static void scheduleDownloadWire(void) {
    g_idle_add((GSourceFunc)connectDownloadHandler, NULL);
}
*/
import "C"

import "unsafe"

func init() {
	scheduleDownloadConnect = cgoScheduleDownloadConnect
}

func cgoScheduleDownloadConnect() { C.scheduleDownloadWire() }

var downloadDialog = nativeSaveDialog

func nativeSaveDialog(parent unsafe.Pointer, name string) string {
	cn := C.CString(name)
	defer C.free(unsafe.Pointer(cn))
	out := C.ssgRunSaveDialog(parent, cn)
	if out == nil {
		return ""
	}
	defer C.free(unsafe.Pointer(out))
	return C.GoString(out)
}

//export goDownloadDecide
func goDownloadDecide(suggested, uri *C.char, parent unsafe.Pointer) *C.char {
	dest, ok := DecideDownload(C.GoString(suggested), C.GoString(uri), func(name string) string {
		return downloadDialog(parent, name)
	})
	if !ok {
		return nil
	}
	return C.CString(dest)
}

//export goIsAttachment
func goIsAttachment(header *C.char) C.int {
	return C.int(boolToInt(IsAttachmentDisposition(C.GoString(header))))
}
