//go:build linux

package webview

/*
#cgo linux pkg-config: gtk+-3.0
#cgo !webkit2_41 pkg-config: webkit2gtk-4.0
#cgo webkit2_41 pkg-config: webkit2gtk-4.1

#include <gtk/gtk.h>
#include <webkit2/webkit2.h>

static WebKitWebView *findWebViewForDevtools(GtkWidget *widget) {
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
            found = findWebViewForDevtools(GTK_WIDGET(l->data));
            if (found != NULL) {
                break;
            }
        }
        g_list_free(children);
        return found;
    }
    return NULL;
}

static gboolean devtoolsEnableExtras(gpointer user_data) {
    GList *tops = gtk_window_list_toplevels();
    for (GList *l = tops; l != NULL; l = l->next) {
        WebKitWebView *wv = findWebViewForDevtools(GTK_WIDGET(l->data));
        if (wv == NULL) {
            continue;
        }
        WebKitSettings *settings = webkit_web_view_get_settings(wv);
        if (settings != NULL) {
            webkit_settings_set_enable_developer_extras(settings, TRUE);
        }
    }
    g_list_free(tops);
    return G_SOURCE_REMOVE;
}

static gboolean devtoolsToggle(gpointer user_data) {
    GList *tops = gtk_window_list_toplevels();
    for (GList *l = tops; l != NULL; l = l->next) {
        WebKitWebView *wv = findWebViewForDevtools(GTK_WIDGET(l->data));
        if (wv == NULL) {
            continue;
        }
        WebKitWebInspector *inspector = webkit_web_view_get_inspector(wv);
        if (inspector == NULL) {
            continue;
        }
        if (webkit_web_inspector_get_web_view(inspector) != NULL) {
            webkit_web_inspector_close(inspector);
        } else {
            webkit_web_inspector_show(inspector);
        }
        break;
    }
    g_list_free(tops);
    return G_SOURCE_REMOVE;
}

static void scheduleDevtoolsExtrasC(void) {
    g_idle_add((GSourceFunc)devtoolsEnableExtras, NULL);
}

static void scheduleDevtoolsToggleC(void) {
    g_idle_add((GSourceFunc)devtoolsToggle, NULL);
}
*/
import "C"

func init() {
	scheduleDevtoolsSettings = func() { C.scheduleDevtoolsExtrasC() }
	scheduleDevtoolsToggle = func() { C.scheduleDevtoolsToggleC() }
}
