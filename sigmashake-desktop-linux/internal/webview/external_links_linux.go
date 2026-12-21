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

extern int goHandleNavigation(char *uri);

extern char *goRetryTarget(char *uri);

extern int goNavButton(int button, int can_back, int can_forward);

#define NAV_NONE 0
#define NAV_BACK 2
#define NAV_FORWARD 3

static gboolean onButtonEvent(GtkWidget *widget,
                              GdkEventButton *event,
                              gpointer user_data) {
    WebKitWebView *wv = WEBKIT_WEB_VIEW(widget);
    int act = goNavButton((int)event->button,
                          webkit_web_view_can_go_back(wv),
                          webkit_web_view_can_go_forward(wv));
    if (act == NAV_NONE) {
        return FALSE;
    }
    if (event->type == GDK_BUTTON_PRESS) {
        if (act == NAV_BACK) {
            webkit_web_view_go_back(wv);
        } else if (act == NAV_FORWARD) {
            webkit_web_view_go_forward(wv);
        }
    }
    return TRUE;
}

static gboolean onDecidePolicy(WebKitWebView *web_view,
                               WebKitPolicyDecision *decision,
                               WebKitPolicyDecisionType type,
                               gpointer user_data) {
    if (type != WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION &&
        type != WEBKIT_POLICY_DECISION_TYPE_NEW_WINDOW_ACTION) {
        return FALSE;
    }

    WebKitNavigationPolicyDecision *nav =
        WEBKIT_NAVIGATION_POLICY_DECISION(decision);
    WebKitNavigationAction *action =
        webkit_navigation_policy_decision_get_navigation_action(nav);
    if (action == NULL) {
        return FALSE;
    }
    WebKitURIRequest *req = webkit_navigation_action_get_request(action);
    if (req == NULL) {
        return FALSE;
    }
    const gchar *uri = webkit_uri_request_get_uri(req);
    if (uri == NULL) {
        return FALSE;
    }

    if (type == WEBKIT_POLICY_DECISION_TYPE_NAVIGATION_ACTION &&
        webkit_navigation_action_get_navigation_type(action) == WEBKIT_NAVIGATION_TYPE_LINK_CLICKED) {
        char *retryUri = g_strdup(uri);
        char *target = goRetryTarget(retryUri);
        g_free(retryUri);
        if (target != NULL) {
            webkit_policy_decision_ignore(decision);
            webkit_web_view_load_uri(web_view, target);
            free(target);
            return TRUE;
        }
    }

    char *dup = g_strdup(uri);
    int handled = goHandleNavigation(dup);
    g_free(dup);
    if (!handled) {
        return FALSE;
    }
    webkit_policy_decision_ignore(decision);
    return TRUE;
}

static WebKitWebView *findWebView(GtkWidget *widget) {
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
            found = findWebView(GTK_WIDGET(l->data));
            if (found != NULL) {
                break;
            }
        }
        g_list_free(children);
        return found;
    }
    return NULL;
}

static gboolean connectExternalLinkHandler(gpointer user_data) {
    GList *tops = gtk_window_list_toplevels();
    for (GList *l = tops; l != NULL; l = l->next) {
        WebKitWebView *wv = findWebView(GTK_WIDGET(l->data));
        if (wv == NULL) {
            continue;
        }
        if (g_object_get_data(G_OBJECT(wv), "ssg-extlink-wired") != NULL) {
            continue;
        }
        g_object_set_data(G_OBJECT(wv), "ssg-extlink-wired", GINT_TO_POINTER(1));
        g_signal_connect(G_OBJECT(wv), "decide-policy",
                         G_CALLBACK(onDecidePolicy), NULL);
        g_signal_connect(G_OBJECT(wv), "button-press-event",
                         G_CALLBACK(onButtonEvent), NULL);
        g_signal_connect(G_OBJECT(wv), "button-release-event",
                         G_CALLBACK(onButtonEvent), NULL);
    }
    g_list_free(tops);
    return G_SOURCE_REMOVE;
}

static void scheduleConnect(void) {
    g_idle_add((GSourceFunc)connectExternalLinkHandler, NULL);
}
*/
import "C"

func init() {
	scheduleConnect = cgoScheduleConnect
}

func cgoScheduleConnect() { C.scheduleConnect() }

//export goNavButton
func goNavButton(button, canBack, canForward C.int) C.int {
	return C.int(navButtonAction(int(button), canBack != 0, canForward != 0))
}

//export goRetryTarget
func goRetryTarget(uri *C.char) *C.char {
	return guardCString(handleRetryTarget(C.GoString(uri)))
}

//export goHandleNavigation
func goHandleNavigation(uri *C.char) C.int {
	return C.int(boolToInt(handleNavigation(C.GoString(uri))))
}
