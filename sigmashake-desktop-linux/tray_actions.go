package main

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/tray"
	"github.com/sigmashakeinc/ssg-desktop/internal/update"
	"github.com/wailsapp/wails/v2/pkg/runtime"
	"sigmashake.com/ssfw/generated/ssfw"
)

var (
	runAction = ssfw.RunAction

	messageDialog = runtime.MessageDialog

	rollbackCheck = update.RollbackCheck
	rollbackRun   = update.RollbackRun

	stopOwnedServe = daemon.StopOwned
)

const stopServeWait = 3 * time.Second

var hostOnlyActions = map[tray.Action]func(ssfwActions, context.Context) error{
	tray.ActionNewWindow:      ssfwActions.NewWindow,
	tray.ActionCloseWindow:    ssfwActions.CloseWindow,
	tray.ActionMinimize:       ssfwActions.Minimize,
	tray.ActionZoom:           ssfwActions.Zoom,
	tray.ActionToggleDevTools: ssfwActions.ToggleDevtools,
	tray.ActionQuitAndStop:    ssfwActions.QuitAndStop,
	tray.ActionRollback:       ssfwActions.Rollback,

	tray.ActionKeepSessionsToggle: ssfwActions.KeepSessionsToggle,

	tray.ActionChangeGovernedFolder: ssfwActions.ChangeGovernedFolder,
}

type trayActions struct{ app *App }

func (t trayActions) HandleTrayAction(action tray.Action) {
	if action == tray.ActionShowWindow {
		handleAppAction(t.app, action)
		return
	}
	ctx, actions := t.app.ssfwContext(), ssfwActions{app: t.app}
	err := runAction(ctx, actions, ssfw.Action(action))
	if direct, ok := hostOnlyActions[action]; ok && errors.Is(err, ssfw.ErrActionUnsupported) {
		err = direct(actions, ctx)
	}
	if err != nil {
		daemon.LogLinePublic("tray action " + string(action) + " failed: " + err.Error())
	}
}

func (a *App) quitAndStop() {
	if stopOwnedServe(a.currentHandles(), stopServeWait) {
		daemon.LogLinePublic("quit-and-stop: stopped the ssg processes that this shell started")
	} else {
		daemon.LogLinePublic("quit-and-stop: no ssg process of this shell to stop (none started, or adopted)")
	}
	daemon.ReleaseSingleInstanceLock()
	quitApp(a.ctx)
}

const (
	rollbackTitle        = "Roll Back SigmaShake Desktop"
	rollbackFlatpakText  = "This install is managed by Flatpak. SigmaShake Desktop cannot replace its own files here.\n\nUse Flatpak to go back to an earlier version."
	rollbackConfirmYes   = "Roll Back"
	rollbackConfirmNo    = "Cancel"
	rollbackFailedPrefix = "Nothing was changed.\n\n"
)

func (a *App) rollbackFromTray() {
	show := func(kind runtime.DialogType, text string) {
		_, _ = messageDialog(a.ctx, runtime.MessageDialogOptions{Type: kind, Title: rollbackTitle, Message: text})
	}
	if ssfwInFlatpak() {
		show(runtime.InfoDialog, rollbackFlatpakText)
		return
	}
	res, err := rollbackCheck()
	if err != nil {
		daemon.LogLinePublic("rollback: refused: " + err.Error())
		show(runtime.WarningDialog, rollbackFailedPrefix+err.Error())
		return
	}
	answer, _ := messageDialog(a.ctx, runtime.MessageDialogOptions{
		Type:          runtime.QuestionDialog,
		Title:         rollbackTitle,
		Message:       fmt.Sprintf("Go back to version %s? You have version %s.\n\nSigmaShake Desktop quits when the rollback is done. Open it again to use the old version.", res.PreviousVersion, Version),
		Buttons:       []string{rollbackConfirmYes, rollbackConfirmNo},
		DefaultButton: rollbackConfirmNo,
		CancelButton:  rollbackConfirmNo,
	})
	if answer != rollbackConfirmYes {
		return
	}
	res, err = rollbackRun()
	if err != nil {
		daemon.LogLinePublic("rollback: failed: " + err.Error())
		show(runtime.WarningDialog, rollbackFailedPrefix+err.Error())
		return
	}
	daemon.LogLinePublic("rollback: restored " + res.PreviousVersion)
	show(runtime.InfoDialog, fmt.Sprintf("Restored version %s. SigmaShake Desktop quits now. Open it again to use that version.", res.PreviousVersion))
	stopOwnedServe(a.currentHandles(), stopServeWait)
	daemon.ReleaseSingleInstanceLock()
	quitApp(a.ctx)
}
