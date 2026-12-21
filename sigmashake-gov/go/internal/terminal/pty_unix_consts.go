//go:build !windows

package terminal

const (
	tiocgptnLinux   = 0x80045430
	tiocsptlckLinux = 0x40045431

	tiocswinsz_ = 0x5414

	tiocptygrantDar = 0x20007454
	tiocptyunlkDar  = 0x20007452
	tiocptygnameDar = 0x40807453
)

const (
	tiocgptn     uintptr = tiocgptnLinux
	tiocsptlck   uintptr = tiocsptlckLinux
	tiocswinsz   uintptr = tiocswinsz_
	tiocptygname uintptr = 0
)
