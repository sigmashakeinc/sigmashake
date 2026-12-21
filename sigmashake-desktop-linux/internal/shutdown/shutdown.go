package shutdown

import (
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
)

const DefaultGrace = 8 * time.Second

var DefaultSignals = []os.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP}

type Done struct {
	mu   sync.Mutex
	ch   chan struct{}
	once sync.Once
}

func (d *Done) channel() chan struct{} {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.ch == nil {
		d.ch = make(chan struct{})
	}
	return d.ch
}

func (d *Done) C() <-chan struct{} { return d.channel() }

func (d *Done) Close() { d.once.Do(func() { close(d.channel()) }) }

type Config struct {
	Signals  []os.Signal
	Quit     func()
	Cleanup  func()
	Finished <-chan struct{}
	Exit     func(code int)
	Grace    time.Duration
	Log      func(string)
}

func Install(c Config) (stop func()) {
	if len(c.Signals) == 0 {
		c.Signals = DefaultSignals
	}
	if c.Exit == nil {
		c.Exit = os.Exit
	}
	if c.Grace <= 0 {
		c.Grace = DefaultGrace
	}
	if c.Log == nil {
		c.Log = func(string) {}
	}
	ch := make(chan os.Signal, 2)
	signal.Notify(ch, c.Signals...)
	quit := make(chan struct{})
	var once sync.Once
	go func() {
		select {
		case sig := <-ch:
			handle(c, sig, ch)
		case <-quit:
		}
	}()
	return func() {
		once.Do(func() {
			signal.Stop(ch)
			close(quit)
		})
	}
}

func handle(c Config, sig os.Signal, more <-chan os.Signal) {
	c.Log("received signal " + sig.String() + ": running the graceful shutdown")
	if c.Quit != nil {
		c.Quit()
	}
	timer := time.NewTimer(c.Grace)
	defer timer.Stop()
	select {
	case <-c.Finished:
		c.Log("graceful shutdown finished")
		c.Exit(0)
		return
	case <-more:
		c.Log("second signal: the code runs the shutdown path now")
	case <-timer.C:
		c.Log("the quit did not finish in time: the code runs the shutdown path now")
	}
	if c.Cleanup != nil {
		c.Cleanup()
	}
	c.Exit(0)
}
