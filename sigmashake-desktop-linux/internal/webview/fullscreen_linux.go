//go:build linux

package webview

/*
#cgo linux pkg-config: gtk+-3.0
#cgo !webkit2_41 pkg-config: webkit2gtk-4.0
#cgo webkit2_41 pkg-config: webkit2gtk-4.1

#include <gtk/gtk.h>
#include <gdk/gdk.h>
#include <webkit2/webkit2.h>

extern int goFullscreenKey(unsigned int keyval, unsigned int state);

static gboolean fsOnKeyPress(GtkWidget *widget, GdkEventKey *event,
                             gpointer user_data) {
    if (!goFullscreenKey(event->keyval, event->state)) {
        return FALSE;
    }
    GdkWindow *gdk_win = gtk_widget_get_window(widget);
    if (gdk_win == NULL) {
        return FALSE;
    }
    GdkWindowState st = gdk_window_get_state(gdk_win);
    if (st & GDK_WINDOW_STATE_FULLSCREEN) {
        gtk_window_unfullscreen(GTK_WINDOW(widget));
    } else {
        gtk_window_fullscreen(GTK_WINDOW(widget));
    }
    return TRUE;
}

static gboolean fsHasWebView(GtkWidget *widget) {
    if (widget == NULL) {
        return FALSE;
    }
    if (WEBKIT_IS_WEB_VIEW(widget)) {
        return TRUE;
    }
    if (GTK_IS_CONTAINER(widget)) {
        GList *children = gtk_container_get_children(GTK_CONTAINER(widget));
        gboolean found = FALSE;
        for (GList *l = children; l != NULL; l = l->next) {
            if (fsHasWebView(GTK_WIDGET(l->data))) {
                found = TRUE;
                break;
            }
        }
        g_list_free(children);
        return found;
    }
    return FALSE;
}

static gboolean fsConnect(gpointer user_data) {
    GList *tops = gtk_window_list_toplevels();
    for (GList *l = tops; l != NULL; l = l->next) {
        GtkWidget *top = GTK_WIDGET(l->data);
        if (!GTK_IS_WINDOW(top) || !fsHasWebView(top)) {
            continue;
        }
        if (g_object_get_data(G_OBJECT(top), "ssg-fullscreen-wired") != NULL) {
            continue;
        }
        g_object_set_data(G_OBJECT(top), "ssg-fullscreen-wired",
                          GINT_TO_POINTER(1));
        g_signal_connect(G_OBJECT(top), "key-press-event",
                         G_CALLBACK(fsOnKeyPress), NULL);
    }
    g_list_free(tops);
    return G_SOURCE_REMOVE;
}

static void fsSchedule(void) {
    g_idle_add((GSourceFunc)fsConnect, NULL);
}
*/
import "C"

func init() {
	scheduleFullscreen = cgoScheduleFullscreen
}

func cgoScheduleFullscreen() { C.fsSchedule() }

//export goFullscreenKey
func goFullscreenKey(keyval C.uint, state C.uint) C.int {
	if isFullscreenKey(uint32(keyval), uint32(state)) {
		return 1
	}
	return 0
}
