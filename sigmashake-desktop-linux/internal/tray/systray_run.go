package tray

import (
	"context"
	"log"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"fyne.io/systray"
	"github.com/sigmashakeinc/ssg-desktop/internal/appicon"
	"github.com/sigmashakeinc/ssg-desktop/internal/daemon"
)

type trayBackend interface {
	SetTitle(title string)
	SetTooltip(tooltip string)
	SetIcon(iconBytes []byte)
	AddMenuItem(title, tooltip string) trayItem
	AddSeparator()
	ResetMenu()
	Run(onReady, onExit func())
	Quit()
}

type trayItem interface {
	Enable()
	Disable()
	Hide()
	Show()
	Clicked() <-chan struct{}
}

type systrayBackend struct{}

func (systrayBackend) SetTitle(title string)     { systray.SetTitle(title) }
func (systrayBackend) SetTooltip(tooltip string) { systray.SetTooltip(tooltip) }
func (systrayBackend) SetIcon(iconBytes []byte)  { systray.SetIcon(iconBytes) }
func (systrayBackend) AddMenuItem(title, tooltip string) trayItem {
	return systrayItem{item: systray.AddMenuItem(title, tooltip)}
}
func (systrayBackend) AddSeparator() { systray.AddSeparator() }
func (systrayBackend) ResetMenu()    { systray.ResetMenu() }
func (systrayBackend) Run(onReady, onExit func()) {
	start, _ := systray.RunWithExternalLoop(onReady, onExit)
	start()
}
func (systrayBackend) Quit() { systray.Quit() }

type systrayItem struct {
	item *systray.MenuItem
}

func (s systrayItem) Enable()                  { s.item.Enable() }
func (s systrayItem) Disable()                 { s.item.Disable() }
func (s systrayItem) Hide()                    { s.item.Hide() }
func (s systrayItem) Show()                    { s.item.Show() }
func (s systrayItem) Clicked() <-chan struct{} { return s.item.ClickedCh }

type menuItemHandle struct {
	item    trayItem
	clickCh <-chan struct{}
}

var (
	runnerMu sync.Mutex
	runner   *trayRunner
)

type trayRunner struct {
	ctx     context.Context
	handler ActionHandler
	state   *State

	backend trayBackend

	rebuildMu sync.Mutex

	items []menuItemHandle

	rendered        []MenuItem
	renderedTooltip string
	renderedOK      bool

	genCancel context.CancelFunc

	useSeparator bool
}

var newTrayBackend = func() trayBackend { return systrayBackend{} }

func Run(ctx context.Context, state *State) {
	host, decided := state.HostDecision()
	if !decided {
		host = hasNotificationHost()
	}
	if !host {
		log.Printf("tray: no notification host in this session (no owner for %s on the session bus) - continuing without a tray icon", statusNotifierWatcherName)
		return
	}

	r := &trayRunner{
		ctx:     ctx,
		handler: state.handler,
		state:   state,
		backend: newTrayBackend(),
	}
	runnerMu.Lock()
	runner = r
	runnerMu.Unlock()

	r.backend.Run(r.onReady, r.onExit)

	if decided {
		go verifyHostAfterStart(hasNotificationHost, state.handler)
	}
}

func verifyHostAfterStart(probe func() bool, handler ActionHandler) {
	if probe() {
		return
	}
	log.Printf("tray: the notification host went away after the window was set to hide on close; showing the window. Closing it again hides it until the host returns or SigmaShake Desktop is launched a second time")
	handler.HandleTrayAction(ActionShowWindow)
}

func RebuildNow() {
	runnerMu.Lock()
	r := runner
	runnerMu.Unlock()
	if r == nil {
		return
	}
	r.rebuild()
}

func liveSetIcon(iconBytes []byte) {
	runnerMu.Lock()
	r := runner
	runnerMu.Unlock()
	if r == nil || r.backend == nil || len(iconBytes) == 0 {
		return
	}
	r.backend.SetIcon(iconBytes)
}

func (r *trayRunner) onReady() {
	r.backend.SetTitle("SigmaShake")
	r.backend.SetTooltip("SigmaShake Desktop — AI agent governance")

	icon := loadTrayIcon()
	if len(icon) > 0 {
		r.backend.SetIcon(icon)
	}

	r.rebuild()

	go r.clickLoop()
}

func (r *trayRunner) onExit() {}

func (r *trayRunner) rebuild() {
	r.rebuildMu.Lock()
	defer r.rebuildMu.Unlock()

	tooltip := r.state.Tooltip()
	if tooltip == "" {
		tooltip = "SigmaShake Desktop — AI agent governance"
	}

	menuItems := r.state.buildItems()
	if r.renderedOK && tooltip == r.renderedTooltip && slices.Equal(menuItems, r.rendered) {
		return
	}
	r.renderedOK, r.renderedTooltip, r.rendered = true, tooltip, menuItems
	r.backend.SetTooltip(tooltip)

	if r.genCancel != nil {
		r.genCancel()
	}
	r.backend.ResetMenu()
	r.items = r.items[:0]
	genCtx, cancel := context.WithCancel(r.ctx)
	r.genCancel = cancel

	for _, mi := range menuItems {
		if mi.Separator {
			r.backend.AddSeparator()
			continue
		}
		item := r.backend.AddMenuItem(mi.Label, "")
		if mi.Disabled {
			item.Disable()
		} else {
			item.Enable()
			go forwardClicks(genCtx, item.Clicked(), mi.Action, r.handler)
		}
		if mi.Hidden {
			item.Hide()
		}
		r.items = append(r.items, menuItemHandle{
			item:    item,
			clickCh: item.Clicked(),
		})
	}
}

func forwardClicks(ctx context.Context, ch <-chan struct{}, action Action, h ActionHandler) {
	for {
		select {
		case _, ok := <-ch:
			if !ok {
				return
			}
			h.HandleTrayAction(action)
		case <-ctx.Done():
			return
		}
	}
}

func (r *trayRunner) clickLoop() {
	<-r.ctx.Done()
	r.backend.Quit()
}

func loadTrayIcon() []byte {
	exe, _ := os.Executable()
	dirs := []string{
		filepath.Join(filepath.Dir(exe), "Resources"),
		filepath.Join(filepath.Dir(exe), "..", "Resources"),
		filepath.Join(daemon.SigmashakeHome(), "assets"),
	}
	for _, dir := range dirs {
		for _, name := range []string{"tray-icon.png", "icon.png", "AppIcon.png"} {
			p := filepath.Join(dir, name)
			if b, err := os.ReadFile(p); err == nil && len(b) > 0 {
				return b
			}
		}
	}
	return appicon.PNG()
}
