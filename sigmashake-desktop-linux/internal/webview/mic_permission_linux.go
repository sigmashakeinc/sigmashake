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

extern int goHandleMicPermission(char *uri, char *kind);

static gboolean onMicPermissionRequest(WebKitWebView *web_view,
                                        WebKitPermissionRequest *request,
                                        gpointer user_data) {
    if (!WEBKIT_IS_USER_MEDIA_PERMISSION_REQUEST(request)) {
        webkit_permission_request_deny(request);
        return TRUE;
    }

    WebKitUserMediaPermissionRequest *umr =
        WEBKIT_USER_MEDIA_PERMISSION_REQUEST(request);
    gboolean isAudio = webkit_user_media_permission_is_for_audio_device(umr);
    gboolean isVideo = webkit_user_media_permission_is_for_video_device(umr);

    const char *kind;
    if (isAudio && !isVideo) {
        kind = "audio";
    } else if (isVideo && !isAudio) {
        kind = "video";
    } else if (isAudio && isVideo) {
        kind = "audio-video";
    } else {
        kind = "other";
    }

    const gchar *uri = webkit_web_view_get_uri(web_view);
    char *dupUri = g_strdup(uri ? uri : "");
    int allow = goHandleMicPermission(dupUri, (char *)kind);
    g_free(dupUri);

    if (allow) {
        webkit_permission_request_allow(request);
    } else {
        webkit_permission_request_deny(request);
    }
    return TRUE;
}

static WebKitWebView *findWebViewForMic(GtkWidget *widget) {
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
            found = findWebViewForMic(GTK_WIDGET(l->data));
            if (found != NULL) {
                break;
            }
        }
        g_list_free(children);
        return found;
    }
    return NULL;
}

static gboolean connectMicPermissionHandler(gpointer user_data) {
    GList *tops = gtk_window_list_toplevels();
    for (GList *l = tops; l != NULL; l = l->next) {
        WebKitWebView *wv = findWebViewForMic(GTK_WIDGET(l->data));
        if (wv == NULL) {
            continue;
        }
        if (g_object_get_data(G_OBJECT(wv), "ssg-micperm-wired") != NULL) {
            continue;
        }
        g_object_set_data(G_OBJECT(wv), "ssg-micperm-wired", GINT_TO_POINTER(1));
        WebKitSettings *settings = webkit_web_view_get_settings(wv);
        if (settings != NULL) {
            webkit_settings_set_enable_media_stream(settings, TRUE);
        }
        g_signal_connect(G_OBJECT(wv), "permission-request",
                         G_CALLBACK(onMicPermissionRequest), NULL);
    }
    g_list_free(tops);
    return G_SOURCE_REMOVE;
}

static void scheduleMicPermissionConnectC(void) {
    g_idle_add((GSourceFunc)connectMicPermissionHandler, NULL);
}
*/
import "C"

func init() {
	scheduleMicPermissionConnect = cgoScheduleMicPermissionConnect
}

func cgoScheduleMicPermissionConnect() { C.scheduleMicPermissionConnectC() }

//export goHandleMicPermission
func goHandleMicPermission(uri *C.char, kind *C.char) C.int {
	return C.int(boolToInt(handleMicPermissionRequest(C.GoString(uri), C.GoString(kind))))
}
