//go:build linux

package winopts

/*
#cgo linux pkg-config: gtk+-3.0

#include <gtk/gtk.h>

static int screenIsComposited(void) {
    if (!gtk_init_check(NULL, NULL)) {
        return 0;
    }
    GdkScreen *screen = gdk_screen_get_default();
    if (screen == NULL) {
        return 0;
    }
    return gdk_screen_get_rgba_visual(screen) != NULL && gdk_screen_is_composited(screen);
}
*/
import "C"

import "runtime"

func ScreenComposited() bool {
	runtime.LockOSThread()
	return C.screenIsComposited() == 1
}
