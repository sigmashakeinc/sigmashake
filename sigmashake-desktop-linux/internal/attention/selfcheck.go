package attention

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"sync"
	"time"
)

const selfCheckApprovalID = "selfcheck-1"

type SelfCheckOptions struct {
	WaitActivation time.Duration
	PollCycles     int
	OnActivate     func(id string)
	Log            func(string)
}

type selfCheckResult struct {
	//goperf:ignore GP001 the JSON wire field order is fixed
	Notified   bool   `json:"notified"`
	Transport  string `json:"transport"`
	DBusID     uint32 `json:"dbusId"`
	Activated  bool   `json:"activated"`
	AppName    string `json:"appName"`
	PollCycles int    `json:"pollCycles"`
}

func RunSelfCheck(ctx context.Context, opts SelfCheckOptions, out io.Writer) int {
	res := selfCheckResult{Transport: transportNone, AppName: notifAppName}

	srv, base, err := startSelfCheckDaemon()
	if err != nil {
		if opts.Log != nil {
			opts.Log("attention selfcheck: cannot start the fake daemon: " + err.Error())
		}
		_ = json.NewEncoder(out).Encode(res)
		return 1
	}
	defer func() {
		shutCtx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
		defer cancel()
		_ = srv.Shutdown(shutCtx)
	}()

	activated := make(chan struct{})
	notifier := newSelfCheckNotifier(opts, activated)
	defer notifier.Close()

	poller := New(Config{
		Sources: []Source{{
			Name:    "selfcheck",
			BaseURL: base,
			Token:   func() string { return "" },
		}},
		Notifier: notifier,
		LogFunc:  opts.Log,
	})
	cycles := opts.PollCycles
	if cycles <= 0 {
		cycles = 1
	}
	for i := 0; i < cycles; i++ {
		poller.pollOnce()
	}
	res.PollCycles = cycles

	res.Transport, res.DBusID = notifier.last()
	res.Notified = res.Transport != transportNone

	if res.Notified && res.Transport == transportDBus && opts.WaitActivation > 0 {
		waitActivation(ctx, activated, opts.WaitActivation)
	}
	select {
	case <-activated:
		res.Activated = true
	default:
	}

	_ = json.NewEncoder(out).Encode(res)
	if res.Notified {
		return 0
	}
	return 1
}

func newSelfCheckNotifier(opts SelfCheckOptions, activated chan struct{}) *DBusNotifier {
	var once sync.Once
	return newDBusNotifier(NotifierOptions{
		Log: opts.Log,
		OnActivate: func(id string) {
			if opts.OnActivate != nil {
				opts.OnActivate(id)
			}
			once.Do(func() { close(activated) })
		},
	})
}

func waitActivation(ctx context.Context, activated <-chan struct{}, d time.Duration) {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-activated:
	case <-timer.C:
	case <-ctx.Done():
	}
}

func startSelfCheckDaemon() (*http.Server, string, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", err
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/api/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `{"pending":1}`)
	})
	mux.HandleFunc("/api/json/pending", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{{
			"id":          selfCheckApprovalID,
			"ruleId":      "selfcheck",
			"ruleMessage": "SigmaShake attention self-check",
			"toolCall": map[string]any{
				"tool":  "Bash",
				"input": map[string]any{"command": "echo selfcheck"},
			},
		}})
	})
	srv := &http.Server{Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() { _ = srv.Serve(ln) }()
	return srv, "http://" + ln.Addr().String(), nil
}
