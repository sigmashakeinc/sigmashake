//go:build windows

package terminal

import (
	"fmt"
	"io"
	"log"
	"os"
	"runtime"
	"strings"
	"sync"
	"unsafe"

	"golang.org/x/sys/windows"
)

var procUpdateProcThreadAttribute = windows.NewLazySystemDLL("kernel32.dll").NewProc("UpdateProcThreadAttribute")

const (
	defaultConPTYCols = 80
	defaultConPTYRows = 24
	maxConPTYDim      = 32767
)

func conPTYSize(cols, rows uint16) windows.Coord {
	return windows.Coord{
		X: conPTYDim(cols, defaultConPTYCols),
		Y: conPTYDim(rows, defaultConPTYRows),
	}
}

func conPTYDim(v uint16, fallback int16) int16 {
	if v == 0 {
		return fallback
	}
	if v > maxConPTYDim {
		return maxConPTYDim
	}
	return int16(v)
}

type windowsConPTY struct {
	hpc       windows.Handle
	readPipe  *os.File
	writePipe *os.File

	proc windows.Handle
	job  windows.Handle
	pid  uint32
	done chan struct{}

	mu     sync.Mutex
	closed bool
}

func newWindowsPty(shell string, args []string, env []string, cols, rows uint16) (Pty, error) {
	return newWindowsConPTY(shell, args, env, cols, rows, "")
}

func newWindowsPtyInDir(shell string, args []string, env []string, cols, rows uint16, dir string) (Pty, error) {
	return newWindowsConPTY(shell, args, env, cols, rows, dir)
}

func closeHandleOnce(h *windows.Handle) {
	if *h == 0 || *h == windows.InvalidHandle {
		return
	}
	_ = windows.CloseHandle(*h)
	*h = 0
}

func newWindowsConPTY(shell string, args []string, env []string, cols, rows uint16, dir string) (Pty, error) {
	var (
		ptyIn  windows.Handle
		ourIn  windows.Handle
		ptyOut windows.Handle
		ourOut windows.Handle
	)
	releaseOwned := func() {
		closeHandleOnce(&ptyIn)
		closeHandleOnce(&ourIn)
		closeHandleOnce(&ptyOut)
		closeHandleOnce(&ourOut)
	}
	defer releaseOwned()

	if err := windows.CreatePipe(&ourOut, &ptyOut, nil, 0); err != nil {
		return nil, fmt.Errorf("pty_windows: output pipe: %w", err)
	}
	if err := windows.CreatePipe(&ptyIn, &ourIn, nil, 0); err != nil {
		return nil, fmt.Errorf("pty_windows: input pipe: %w", err)
	}
	if ourOut == 0 || ourOut == windows.InvalidHandle || ourIn == 0 || ourIn == windows.InvalidHandle {
		return nil, fmt.Errorf("pty_windows: CreatePipe returned an unusable handle")
	}

	var hpc windows.Handle
	if err := windows.CreatePseudoConsole(conPTYSize(cols, rows), ptyIn, ptyOut, 0, &hpc); err != nil {
		return nil, fmt.Errorf("pty_windows: CreatePseudoConsole: %w", err)
	}

	closeHandleOnce(&ptyIn)
	closeHandleOnce(&ptyOut)

	proc, pid, job, err := spawnAttachedToConPTY(shell, args, env, dir, hpc)
	if err != nil {
		releaseOwned()
		windows.ClosePseudoConsole(hpc)
		return nil, err
	}

	readPipe := os.NewFile(uintptr(ourOut), "ssg-conpty-out")
	writePipe := os.NewFile(uintptr(ourIn), "ssg-conpty-in")
	ourOut, ourIn = 0, 0

	p := &windowsConPTY{
		hpc:       hpc,
		readPipe:  readPipe,
		writePipe: writePipe,
		proc:      proc,
		job:       job,
		pid:       pid,
		done:      make(chan struct{}),
	}
	go p.reap(proc)
	return p, nil
}

func spawnAttachedToConPTY(shell string, args []string, env []string, dir string, hpc windows.Handle) (windows.Handle, uint32, windows.Handle, error) {
	appName, cmdLine, cwd, err := conPTYSpawnArgs(shell, args, dir)
	if err != nil {
		return 0, 0, 0, err
	}

	envBlock, err := utf16EnvBlock(dedupEnv(env, true))
	if err != nil {
		return 0, 0, 0, fmt.Errorf("pty_windows: environment block: %w", err)
	}
	var envPtr *uint16
	if len(envBlock) > 0 {
		envPtr = &envBlock[0]
	}

	attrs, err := newConPTYAttributeList(hpc)
	if err != nil {
		return 0, 0, 0, err
	}
	defer attrs.Delete()

	si := windows.StartupInfoEx{
		StartupInfo: windows.StartupInfo{
			Cb:    uint32(unsafe.Sizeof(windows.StartupInfoEx{})),
			Flags: windows.STARTF_USESTDHANDLES,
		},
		ProcThreadAttributeList: attrs.List(),
	}

	var pi windows.ProcessInformation
	flags := uint32(windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_UNICODE_ENVIRONMENT | windows.CREATE_SUSPENDED)
	err = windows.CreateProcess(
		appName,
		cmdLine,
		nil,
		nil,
		false,
		flags,
		envPtr,
		cwd,
		&si.StartupInfo,
		&pi,
	)
	runtime.KeepAlive(envBlock)
	if err != nil {
		return 0, 0, 0, fmt.Errorf("pty_windows: CreateProcessW %q: %w", shell, err)
	}

	job := attachConPTYJob(shell, &pi)

	if err := resumeConPTYChild(&pi, job); err != nil {
		return 0, 0, 0, err
	}

	closeHandleOnce(&pi.Thread)
	return pi.Process, pi.ProcessId, job, nil
}

func conPTYSpawnArgs(shell string, args []string, dir string) (appName, cmdLine, cwd *uint16, err error) {
	appName, err = windows.UTF16PtrFromString(shell)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("pty_windows: shell path %q: %w", shell, err)
	}
	cmdLine, err = windows.UTF16PtrFromString(windows.ComposeCommandLine(append([]string{shell}, args...)))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("pty_windows: command line for %q: %w", shell, err)
	}
	if dir != "" {
		cwd, err = windows.UTF16PtrFromString(dir)
		if err != nil {
			return nil, nil, nil, fmt.Errorf("pty_windows: working directory %q: %w", dir, err)
		}
	}
	return appName, cmdLine, cwd, nil
}

func attachConPTYJob(shell string, pi *windows.ProcessInformation) windows.Handle {
	job, jobErr := newKillOnCloseJob()
	if jobErr != nil {
		log.Printf("pty_windows: job object unavailable, ConPTY child %q will not be kill-on-close contained: %v", shell, jobErr)
		return 0
	}
	if assignErr := windows.AssignProcessToJobObject(job, pi.Process); assignErr != nil {
		log.Printf("pty_windows: AssignProcessToJobObject failed, ConPTY child %q will not be kill-on-close contained: %v", shell, assignErr)
		_ = windows.CloseHandle(job)
		return 0
	}
	return job
}

func resumeConPTYChild(pi *windows.ProcessInformation, job windows.Handle) error {
	_, resumeErr := windows.ResumeThread(pi.Thread)
	if resumeErr == nil {
		return nil
	}
	closeHandleOnce(&pi.Thread)
	if job != 0 {
		_ = windows.CloseHandle(job)
	} else {
		_ = windows.TerminateProcess(pi.Process, 1)
	}
	_ = windows.CloseHandle(pi.Process)
	return fmt.Errorf("pty_windows: ResumeThread: %w", resumeErr)
}

func newConPTYAttributeList(hpc windows.Handle) (*windows.ProcThreadAttributeListContainer, error) {
	if err := procUpdateProcThreadAttribute.Find(); err != nil {
		return nil, fmt.Errorf("pty_windows: kernel32!UpdateProcThreadAttribute unavailable: %w", err)
	}

	attrs, err := windows.NewProcThreadAttributeList(1)
	if err != nil {
		return nil, fmt.Errorf("pty_windows: InitializeProcThreadAttributeList: %w", err)
	}

	ret, _, callErr := procUpdateProcThreadAttribute.Call(
		uintptr(unsafe.Pointer(attrs.List())),
		0,
		windows.PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE,
		uintptr(hpc),
		unsafe.Sizeof(hpc),
		0,
		0,
	)
	if ret == 0 {
		attrs.Delete()
		return nil, fmt.Errorf("pty_windows: UpdateProcThreadAttribute(PSEUDOCONSOLE): %w", callErr)
	}
	return attrs, nil
}

func utf16EnvBlock(env []string) ([]uint16, error) {
	if len(env) == 0 {
		return nil, nil
	}
	block := make([]uint16, 0, 32*len(env))
	for _, kv := range env {
		if kv == "" {
			continue
		}
		encoded, err := windows.UTF16FromString(kv)
		if err != nil {
			return nil, fmt.Errorf("entry %q: %w", envEntryKey(kv), err)
		}
		block = append(block, encoded...)
	}
	if len(block) == 0 {
		return nil, nil
	}
	return append(block, 0), nil
}

func envEntryKey(kv string) string {
	if i := strings.IndexByte(kv, '='); i >= 0 {
		return kv[:i]
	}
	return kv
}

func (p *windowsConPTY) reap(proc windows.Handle) {
	defer close(p.done)
	_, _ = windows.WaitForSingleObject(proc, windows.INFINITE)

	p.mu.Lock()
	h := p.proc
	p.proc = 0
	p.mu.Unlock()

	if h != 0 {
		_ = windows.CloseHandle(h)
	}
	p.endOutputAfterExit()
}

func (p *windowsConPTY) endOutputAfterExit() {
	p.mu.Lock()
	hpc := p.hpc
	if p.closed || hpc == 0 {
		p.mu.Unlock()
		return
	}
	p.hpc = 0
	p.mu.Unlock()
	go windows.ClosePseudoConsole(hpc)
}

func (p *windowsConPTY) Pid() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return int(p.pid)
}

func (p *windowsConPTY) Read(b []byte) (int, error) {
	return p.readPipe.Read(b)
}

func (p *windowsConPTY) Write(b []byte) (int, error) {
	return p.writePipe.Write(b)
}

func (p *windowsConPTY) Resize(cols, rows uint16) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || p.hpc == 0 {
		return io.ErrClosedPipe
	}
	if err := windows.ResizePseudoConsole(p.hpc, conPTYSize(cols, rows)); err != nil {
		return fmt.Errorf("pty_windows: ResizePseudoConsole: %w", err)
	}
	return nil
}

func (p *windowsConPTY) Close() error {
	p.mu.Lock()
	if p.closed {
		p.mu.Unlock()
		return nil
	}
	p.closed = true
	if p.proc != 0 {
		_ = windows.TerminateProcess(p.proc, 1)
	}
	job := p.job
	p.job = 0
	hpc := p.hpc
	p.hpc = 0
	p.mu.Unlock()

	_ = p.writePipe.Close()
	err := p.readPipe.Close()

	if job != 0 {
		_ = windows.CloseHandle(job)
	}

	if hpc != 0 {
		windows.ClosePseudoConsole(hpc)
	}
	return err
}
