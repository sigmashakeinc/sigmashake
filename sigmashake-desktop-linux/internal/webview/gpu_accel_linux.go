//go:build linux

package webview

/*
#cgo linux pkg-config: gtk+-3.0
#cgo !webkit2_41 pkg-config: webkit2gtk-4.0
#cgo webkit2_41 pkg-config: webkit2gtk-4.1

#include <gtk/gtk.h>
#include <webkit2/webkit2.h>

extern void goGpuAccelReadback(int requestedOn, int readback);

static WebKitWebView *findWebViewForGpuAccel(GtkWidget *widget) {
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
            found = findWebViewForGpuAccel(GTK_WIDGET(l->data));
            if (found != NULL) {
                break;
            }
        }
        g_list_free(children);
        return found;
    }
    return NULL;
}

static gboolean applyHardwareAccelPolicy(gpointer user_data) {
    int always = GPOINTER_TO_INT(user_data);
    WebKitHardwareAccelerationPolicy policy = always
        ? WEBKIT_HARDWARE_ACCELERATION_POLICY_ALWAYS
        : WEBKIT_HARDWARE_ACCELERATION_POLICY_NEVER;

    int reported = 0;
    GList *tops = gtk_window_list_toplevels();
    for (GList *l = tops; l != NULL; l = l->next) {
        WebKitWebView *wv = findWebViewForGpuAccel(GTK_WIDGET(l->data));
        if (wv == NULL) {
            continue;
        }
        WebKitSettings *settings = webkit_web_view_get_settings(wv);
        if (settings != NULL) {
            webkit_settings_set_hardware_acceleration_policy(settings, policy);
            if (!reported) {
                reported = 1;
                goGpuAccelReadback(always ? 1 : 0, (int)webkit_settings_get_hardware_acceleration_policy(settings));
            }
        }
    }
    g_list_free(tops);
    return G_SOURCE_REMOVE;
}

static void scheduleHardwareAccelConnectC(int always) {
    g_idle_add((GSourceFunc)applyHardwareAccelPolicy, GINT_TO_POINTER(always));
}
*/
import "C"

func init() {
	scheduleHardwareAccelConnect = cgoScheduleHardwareAccelConnect
}

func cgoScheduleHardwareAccelConnect(always bool) {
	C.scheduleHardwareAccelConnectC(C.int(boolToInt(always)))
}

//export goGpuAccelReadback
func goGpuAccelReadback(requestedOn C.int, readback C.int) {
	RecordGPUAccelReadback(requestedOn != 0, int(readback))
}
