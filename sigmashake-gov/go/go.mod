module github.com/sigmashakeinc/ssg-go

go 1.26

toolchain go1.26.11

require (
	github.com/sigmashakeinc/diskd v0.0.0
	github.com/spf13/cobra v1.10.2
	golang.org/x/sys v0.42.0
	modernc.org/sqlite v1.51.0
)

require (
	github.com/dustin/go-humanize v1.0.1 // indirect
	github.com/google/uuid v1.6.0 // indirect
	github.com/inconshreveable/mousetrap v1.1.0 // indirect
	github.com/mattn/go-isatty v0.0.20 // indirect
	github.com/ncruces/go-strftime v1.0.0 // indirect
	github.com/remyoudompheng/bigfft v0.0.0-20230129092748-24d4a6f8daec // indirect
	github.com/spf13/pflag v1.0.9 // indirect
	modernc.org/libc v1.72.3 // indirect
	modernc.org/mathutil v1.7.1 // indirect
	modernc.org/memory v1.11.0 // indirect
)

// diskd is the sibling module sigmashake-diskd of this monorepo. The build reads
// it from the checkout. A build that has only sigmashake-gov/go fails here.
replace github.com/sigmashakeinc/diskd => ../../sigmashake-diskd
