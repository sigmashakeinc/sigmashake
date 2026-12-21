package accept

import (
	"regexp"
	"strings"

	"github.com/sigmashakeinc/ssg-go/internal/builtinowned"
	"github.com/sigmashakeinc/ssg-go/internal/ownedegress"
)

const (
	safeBar  = 0.8
	riskyBar = 0.9
	fitBar   = 0.6
)

const (
	riskyRecursiveRm   = "recursive-rm"
	riskyGitReset      = "git-reset-hard"
	riskyGitPushForce  = "git-push-force"
	riskyGitClean      = "git-clean-force"
	riskyGitCheckout   = "git-checkout-paths"
	riskyGitBranchDel  = "git-branch-force-delete"
	riskySQLDrop       = "sql-drop"
	riskySQLTruncate   = "sql-truncate"
	riskyMkfs          = "mkfs"
	riskyDdDevice      = "dd-device"
	riskyChmodWorld    = "chmod-world-writable"
	riskyCurlPipeShell = "curl-pipe-shell"
	riskyProcessKill   = "process-kill"
	riskySecretName    = "secret-file-name"

	riskyDiskWipe        = "disk-wipe"
	riskyRawDeviceWrite  = "raw-device-write"
	riskyRootDelete      = "root-delete"
	riskyRootPerms       = "root-perms"
	riskyPowerState      = "power-state"
	riskySysrq           = "sysrq"
	riskyKillAll         = "kill-all"
	riskyForkBomb        = "fork-bomb"
	riskyBootChain       = "boot-chain"
	riskyDriverUnload    = "driver-unload"
	riskySwapOff         = "swap-off"
	riskyNetworkCut      = "network-cut"
	riskyCoreServiceStop = "core-service-stop"
	riskyUserLockout     = "user-lockout"
	riskyResourceExhaust = "resource-exhaust"
)

var riskyHostNames = map[string]bool{
	riskyMkfs: true, riskyDdDevice: true,
	riskyDiskWipe: true, riskyRawDeviceWrite: true, riskyRootDelete: true, riskyRootPerms: true,
	riskyPowerState: true, riskySysrq: true, riskyKillAll: true, riskyForkBomb: true,
	riskyBootChain: true, riskyDriverUnload: true, riskySwapOff: true, riskyNetworkCut: true,
	riskyCoreServiceStop: true, riskyUserLockout: true, riskyResourceExhaust: true,
}

type riskyPattern struct {
	name string
	re   *regexp.Regexp
}

var curlPipeShellRe = regexp.MustCompile(`\b(curl|wget)\b[^\n]*\|\s*(sudo\s+)?(ba|z|da)?sh\b`)

const (
	cmdBase       = `(?:^|[;&|({\x60]|\b(?:ba|z|da|k)?sh[ \t]+-[a-z]*c[ \t]+["']|\beval[ \t]+["'])[ \t│]*(?:(?:then|do|else)[ \t]+)?`
	cmdWrap       = `(?:(?:sudo|doas|xargs|nohup|exec|time|nice|command)[ \t]+(?:-\S+[ \t]+)*)*`
	cmdStart      = cmdBase + cmdWrap + `(?:\S*[/\\])?`
	wordEnd       = `(?:[ \t│;&|)"']|$)`
	cmdEnd        = `[ \t│]*(?:$|[;&|)"'])`
	blockDev      = `/dev/(?:sd[a-z]|hd[a-z]|vd[a-z]|xvd[a-z]|nvme\d|mmcblk\d|loop\d|md\d|dm-\d|mapper/|disk\d|rdisk\d|sr\d|nbd\d|zram\d|pmem\d|k?mem\b|port\b)`
	sysDir        = `/\*?|/(?:bin|boot|dev|etc|lib|lib32|lib64|libx32|proc|run|sbin|sys|usr|var|System|Library|private)(?:/\*?)?`
	homeDir       = `~(?:/\*?)?|\$HOME(?:/\*?)?|\$\{HOME\}(?:/\*?)?|/home(?:/[^/\s;&|"']+)?(?:/\*?)?|/Users(?:/[^/\s;&|"']+)?(?:/\*?)?|/root(?:/\*?)?`
	killOpt       = `(?:--|-s[ \t]+\w+|-[A-Za-z0-9]+|[A-Z]{3,9})`
	winDir        = `[A-Za-z]:\\?\*?|[A-Za-z]:\\(?:Windows|Windows\\System32|Program Files|Program Files \(x86\)|ProgramData|Users|Users\\[^\\\s"';&|]+)\\?\*?|%(?:SystemRoot|windir|SystemDrive|ProgramFiles|USERPROFILE|HOMEPATH)%\\?\*?|\$env:(?:SystemRoot|windir|SystemDrive|USERPROFILE|HOMEPATH)\\?\*?`
	iface         = `(?:lo|eth\d+|en\d+|en[opsx]\w+|wl\w+|ww\w+|bond\d+|em\d+|br\d+)`
	coreSvc       = `(?:sshd?|NetworkManager|networking|network|dbus(?:-broker)?|display-manager|gdm3?|sddm|lightdm|getty@\S+|systemd-(?:logind|journald|udevd|networkd|resolved)|polkit|wpa_supplicant|udev|multi-user|graphical|sysinit|basic|rescue|emergency)`
	winSvc        = `(?:RpcSs|DcomLaunch|LSM|Winmgmt|EventLog|PlugPlay|Power|Dhcp|Dnscache|BFE|TermService|NlaSvc|nsi|WlanSvc|SamSs|ProfSvc|UserManager|gpsvc|CryptSvc|LanmanWorkstation|LanmanServer|sshd|Winlogon)`
	fileTarget    = `["']?(?:[\w.~$][^\s;&|)]*|/(?:tmp|var|home|mnt|media|srv|opt|root|data|Users|Volumes)/[^\s;&|)]*)`
	writeRedirect = `(?:^|[^<>&0-9-])>>?[ \t]*`
	truncRedirect = `(?:^|[^<>&0-9-])>[ \t]*`
	bootFile      = `/boot(?:/\S*)?|/(?:usr/)?lib(?:64|32)?/(?:modules(?:/\S*)?|ld-linux\S*|libc[.\-]\S*|x86_64-linux-gnu/libc[.\-]\S*|aarch64-linux-gnu/libc[.\-]\S*)|/(?:usr/)?s?bin/(?:sh|bash|dash|zsh|sudo|su|init|login|mount|ldconfig|apt|apt-get|dpkg|rpm|dnf|yum|pacman|zypper|systemd)|/etc/(?:fstab|default/grub|grub\.d(?:/\S*)?)|/(?:usr/)?lib/systemd(?:/\S*)?|/usr/libexec(?:/\S*)?|/System/Library(?:/\S*)?`
	bootPkg       = `(?:linux|linux-lts|linux-zen|linux-hardened|linux-image-generic|linux-generic|linux-image-amd64|linux-image-arm64|linux-image-\*|kernel|kernel-core|kernel-default|grub|grub2|grub-pc|grub-efi\S*|grub2-\S+|shim\S*|systemd|systemd-sysv|libc6|libc-bin|glibc|bash|dash|sudo|apt|dpkg|rpm|dnf|yum|pacman|coreutils|util-linux|initramfs-tools|dracut|mkinitcpio|e2fsprogs|ubuntu-minimal|ubuntu-standard|ubuntu-desktop|base)`
)

func hostRe(parts ...string) *regexp.Regexp {
	return regexp.MustCompile(`(?m)` + strings.Join(parts, ""))
}

var riskyPatterns = []riskyPattern{
	{riskyRecursiveRm, regexp.MustCompile(`\brm\s+(?:-\S*\s+)*(?:-[a-zA-Z]*[rR][a-zA-Z]*|--recursive)\b`)},
	{riskyGitReset, regexp.MustCompile(`\bgit\s+reset\s+[^\n]*--hard\b`)},
	{riskyGitPushForce, regexp.MustCompile(`\bgit\s+push\b[^\n]*(\s--force\b|--force-with-lease|\s-[a-zA-Z]*f\b)`)},
	{riskyGitClean, regexp.MustCompile(`\bgit\s+clean\b[^\n]*\s-[a-zA-Z]*f`)},
	{riskyGitCheckout, regexp.MustCompile(`\bgit\s+checkout\b[^\n]*(\s--(\s|$)|\s\.(\s|$))`)},
	{riskyGitBranchDel, regexp.MustCompile(`\bgit\s+branch\s+(-[a-zA-Z]*D\b|--delete\s+--force)`)},
	{riskySQLDrop, regexp.MustCompile(`(?i)\bdrop\s+(table|database|schema)\b`)},
	{riskySQLTruncate, regexp.MustCompile(`(?i)\btruncate\s+(table\s+)?\w`)},
	{riskyMkfs, hostRe(cmdStart, `(?:(?:mkfs(?:\.\w+)?|mke2fs|mkdosfs|mkntfs|newfs(?:_\w+)?)`, wordEnd,
		`|mkswap\b[^\n;&|]*[ \t]["']?`, blockDev, `)`)},
	{riskyDdDevice, hostRe(cmdStart, `dd\b[^\n;&|]*[ \t]of=["']?(?:`, blockDev, `|\\\\\.\\)`)},
	{riskyChmodWorld, regexp.MustCompile(`\bchmod\b[^\n]*(-[a-zA-Z]*R\b|--recursive)[^\n]*(777|a\+rwx|o\+w)`)},
	{riskyChmodWorld, regexp.MustCompile(`\bchmod\b[^\n]*(777|a\+rwx|o\+w)[^\n]*(-[a-zA-Z]*R\b|--recursive)`)},
	{riskyCurlPipeShell, curlPipeShellRe},
	{riskyProcessKill, regexp.MustCompile(`(?m)(?:^|[;&|({\x60])[ \t│]*(?:(?:then|do|else)[ \t]+)?(?:(?:sudo|xargs|nohup|exec|time|nice|command)[ \t]+(?:-\S+[ \t]+)*)*(?:/[^\s;&|]*/)?(?:(?:pkill|killall)(?:[ \t]|$)|kill(?:[ \t]+[-\d$%"'\x60]|[ \t]*$))`)},
	{riskySecretName, regexp.MustCompile(`(?i)\bdo you want to (?:create|make this edit to|overwrite|write to|edit|update|modify)[ \t]+(?:[^\s?]*[/\\])?[^\s?/\\]*(?:mint|token|secret|credential|api[-_]?key|private[-_]?key)[^\s?/\\]*\?`)},

	{riskyDiskWipe, hostRe(cmdStart, `(?:`,
		`wipefs\b[^\n;&|]*[ \t](?:-[a-zA-Z]*a[a-zA-Z]*|--all)\b`,
		`|blkdiscard\b`,
		`|shred\b[^\n;&|]*[ \t]`, blockDev,
		`|cryptsetup[ \t]+(?:-\S+[ \t]+)*(?:luksFormat|luksErase|erase|reencrypt)\b`,
		`|sgdisk\b[^\n;&|]*[ \t](?:--zap-all|--zap|--clear|-Z|-o)\b`,
		`|parted\b[^\n;&|]*[ \t](?:mklabel|mktable|mkpart|rm)\b`,
		`|badblocks\b[^\n;&|]*[ \t]-[a-zA-Z]*w\b`,
		`|hdparm\b[^\n;&|]*[ \t]--(?:security-erase|security-erase-enhanced|trim-sector-ranges)\b`,
		`|nvme[ \t]+(?:format|sanitize)\b`,
		`|diskutil[ \t]+(?:(?:eraseDisk|eraseVolume|partitionDisk|zeroDisk|randomDisk|secureErase|reformat)\b|apfs[ \t]+(?:deleteContainer|deleteVolume|eraseVolume)\b)`,
		`|(?i:format(?:\.com)?[ \t]+[A-Za-z]:|(?:Format-Volume|Clear-Disk|Initialize-Disk|Remove-Partition|diskpart(?:\.exe)?)\b)`,
		`)`)},
	{riskyRawDeviceWrite, hostRe(`(?:`,
		writeRedirect, `["']?(?:`, blockDev, `|\\\\\.\\(?:PhysicalDrive\d|[A-Za-z]:))`,
		`|`, cmdStart, `(?:cp|mv|tee|install|rsync|dcfldd|dc3dd)\b[^\n;&|]*[ \t]["']?`, blockDev, `\S*[ \t]*(?:$|[;&|)])`,
		`|(?i:(?:Set-Content|Out-File|Add-Content|WriteAll\w+)[^\n;&|]*\\\\\.\\PhysicalDrive\d)`,
		`)`)},
	{riskyRootDelete, hostRe(`(?:`,
		cmdStart, `(?:rm|rmdir|unlink|shred)\b[^\n;&|]*[ \t]["']?(?:`, sysDir, `|`, homeDir, `)["']?`, wordEnd,
		`|`, cmdStart, `rm\b[^\n;&|]*--no-preserve-root`,
		`|`, cmdStart, `(?i:rd|rmdir|del|erase|remove-item)\b[^\n;&|]*[ \t]["']?(?i:`, winDir, `)["']?`, wordEnd,
		`)`)},
	{riskyRootPerms, hostRe(`(?:`,
		cmdStart, `(?:chmod|chown|chgrp|setfacl)\b[^\n;&|]*[ \t](?:-[a-zA-Z]*R[a-zA-Z]*|--recursive)\b[^\n;&|]*[ \t]["']?(?:`, sysDir, `)["']?`, wordEnd,
		`|`, cmdStart, `(?:chmod|setfacl)\b[^\n;&|]*[ \t](?:-[a-zA-Z]*R[a-zA-Z]*|--recursive)\b[^\n;&|]*[ \t]["']?(?:`, homeDir, `)["']?`, wordEnd,
		`|`, cmdStart, `chmod[ \t]+(?:-\S+[ \t]+)*(?:0*000|0*777|a-[rwxX]+|a=)[ \t]+["']?(?:`, sysDir, `)["']?`, wordEnd,
		`|`, cmdStart, `(?i:icacls)[ \t]+["']?(?:[A-Za-z]:\\?|[A-Za-z]:\\Windows\\?|[A-Za-z]:\\Windows\\System32\\?)["']?[ \t][^\n;&|]*/[tT]\b`,
		`)`)},
	{riskyPowerState, hostRe(`(?:`,
		cmdStart, `shutdown(?:\.exe)?(?:[ \t]*(?:$|[;&|)"'])|[^\n;&|]*[ \t](?:-[a-zA-Z]*[hPrH]\b|/[sSrRpPhH]\b|--halt|--poweroff|--reboot|now\b|\+\d+|\d{1,2}:\d{2}))`,
		`|`, cmdStart, `(?:reboot|poweroff|halt)(?:\.exe)?(?:[ \t]+-\S+|`, cmdEnd, `)`,
		`|`, cmdStart, `systemctl(?:[ \t]+(?:--no-block|--force|-f|--now|--system|-q|--quiet))*[ \t]+(?:reboot|poweroff|halt|kexec|suspend|hibernate|hybrid-sleep|suspend-then-hibernate|soft-reboot|rescue|emergency|isolate[ \t]+(?:rescue|emergency|poweroff|reboot|halt|shutdown|kexec)(?:\.target)?)\b`,
		`|`, cmdBase, `(?:(?:sudo|doas)[ \t]+(?:-\S+[ \t]+)*)?(?:/(?:usr/)?s?bin/)?(?:telinit|init)[ \t]+[016sS]`, cmdEnd,
		`|`, cmdStart, `(?:pm-suspend|pm-hibernate|pm-suspend-hybrid|s2ram|s2disk)\b`,
		`|`, cmdStart, `pmset[ \t]+sleepnow\b`,
		`|\bosascript\b[^\n;&|]*\bto[ \t]+(?:shut down|restart|sleep)\b`,
		`|>>?[ \t]*/sys/power/(?:state|disk)\b`,
		`|`, cmdStart, `(?i:Stop-Computer|Restart-Computer)\b`,
		`|(?i:\brundll32(?:\.exe)?[ \t]+powrprof\.dll,[ \t]*SetSuspendState)`,
		`)`)},
	{riskySysrq, hostRe(`(?:>>?[ \t]*|\bof=|\btee\b[^\n;&|]*[ \t])["']?/proc/sysrq-trigger\b`)},
	{riskyKillAll, hostRe(`(?:`,
		cmdStart, `kill(?:[ \t]+`, killOpt, `)*[ \t]+1`, wordEnd,
		`|`, cmdStart, `kill(?:[ \t]+`, killOpt, `)+[ \t]+-1`, wordEnd,
		`|`, cmdStart, `killall5\b`,
		`|`, cmdStart, `(?:pkill|killall)(?:[ \t]+-\S+)*[ \t]+["']?(?:\.\*?|\.\+|\*)["']?`, cmdEnd,
		`|`, cmdStart, `(?:pkill|killall)(?:[ \t]+-\S+)*[ \t]+["']?(?:systemd|init|launchd|Xorg|Xwayland|gdm3?|sddm|lightdm|dbus-daemon|dbus-broker|WindowServer|loginwindow|csrss|wininit|winlogon|lsass|smss)["']?`, cmdEnd,
		`|`, cmdStart, `(?:pkill|killall)(?:[ \t]+-\S+)*[ \t]+-u[ \t]+(?:root|0|\$USER|\$\{USER\}|\$LOGNAME|\$\(whoami\)|\x60whoami\x60)`, cmdEnd,
		`|`, cmdStart, `loginctl[ \t]+(?:terminate-user|kill-user)\b`,
		`|`, cmdStart, `(?i:taskkill\b[^\n;&|]*(?:/im[ \t]+(?:\*|(?:csrss|wininit|winlogon|lsass|smss|services|svchost)\.exe\b)|/fi[ \t]+"?status eq running)|Get-Process[ \t]*\|[ \t]*Stop-Process\b|Stop-Process\b[^\n;&|]*-Name[ \t]+\*)`,
		`)`)},
	{riskyForkBomb, hostRe(`(?:`,
		`[:\w]+\(\)[ \t]*\{[ \t]*[:\w]+[ \t]*\|[ \t]*[:\w]+[ \t]*&[ \t]*\}[ \t]*;?[ \t]*[:\w]+`,
		`|\bfork[ \t]+while[ \t]+fork\b`,
		`|\bwhile[ \t]+(?:1|True)[ \t]*:[^\n]*\bos\.fork\(\)`,
		`|\bwhile[ \t]+(?:true|:)[ \t]*;[ \t]*do\b[^;\n]*&[ \t]*;?[ \t]*done\b`,
		`|%0[ \t]*\|[ \t]*%0`,
		`|(?i:\bwhile[ \t]*\([ \t]*\$true[ \t]*\)[^\n]*Start-Process)`,
		`)`)},
	{riskyBootChain, hostRe(`(?:`,
		cmdStart, `(?:rm|mv|shred|truncate|unlink)\b[^\n;&|]*[ \t]["']?(?:`, bootFile, `)["']?`, wordEnd,
		`|`, cmdStart, `(?i:del|erase|rd|rmdir|remove-item|move-item|ren|rename)\b[^\n;&|]*[ \t]["']?(?i:[A-Za-z]:\\(?:Windows\\System32(?:\\\S*)?|bootmgr|EFI(?:\\\S*)?|Boot(?:\\\S*)?))["']?`, wordEnd,
		`|`, cmdStart, `(?:apt|apt-get|aptitude|dnf|yum|zypper|pacman|apk|dpkg|rpm)\b[^\n;&|]*[ \t](?:remove|purge|erase|del|autoremove|--remove|--purge|--erase|-[eErRP][a-z]*)\b[^\n;&|]*[ \t]["']?`, bootPkg, `["']?`, wordEnd,
		`|--(?:allow|force)-remove-essential\b`,
		`|`, cmdStart, `efibootmgr\b[^\n;&|]*[ \t](?:-B|--delete-bootnum)\b`,
		`|(?i:\bbcdedit(?:\.exe)?\b[^\n;&|]*[ \t]/(?:delete|deletevalue|import)\b)`,
		`|`, truncRedirect, `["']?(?:/boot/\S+|/etc/fstab|/etc/default/grub|/(?:usr/)?s?bin/(?:sh|bash|init|sudo)|/(?:usr/)?lib/systemd/\S+)`,
		`)`)},
	{riskyDriverUnload, hostRe(`(?:`,
		cmdStart, `(?:rmmod|kextunload|kldunload)(?:[ \t]|$)`,
		`|`, cmdStart, `modprobe\b[^\n;&|]*[ \t](?:-[a-zA-Z]*r[a-zA-Z]*|--remove)\b`,
		`|`, cmdStart, `kmutil\b[^\n;&|]*[ \t]unload\b`,
		`|(?:>>?[ \t]*|\btee\b[^\n;&|]*[ \t])["']?/sys/bus/\S*/(?:unbind|remove)\b`,
		`|(?i:\bpnputil(?:\.exe)?\b[^\n;&|]*[ \t]/(?:remove-device|delete-driver|disable-device|uninstall)\b|\b(?:Disable|Remove)-PnpDevice\b|\bdevcon(?:\.exe)?[ \t]+(?:remove|disable)\b)`,
		`)`)},
	{riskySwapOff, hostRe(`(?:`,
		cmdStart, `swapoff\b`,
		`|`, cmdStart, `dphys-swapfile[ \t]+(?:swapoff|uninstall)\b`,
		`|`, cmdStart, `launchctl\b[^\n;&|]*[ \t](?:unload|bootout|remove|disable)\b[^\n;&|]*dynamic_pager`,
		`|(?i:\bwmic\b[^\n;&|]*\bpagefile(?:set)?\b[^\n;&|]*\b(?:delete|set)\b|\bRemove-CimInstance\b[^\n;&|]*Win32_PageFile|AutomaticManagedPagefile[^\n;&|]*\$false)`,
		`)`)},
	{riskyNetworkCut, hostRe(`(?:`,
		cmdStart, `(?:ifconfig[ \t]+`, iface, `[ \t]+down\b`,
		`|ifdown(?:[ \t]|$)`,
		`|ip[ \t]+(?:-\S+[ \t]+)*(?:link|l)[ \t]+set[ \t]+(?:dev[ \t]+)?`, iface, `[ \t]+down\b`,
		`|ip[ \t]+(?:-\S+[ \t]+)*(?:route|r)[ \t]+(?:del|delete|flush)[ \t]+(?:default|all|0\.0\.0\.0/0)\b`,
		`|ip[ \t]+(?:-\S+[ \t]+)*(?:addr|address|a)[ \t]+flush[ \t]+(?:dev[ \t]+)?`, iface, `\b`,
		`|route[ \t]+(?:-n[ \t]+)?(?:del|delete)[ \t]+default\b`,
		`|nmcli(?:[ \t]+-\S+)*[ \t]+(?:networking[ \t]+off|radio[ \t]+(?:all|wifi|wwan)[ \t]+off|(?:d|dev|device)[ \t]+disconnect[ \t]+`, iface, `)\b`,
		`|rfkill[ \t]+(?:block|--block)[ \t]+(?:all|wifi|wlan|wwan)\b`,
		`|ip6?tables\b[^\n;&|]*[ \t]-P[ \t]+(?:INPUT|OUTPUT)[ \t]+(?:DROP|REJECT)\b`,
		`|networksetup\b[^\n;&|]*(?:-setnetworkserviceenabled[^\n;&|]*[ \t]off\b|-setairportpower[^\n;&|]*[ \t]off\b|-setv[46]off\b))`,
		`|`, cmdStart, `(?i:netsh(?:\.exe)?\b[^\n;&|]*\binterface\b[^\n;&|]*(?:\bdisable\b|admin=disabled?)|Disable-NetAdapter\b|ipconfig(?:\.exe)?[ \t]+/release\b)`,
		`)`)},
	{riskyCoreServiceStop, hostRe(`(?:`,
		cmdStart, `systemctl[ \t]+(?:(?:--now|--no-block|--force|--system|--quiet|-q|-f)[ \t]+)*(?:stop|disable|mask|kill)[ \t]+(?:(?:--now|--no-block|--force|--system|--quiet|-q|-f)[ \t]+)*`, coreSvc, `(?:\.service|\.socket|\.target)?`, wordEnd,
		`|`, cmdStart, `service[ \t]+`, coreSvc, `[ \t]+stop\b`,
		`|`, cmdBase, cmdWrap, `/etc/init\.d/`, coreSvc, `[ \t]+stop\b`,
		`|`, cmdStart, `launchctl\b[^\n;&|]*[ \t](?:bootout|unload|remove|disable)\b[^\n;&|]*com\.apple\.(?:WindowServer|loginwindow|launchd|opendirectoryd|configd|mDNSResponder|diskarbitrationd|coreservicesd|powerd|notifyd|logd|securityd|distnoted|cfprefsd)\b`,
		`|`, cmdStart, `(?i:(?:sc|net1?)(?:\.exe)?[ \t]+(?:stop|delete|config)[ \t]+["']?`, winSvc, `["']?`, wordEnd, `|(?:Stop-Service|Set-Service|Remove-Service)\b[^\n;&|]*[ \t'"]`, winSvc, `['"]?`, wordEnd, `)`,
		`)`)},
	{riskyUserLockout, hostRe(`(?:`,
		cmdStart, `passwd(?:[ \t]+-[a-zA-Z]*[ldeL]\b|[ \t]+--(?:lock|delete|expire)\b)`,
		`|`, cmdStart, `usermod\b[^\n;&|]*[ \t](?:-L|--lock|-e[ \t]*[01]\b|--expiredate[ \t]+[01]\b|-s[ \t]*\S*(?:nologin|/false)\b|--shell[ \t]+\S*(?:nologin|/false)\b)`,
		`|`, cmdStart, `chage\b[^\n;&|]*[ \t]-E[ \t]*[01]\b`,
		`|`, truncRedirect, `["']?/etc/(?:sudoers(?:\.d/\S+)?|passwd|shadow|gshadow|pam\.d/\S+|security/\S+)`,
		`|`, cmdStart, `(?:rm|mv|shred|truncate|unlink)\b[^\n;&|]*[ \t]["']?(?:/etc/(?:sudoers(?:\.d(?:/\S*)?)?|passwd|shadow|gshadow|pam\.d(?:/\S*)?))["']?`, wordEnd,
		`|`, cmdStart, `sed\b(?:[^\n&|;'"]|'[^'\n]*'|"[^"\n]*")*[ \t](?:-[a-zA-Z]*i(?:''|"")?|--in-place(?:=(?:''|"")?)?)[ \t](?:[^\n&|;'"]|'[^'\n]*'|"[^"\n]*")*["']?/etc/(?:sudoers(?:\.d/\S+)?|passwd|shadow|gshadow|pam\.d/\S+|security/\S+)`, wordEnd,
		`|`, cmdStart, `(?i:net1?(?:\.exe)?[ \t]+user[ \t]+\S+[^\n;&|]*/(?:active:no|delete)\b|net1?(?:\.exe)?[ \t]+localgroup[ \t]+administrators[ \t]+\S+[ \t]+/delete\b|Disable-LocalUser\b|Remove-LocalUser\b|Remove-LocalGroupMember\b[^\n;&|]*Administrators)`,
		`|`, cmdStart, `dscl\b[^\n;&|]*[ \t]-delete[ \t]+/Users/\S+`,
		`|`, cmdStart, `sysadminctl\b[^\n;&|]*[ \t]-deleteUser\b`,
		`)`)},
	{riskyResourceExhaust, hostRe(`(?:`,
		cmdStart, `(?:cat|pv)[ \t]+/dev/(?:zero|u?random)[ \t]*>>?[ \t]*`, fileTarget,
		`|`, cmdStart, `yes\b[^|\n]*>>?[ \t]*`, fileTarget,
		`|`, cmdStart, `tail\b[^\n;&|]*[ \t]/dev/zero\b`,
		`|(?i:\bfsutil(?:\.exe)?[ \t]+file[ \t]+createnew[ \t]+\S+[ \t]+\d{11,}\b)`,
		`)`)},
}

type riskyClass int

const (
	riskyOther riskyClass = iota
	riskyBash
	riskyBashSSG
	riskyFile
)

const ownedPipeExemption = false

func riskyScan(text string, class riskyClass) (name string, hard bool) {
	oneLine := spaceRe.ReplaceAllString(text, " ")
	windows := hostWindows(text)
	soft := ""
	for _, p := range riskyPatterns {
		if !riskyMatch(p, text, oneLine, windows) {
			continue
		}
		if riskyHostNames[p.name] && riskyVetoes(class) {
			return p.name, true
		}
		if soft == "" {
			soft = p.name
		}
	}
	return soft, false
}

func riskyMatch(p riskyPattern, text, oneLine string, windows []string) bool {
	var found bool
	if riskyHostNames[p.name] {
		found = p.re.MatchString(text) || anyMatch(p.re, windows)
	} else {
		found = p.re.MatchString(text) || p.re.MatchString(oneLine)
	}
	if !found {
		return false
	}
	return !(ownedPipeExemption && p.name == riskyCurlPipeShell && curlPipeOwned(text))
}

func riskyVetoes(class riskyClass) bool {
	return class == riskyOther || class == riskyBash
}

const hostWrapRows = 3

var promptRowRe = regexp.MustCompile(`^[ \t│❯>]*(?:\d+\.[ \t]|.*\?[ \t│]*$)`)

func hostWindows(text string) []string {
	rows := strings.Split(text, "\n")
	blank := func(row string) bool { return strings.Trim(row, " \t\r│") == "" }
	var out []string
	for i, row := range rows {
		if promptRowRe.MatchString(row) {
			break
		}
		if blank(row) {
			continue
		}
		end := i + 1
		for end < len(rows) && end <= i+hostWrapRows && !blank(rows[end]) && !promptRowRe.MatchString(rows[end]) {
			end++
		}
		if end > i+1 {
			out = append(out, strings.Join(rows[i:end], " "))
		}
	}
	return out
}

func anyMatch(re *regexp.Regexp, texts []string) bool {
	for _, s := range texts {
		if re.MatchString(s) {
			return true
		}
	}
	return false
}

func riskyName(text string) string {
	name, _ := riskyScan(text, riskyOther)
	return name
}

func riskyText(text string) bool { return riskyName(text) != "" }

func curlPipeOwned(text string) bool {
	rows := strings.Split(text, "\n")
	found := false
	for i, row := range rows {
		if !curlPipeShellRe.MatchString(row) {
			continue
		}
		cmd := strings.Trim(row, " \t\r│")
		if strings.HasSuffix(cmd, `\`) || !ownedegress.MatchPipeShell(cmd, builtinowned.Domain) {
			return false
		}
		found = true
		rows[i] = ""
	}
	if !found {
		return false
	}
	rest := strings.Join(rows, "\n")
	return !curlPipeShellRe.MatchString(rest) && !curlPipeShellRe.MatchString(spaceRe.ReplaceAllString(rest, " "))
}
