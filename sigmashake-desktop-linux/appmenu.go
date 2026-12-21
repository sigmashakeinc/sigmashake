package main

import (
	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
	"github.com/sigmashakeinc/ssg-desktop/internal/tray"
	"github.com/wailsapp/wails/v2/pkg/menu"
)

type menuActionRunner func(tray.Action)

func buildAppMenu(run menuActionRunner, devtools bool) *menu.Menu {
	item := func(m *menu.Menu, label string, a tray.Action) {
		m.AddText(label, nil, func(*menu.CallbackData) { run(a) })
	}
	root := menu.NewMenu()

	appM := root.AddSubmenu("SigmaShake Desktop")
	item(appM, "About SigmaShake Desktop", tray.ActionAbout)
	appM.AddSeparator()
	item(appM, "Quit", tray.ActionQuit)
	item(appM, "Quit and Stop SSG", tray.ActionQuitAndStop)

	fileM := root.AddSubmenu("File")
	item(fileM, "New Window", tray.ActionNewWindow)
	item(fileM, "Close Window", tray.ActionCloseWindow)

	viewM := root.AddSubmenu("View")
	item(viewM, "Reload Dashboard", tray.ActionReload)
	if devtools {
		viewM.AddSeparator()
		item(viewM, "Toggle Developer Tools", tray.ActionToggleDevTools)
	}

	winM := root.AddSubmenu("Window")
	item(winM, "Minimize", tray.ActionMinimize)
	item(winM, "Zoom", tray.ActionZoom)

	helpM := root.AddSubmenu("Help")
	item(helpM, "SigmaShake Help", tray.ActionDocs)
	item(helpM, "Privacy Policy", tray.ActionPrivacy)
	return root
}

func appMenuFor(app *App, devtools bool) *menu.Menu {
	if ws, _ := daemon.LoadWizardState(); !ws.SetupCompleted {
		return nil
	}
	actions := trayActions{app: app}
	return buildAppMenu(func(a tray.Action) { go actions.HandleTrayAction(a) }, devtools)
}
