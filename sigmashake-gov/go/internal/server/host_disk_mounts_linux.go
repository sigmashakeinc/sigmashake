//go:build linux

package server

import "strings"

const hostDiskMountinfoMax = 4 << 20

var hostDiskRealFS = map[string]bool{
	"ext2": true, "ext3": true, "ext4": true, "xfs": true, "btrfs": true,
	"zfs": true, "f2fs": true, "vfat": true, "exfat": true, "ntfs": true,
	"ntfs3": true, "fuseblk": true, "hfsplus": true,
}

var hostDiskSkipPrefixes = []string{"/proc", "/sys", "/dev", "/run", "/snap"}

const hostDiskRemovablePrefix = "/run/media/"

func hostDiskMountPaths() []string {
	raw := readSmallRegularFile("/proc/self/mountinfo", hostDiskMountinfoMax)
	if raw == nil {
		return nil
	}
	return hostDiskParseMountinfo(string(raw))
}

type hostDiskMount struct{ mp, key string }

func hostDiskParseMountinfo(text string) []string {
	var kept []hostDiskMount
	index := map[string]int{}
	for _, line := range strings.Split(text, "\n") {
		m, ok := hostDiskKeepMountLine(line)
		if !ok {
			continue
		}
		i, dup := index[m.key]
		switch {
		case !dup:
			index[m.key] = len(kept)
			kept = append(kept, m)
		case len(m.mp) < len(kept[i].mp):
			kept[i].mp = m.mp
		}
	}
	var out []string
	seen := map[string]bool{}
	for _, m := range kept {
		if seen[m.mp] || len(out) >= hostDiskMaxCandidates {
			continue
		}
		seen[m.mp] = true
		out = append(out, m.mp)
	}
	return out
}

func hostDiskKeepMountLine(line string) (m hostDiskMount, ok bool) {
	f := strings.Fields(line)
	fs, source := hostDiskMountinfoTail(f)
	if !hostDiskRealFS[fs] {
		return hostDiskMount{}, false
	}
	mp := hostDiskUnescapeMount(f[4])
	if mp == "" || mp[0] != '/' || hostDiskSkipMount(mp) {
		return hostDiskMount{}, false
	}
	return hostDiskMount{mp: mp, key: hostDiskMountKey(f[2], source)}, true
}

func hostDiskMountKey(majorMinor, source string) string {
	if strings.HasPrefix(source, "/dev/") {
		return source
	}
	return majorMinor
}

func hostDiskMountinfoTail(f []string) (fs, source string) {
	for i := 6; i < len(f); i++ {
		if f[i] != "-" {
			continue
		}
		if i+1 < len(f) {
			fs = f[i+1]
		}
		if i+2 < len(f) {
			source = f[i+2]
		}
		return fs, source
	}
	return "", ""
}

func hostDiskSkipMount(mp string) bool {
	if strings.HasPrefix(mp, hostDiskRemovablePrefix) {
		return false
	}
	for _, p := range hostDiskSkipPrefixes {
		if mp == p || strings.HasPrefix(mp, p+"/") {
			return true
		}
	}
	return false
}

func hostDiskUnescapeMount(s string) string {
	if !strings.Contains(s, `\`) {
		return s
	}
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' && i+3 < len(s) && hostDiskIsOctal3(s[i+1:i+4]) {
			b.WriteByte((s[i+1]-'0')<<6 | (s[i+2]-'0')<<3 | (s[i+3] - '0'))
			i += 3
			continue
		}
		b.WriteByte(s[i])
	}
	return b.String()
}

func hostDiskIsOctal3(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if s[i] < '0' || s[i] > '7' {
			return false
		}
	}
	return s[0] <= '3'
}
