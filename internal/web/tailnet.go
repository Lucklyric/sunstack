package web

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// tailscalePlaces are where the command is when PATH does not have it. The
// Mac app puts nothing on PATH, and a service may run with a short one.
var tailscalePlaces = []string{
	"/Applications/Tailscale.app/Contents/MacOS/Tailscale",
	"/usr/bin/tailscale", "/usr/local/bin/tailscale", "/opt/homebrew/bin/tailscale",
	"/home/linuxbrew/.linuxbrew/bin/tailscale", "/snap/bin/tailscale",
}

// TailscaleCommand is how to call Tailscale on this machine: "tailscale" when
// PATH has it, else its full path, "" when it is in no known place.
func TailscaleCommand() string {
	if _, err := exec.LookPath("tailscale"); err == nil {
		return "tailscale"
	}
	for _, p := range tailscalePlaces {
		if fi, err := os.Stat(p); err == nil && fi.Mode().IsRegular() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// askTailscale runs a command that only reads. Its own words stay out of the
// error: they can name devices.
func askTailscale(v any, args ...string) error {
	command := TailscaleCommand()
	if command == "" {
		return errors.New("there is no tailscale command on this machine")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c := exec.CommandContext(ctx, command, args...)
	// Without this the Mac app's binary takes a start without a terminal for
	// a start of the app, and answers nothing with exit 0.
	c.Env = append(os.Environ(), "TAILSCALE_BE_CLI=1")
	c.WaitDelay = time.Second
	out, err := c.Output()
	switch {
	case ctx.Err() != nil:
		return errors.New("tailscale " + args[0] + " did not answer")
	case err != nil || json.Unmarshal(out, v) != nil:
		return errors.New("tailscale " + args[0] + " failed")
	}
	return nil
}

// Machine is this machine as Tailscale knows it.
type Machine struct {
	IPs   []string
	Name  string // in the tailnet, "" without MagicDNS
	Login string // of the person it is signed in as, "" for a tagged one
}

// ThisMachine asks Tailscale. It is an error when Tailscale is not up.
func ThisMachine() (Machine, error) {
	var s struct {
		BackendState string
		Self         struct {
			DNSName      string
			UserID       int64
			TailscaleIPs []string
			Tags         []string
		}
		User           map[string]struct{ LoginName string }
		CurrentTailnet struct{ MagicDNSEnabled bool }
	}
	if err := askTailscale(&s, "status", "--json", "--peers=false"); err != nil {
		return Machine{}, err
	}
	if s.BackendState != "Running" || len(s.Self.TailscaleIPs) == 0 {
		return Machine{}, errors.New("Tailscale is not connected on this machine")
	}
	m := Machine{IPs: s.Self.TailscaleIPs}
	if s.CurrentTailnet.MagicDNSEnabled {
		m.Name = strings.TrimSuffix(s.Self.DNSName, ".")
	}
	if len(s.Self.Tags) == 0 {
		b, _ := json.Marshal(s.Self.UserID)
		m.Login = s.User[string(b)].LoginName
	}
	return m, nil
}

// localIPs are the addresses of this machine's interfaces.
var localIPs = func() (ips []string) {
	addrs, _ := net.InterfaceAddrs()
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok {
			ips = append(ips, n.IP.String())
		}
	}
	return ips
}

// among keeps those of ips that are in here.
func among(ips, here []string) (up []string) {
	for _, ip := range ips {
		if slices.Contains(here, ip) {
			up = append(up, ip)
		}
	}
	return up
}

// byConnection says who asks from the connection's own address, as Tailscale
// knows it. No header of the request counts, since the client writes them.
// Tailscale is asked at most once a second for one device.
func byConnection() func(*http.Request) (login, refused string) {
	var asked recent[string]
	return func(r *http.Request) (string, string) {
		// Through a proxy on this machine, everyone would look like its owner.
		if len(r.Header.Values("X-Forwarded-For")) > 0 || len(r.Header.Values("Forwarded")) > 0 {
			return "", "proxy"
		}
		ip, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			return "", "whois_failed"
		}
		login, err := asked.get(ip, func() (string, error) {
			var who struct {
				Node        *struct{ Tags []string }
				UserProfile struct{ LoginName string }
			}
			if err := askTailscale(&who, "whois", "--json", r.RemoteAddr); err != nil {
				return "", err
			}
			if who.Node == nil {
				return "", errors.New("tailscale whois named no device")
			}
			if len(who.Node.Tags) > 0 {
				return "", nil
			}
			return strings.TrimSpace(core.VisibleControls(who.UserProfile.LoginName)), nil
		})
		switch {
		case err != nil:
			return "", "whois_failed"
		case login == "":
			return "", "no_login"
		}
		return login, ""
	}
}
