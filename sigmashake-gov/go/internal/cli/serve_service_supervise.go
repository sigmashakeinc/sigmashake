package cli

import (
	"fmt"
	"net"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/sigmashakeinc/ssg-go/internal/server"
	"github.com/spf13/cobra"
)

var serveServiceSuperviseLead = []string{"serve-service", "supervise", "--", "serve"}

const serveServiceSupervisePoll = 2 * time.Second

type serveSuperviseDeps struct {
	inherited func() bool
	portBusy  func(port int) bool
	describe  func(port int) string
	runServe  func(args []string) error
	sleep     func(time.Duration)
	logf      func(format string, a ...any)
}

func serveSuperviseRealDeps() serveSuperviseDeps {
	return serveSuperviseDeps{
		inherited: server.HasInheritedListener,
		portBusy: func(port int) bool {
			c, err := net.DialTimeout("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)), 500*time.Millisecond)
			if err != nil {
				return false
			}
			_ = c.Close()
			return true
		},
		describe: func(port int) string {
			if h, ok := updateProbeServeHealth(port); ok {
				return fmt.Sprintf("serve pid=%d version=%s supervisor=%s", h.pid, h.version, h.supervisor)
			}
			return "non-ssg listener"
		},
		runServe: func(args []string) error {
			c := newServeCmd()
			c.SilenceUsage = true
			c.SetArgs(args)
			return c.Execute()
		},
		sleep: time.Sleep,
		logf: func(format string, a ...any) {
			fmt.Fprintf(os.Stderr, "[ssg] serve-service supervise: "+format+"\n", a...)
		},
	}
}

func serveSuperviseArgsPort(args []string) int {
	for i, a := range args {
		v, ok := strings.CutPrefix(a, "--port=")
		if !ok && a == "--port" && i+1 < len(args) {
			v, ok = args[i+1], true
		}
		if ok {
			if p, err := strconv.Atoi(v); err == nil && p > 0 {
				return p
			}
		}
	}
	return serveDefaultPort
}

func serveSupervise(args []string, d serveSuperviseDeps) error {
	if d.inherited() {
		return d.runServe(args)
	}
	port := serveSuperviseArgsPort(args)
	last := ""
	for d.portBusy(port) {
		if cur := d.describe(port); cur != last {
			d.logf("port %d is held by %s; standby", port, cur)
			last = cur
		}
		d.sleep(serveServiceSupervisePoll)
	}
	d.logf("port %d is free; starting serve", port)
	return d.runServe(args)
}

func newServeServiceSuperviseCmd() *cobra.Command {
	return &cobra.Command{
		Use:    "supervise -- serve [serve flags]",
		Short:  "Run serve in standby mode (used by the OS service)",
		Hidden: true,
		Args:   cobra.ArbitraryArgs,
		RunE: func(_ *cobra.Command, args []string) error {
			if len(args) == 0 || args[0] != "serve" {
				fmt.Fprint(os.Stderr, "Usage: ssg serve-service supervise -- serve [serve flags]\n")
				osExit(2)
				return nil
			}
			return serveSupervise(args[1:], serveSuperviseRealDeps())
		},
	}
}
