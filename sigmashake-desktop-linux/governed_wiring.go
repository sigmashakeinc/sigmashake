package main

import (
	"context"
	"fmt"
	"os"

	"github.com/sigmashakeinc/ssg-desktop/internal/bookmarks"
	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/webview"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

var (
	governedStore = func() bookmarks.Store {
		return bookmarks.Store{
			Dir:       daemon.SigmashakeHome(),
			Sandboxed: ssfwInFlatpak(),
			Docs:      bookmarks.OpenSessionDocs,
			Log:       daemon.LogLinePublic,
		}
	}

	setSpawnDir = daemon.SetSpawnDir
)

const (
	governedTitle      = "Governed Folder"
	governedPickTitle  = "Choose the governed folder"
	governedFailedText = "Nothing was changed.\n\n"
	governedLaterText  = "SigmaShake Desktop keeps the folder. The ssg processes that are already running use it after the next start of SigmaShake Desktop."
)

func restoreGovernedFolder() {
	if f, ok := governedStore().Primary(context.Background()); ok {
		setSpawnDir(f.Path)
		daemon.LogLinePublic("governed folder: ssg starts in " + f.Path)
	}
}

func rememberGovernedFolder(dir string) (bookmarks.Folder, error) {
	f, err := governedStore().Record(context.Background(), dir)
	if err != nil {
		daemon.LogLinePublic("governed folder: not kept: " + err.Error())
		return bookmarks.Folder{}, err
	}
	setSpawnDir(f.Path)
	return f, nil
}

func (a *App) changeGovernedFolder() {
	show := func(kind runtime.DialogType, text string) {
		_, _ = messageDialog(a.ctx, runtime.MessageDialogOptions{Type: kind, Title: governedTitle, Message: text})
	}
	start := ""
	if cur, ok := governedStore().Primary(context.Background()); ok {
		start = cur.Path
	}
	picked, err := openDirDialog(a.ctx, runtime.OpenDialogOptions{Title: governedPickTitle, DefaultDirectory: start})
	if err != nil {
		daemon.LogLinePublic("governed folder: the picker failed: " + err.Error())
		show(runtime.WarningDialog, governedFailedText+err.Error())
		return
	}
	if picked == "" {
		return
	}
	f, err := rememberGovernedFolder(picked)
	if err != nil {
		show(runtime.WarningDialog, governedFailedText+err.Error())
		return
	}
	label := bookmarks.Label(&f, userHome())
	h := a.currentHandles()
	if h == nil || h.Adopted {
		show(runtime.InfoDialog, label+"\n\n"+governedLaterText)
		return
	}
	ran, err := a.switchGovernedServe(h)
	if !ran {
		show(runtime.InfoDialog, label+"\n\n"+governedLaterText)
		return
	}
	if err != nil {
		daemon.LogLinePublic("governed folder: ssg did not start again: " + err.Error())
		show(runtime.WarningDialog, label+"\n\nThe folder is kept, but ssg did not start again.\n\n"+err.Error())
		return
	}
	show(runtime.InfoDialog, label+"\n\nssg now works in this folder.")
}

func (a *App) switchGovernedServe(h *daemon.Handles) (ran bool, err error) {
	if !restartSidecarInProgress.CompareAndSwap(false, true) {
		return false, nil
	}
	defer restartSidecarInProgress.Store(false)
	stopOwnedServe(h, stopServeWait)
	next, err := daemonStart(a.ssgPath, daemon.SsgEnv())
	if err != nil {
		return true, err
	}
	a.useHandles(next)
	return true, nil
}

func (a *App) useHandles(next *daemon.Handles) {
	a.setHandles(next)
	webview.SetDashboardOrigin(fmt.Sprintf("http://127.0.0.1:%d", next.DashboardPort))
	a.armShellBridge(next.DashboardPort)
	if a.trayState != nil {
		a.trayState.UpdateHandles(next)
	}
}

func userHome() string {
	home, _ := os.UserHomeDir()
	return home
}
