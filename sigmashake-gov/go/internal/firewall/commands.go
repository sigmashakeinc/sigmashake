package firewall

import (
	"fmt"
	"strconv"
	"strings"
)

type SuggestedCommand struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	Command     string `json:"command"`
	Description string `json:"description"`
}

const CommandNote = "SSG does not apply host firewall rules. Run this command in the governed terminal yourself."

func SuggestedCommands(goos string, backend Backend) []SuggestedCommand {
	allowRule := Rule{Port: 443, Proto: ProtoTCP}
	denyRule := Rule{Port: 22, Proto: ProtoTCP}
	statusCmd, _ := FormatHostCommand(goos, backend, "status", Rule{})
	enableCmd, _ := FormatHostCommand(goos, backend, "enable", Rule{})
	allowCmd, _ := FormatHostCommand(goos, backend, "allow", allowRule)
	denyCmd, _ := FormatHostCommand(goos, backend, "deny", denyRule)
	return []SuggestedCommand{
		{
			ID:          "status",
			Title:       "Show firewall status",
			Command:     statusCmd,
			Description: "Honest read of this host's firewall posture. SSG does not change anything.",
		},
		{
			ID:          "enable",
			Title:       "Enable firewall",
			Command:     enableCmd,
			Description: "Suggested enable command for this OS. Review it, then run it yourself.",
		},
		{
			ID:          "allow-https",
			Title:       "Allow HTTPS (example)",
			Command:     allowCmd,
			Description: "Example allow rule for TCP/443. Edit the port before running if you need a different one.",
		},
		{
			ID:          "deny-ssh",
			Title:       "Deny SSH (example)",
			Command:     denyCmd,
			Description: "Example deny rule for TCP/22. Review before running — this can lock you out of remote SSH.",
		},
	}
}

func FormatHostCommand(goos string, backend Backend, verb string, r Rule) (string, error) {
	verb = strings.ToLower(strings.TrimSpace(verb))
	switch verb {
	case "status", "enable", "disable":
	case "allow", "deny", "delete":
		if err := r.Validate(); err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("%w: unknown verb %q", ErrInvalidRule, verb)
	}
	switch goos {
	case "linux":
		return linuxHostCommand(backend, verb, r), nil
	case "darwin":
		return darwinHostCommand(verb, r), nil
	case "windows", "win32":
		return windowsHostCommand(verb, r), nil
	default:
		return "", fmt.Errorf("%w (running on %s)", ErrUnsupportedOS, goos)
	}
}

func linuxHostCommand(backend Backend, verb string, r Rule) string {
	if backend == BackendNFT {
		return linuxNFTCommand(verb, r)
	}
	return linuxUFWCommand(verb, r)
}

func linuxUFWCommand(verb string, r Rule) string {
	switch verb {
	case "status":
		return "sudo ufw status verbose"
	case "enable":
		return "sudo ufw enable"
	case "disable":
		return "sudo ufw disable"
	case "allow", "deny":
		return "sudo ufw " + strings.Join(printUFWRuleArgs(verb, r), " ")
	case "delete":
		return "sudo ufw delete " + strings.Join(printUFWRuleArgs("allow", r), " ")
	default:
		return "sudo ufw status verbose"
	}
}

func printUFWRuleArgs(verb string, r Rule) []string {
	if r.From != "" {
		args := []string{verb, "from", canonicalCIDR(r.From), "to", "any", "port", strconv.Itoa(r.Port), "proto", string(r.Proto)}
		if r.Comment != "" {
			args = append(args, "comment", r.Comment)
		}
		return args
	}
	args := []string{verb, strconv.Itoa(r.Port) + "/" + string(r.Proto)}
	if r.Comment != "" {
		args = append(args, "comment", r.Comment)
	}
	return args
}

func linuxNFTCommand(verb string, r Rule) string {
	switch verb {
	case "status":
		return "sudo nft list ruleset"
	case "enable":
		return "sudo nft add table inet ssg"
	case "disable":
		return "sudo nft delete table inet ssg"
	case "allow", "deny":
		verdict := "accept"
		if verb == "deny" {
			verdict = "drop"
		}
		parts := []string{"add", "rule", "inet", "ssg", "input"}
		if r.From != "" {
			parts = append(parts, "ip", "saddr", canonicalCIDR(r.From))
		}
		parts = append(parts, string(r.Proto), "dport", strconv.Itoa(r.Port), verdict)
		return "sudo nft " + strings.Join(parts, " ")
	case "delete":
		return "sudo nft list chain inet ssg input"
	default:
		return "sudo nft list ruleset"
	}
}

func darwinHostCommand(verb string, r Rule) string {
	sfw := "/usr/libexec/ApplicationFirewall/socketfilterfw"
	switch verb {
	case "status":
		return sfw + " --getglobalstate"
	case "enable":
		return "sudo " + sfw + " --setglobalstate on"
	case "disable":
		return "sudo " + sfw + " --setglobalstate off"
	case "allow", "deny":
		action := "pass"
		if verb == "deny" {
			action = "block"
		}
		from := "any"
		if r.From != "" {
			from = canonicalCIDR(r.From)
		}
		rule := fmt.Sprintf("%s in quick proto %s from %s to any port %d", action, r.Proto, from, r.Port)
		return "echo " + strconv.Quote(rule) + " | sudo pfctl -a com.sigmashake.ssg -f -"
	case "delete":
		return "sudo pfctl -a com.sigmashake.ssg -s rules"
	default:
		return sfw + " --getglobalstate"
	}
}

func windowsHostCommand(verb string, r Rule) string {
	switch verb {
	case "status":
		return "netsh advfirewall show allprofiles state"
	case "enable":
		return "netsh advfirewall set allprofiles state on"
	case "disable":
		return "netsh advfirewall set allprofiles state off"
	case "allow", "deny":
		action := "allow"
		if verb == "deny" {
			action = "block"
		}
		port := strconv.Itoa(r.Port)
		proto := strings.ToUpper(string(r.Proto))
		name := "ssg-fw-" + port + "-" + strings.ToLower(string(r.Proto))
		cmd := "netsh advfirewall firewall add rule name=" + name + " dir=in action=" + action + " protocol=" + proto + " localport=" + port + " profile=any"
		if r.From != "" {
			cmd += " remoteip=" + canonicalCIDR(r.From)
		}
		return cmd
	case "delete":
		port := strconv.Itoa(r.Port)
		proto := strings.ToUpper(string(r.Proto))
		name := "ssg-fw-" + port + "-" + strings.ToLower(string(r.Proto))
		return "netsh advfirewall firewall delete rule name=" + name + " protocol=" + proto + " localport=" + port
	default:
		return "netsh advfirewall show allprofiles state"
	}
}
