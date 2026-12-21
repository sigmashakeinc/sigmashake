package terminal

import "strings"

var remoteShellComms = map[string]bool{
	"ssh": true, "plink": true, "mosh": true, "mosh-client": true, "et": true, "telnet": true,
}

var containerExecComms = map[string]bool{
	"docker": true, "docker-compose": true, "podman": true, "podman-compose": true, "kubectl": true, "nerdctl": true,
	"oc": true,
}

var nixRemoteComms = buildNixRemoteComms()

func buildNixRemoteComms() map[string]bool {
	out := make(map[string]bool, len(remoteShellComms)+len(containerExecComms)+len(attachClientRefusers))
	for name := range remoteShellComms {
		out[name] = true
	}
	for name := range containerExecComms {
		out[name] = true
	}
	for name := range attachClientRefusers {
		out[name] = true
	}
	return out
}

var winDistroLauncherPrefixes = []string{
	"ubuntu", "debian", "kali", "opensuse", "sles", "oraclelinux", "alpine", "fedora", "pengwin", "wlinux", "archlinux",
	"almalinux", "suse", "openeuler",
}

func winIsDistroLauncher(comm string) bool {
	if comm == "" {
		return false
	}
	for _, p := range winDistroLauncherPrefixes {
		if strings.HasPrefix(comm, p) {
			return true
		}
	}
	return false
}

func winIsSystem32Bash(path string) bool {
	p := strings.ToLower(strings.ReplaceAll(path, "/", `\`))
	p = strings.TrimRight(p, ". ")
	for _, dir := range []string{`\system32\bash.exe`, `\sysnative\bash.exe`, `\syswow64\bash.exe`} {
		if strings.HasSuffix(p, dir) {
			return true
		}
	}
	return false
}

func argvIsInteractiveContainerCall(argv []string) bool {
	if len(argv) < 2 {
		return false
	}
	args := containerArgsBeforeDashes(argv[1:])
	verb, word := containerFindVerb(argv[0], args)
	if verb < 0 {
		return false
	}
	if containerVerbIsAlwaysInteractive(argv[0], word) {
		return true
	}
	if (word == "exec" || word == "run") && containerIsCompose(argv[0], args[:verb]) {
		return true
	}
	for _, a := range args[verb+1:] {
		if containerInteractiveFlag(strings.ToLower(a)) {
			return true
		}
	}
	return false
}

func containerVerbIsAlwaysInteractive(prog, word string) bool {
	return word == "attach" || (containerProgName(prog) == "oc" && (word == "rsh" || word == "debug"))
}

func containerArgsBeforeDashes(args []string) []string {
	for i, a := range args {
		if a == "--" {
			return args[:i]
		}
	}
	return args
}

func containerFindVerb(prog string, args []string) (int, string) {
	isOc := containerProgName(prog) == "oc"
	for i, a := range args {
		low := strings.ToLower(a)
		if containerVerbs[low] || (low == "rsh" && isOc) {
			return i, low
		}
	}
	return -1, ""
}

var containerVerbs = map[string]bool{"exec": true, "run": true, "attach": true, "debug": true, "start": true}

func containerProgName(prog string) string {
	if i := strings.LastIndexAny(prog, `/\`); i >= 0 {
		prog = prog[i+1:]
	}
	return strings.TrimSuffix(strings.ToLower(prog), ".exe")
}

func containerIsCompose(prog string, before []string) bool {
	prog = containerProgName(prog)
	if prog == "docker-compose" || prog == "podman-compose" {
		return true
	}
	for _, a := range before {
		if strings.EqualFold(a, "compose") {
			return true
		}
	}
	return false
}

func containerInteractiveFlag(a string) bool {
	if strings.HasPrefix(a, "--") {
		name := a[2:]
		if i := strings.IndexByte(name, '='); i >= 0 {
			name = name[:i]
		}
		return name == "interactive" || name == "tty" || name == "stdin"
	}
	return len(a) >= 2 && a[0] == '-' && strings.ContainsAny(a[1:], "it")
}

func nixRemoteLauncherUnder(root int, children func(int) ([]int, bool), comm func(int) (string, bool), argvOf func(int) ([]string, bool)) bool {
	if root <= 0 || children == nil || comm == nil {
		return false
	}
	pids, names, cutOff := nixWalkRemote(root, children, comm)
	if cutOff {
		return true
	}
	for _, pid := range pids {
		name := names[pid]
		if remoteShellComms[name] {
			return true
		}
		if containerExecComms[name] && containerCallRefuses(pid, argvOf) {
			return true
		}
		if attachCallRefuses(name, pid, argvOf) {
			return true
		}
	}
	return false
}

func nixWalkRemote(root int, children func(int) ([]int, bool), comm func(int) (string, bool)) (pids []int, names map[int]string, cutOff bool) {
	unreadable := false
	kidsOf := func(pid int) []int {
		kids, ok := children(pid)
		if !ok {
			unreadable = true
		}
		return kids
	}
	names = map[int]string{}
	want := func(pid int) bool {
		name, ok := comm(pid)
		if !ok {
			unreadable = true
		}
		names[pid] = name
		return nixRemoteComms[name]
	}
	pids, truncated := winSubtreePidsFunc(root, kidsOf, want)
	return pids, names, unreadable || truncated
}

func containerCallRefuses(pid int, argvOf func(int) ([]string, bool)) bool {
	if argvOf == nil {
		return true
	}
	argv, ok := argvOf(pid)
	return !ok || argvIsInteractiveContainerCall(argv)
}
