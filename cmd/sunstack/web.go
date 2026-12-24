package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
	"github.com/Lucklyric/sunstack/internal/web"
)

// webCommand is sunstack web: whether the connector serves the web app, and
// to whom. It asks Tailscale who and where this machine is, and changes
// nothing there: the command for Tailscale Serve is printed, never run.
func webCommand(rest []string, out io.Writer) error {
	a, err := parse(rest, "login also port", "read-only serve json")
	if err == nil {
		err = a.atMost(1, "web")
	}
	if err != nil {
		return err
	}
	usage := func(msg string) error {
		return &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: msg}
	}
	sub := ""
	if len(a.pos) == 1 {
		sub = a.pos[0]
	}
	if sub != "on" && (a.has("login") || a.has("also") || a.has("port") || a.has("read-only") || a.has("serve")) || sub != "" && sub != "on" && sub != "off" {
		return usage("sunstack web [on [--login LOGIN[,LOGIN]] [--port N] [--read-only] [--serve] | on --also LOGIN | off] [--json]")
	}
	if sub != "" {
		if err := core.UserOnly("sunstack web " + sub); err != nil {
			return err
		}
	}
	was := web.Load()
	// Asked once, and only where the answer is used.
	here := sync.OnceValues(web.ThisMachine)
	switch sub {
	case "on":
		logins := was.Logins
		if a.has("login") {
			logins = nil
		}
		if len(logins) == 0 && !a.has("login") {
			m, err := here()
			if err != nil {
				return usage(fmt.Sprintf("%v, so say who may open the app: sunstack web on --login ana@example.com (your Tailscale login)", err))
			}
			if m.Login == "" {
				return usage("this machine is signed in to Tailscale as no person, so say who may open the app: sunstack web on --login ana@example.com (your Tailscale login)")
			}
			logins = []string{m.Login}
		}
		for _, l := range strings.Split(a.flags["login"]+","+a.flags["also"], ",") {
			if l = strings.TrimSpace(l); l != "" && !slices.Contains(logins, l) {
				logins = append(logins, l)
			}
		}
		if len(logins) == 0 {
			return usage("--login needs a Tailscale login, such as ana@example.com")
		}
		port := 0
		if v := a.flags["port"]; v != "" {
			if port, err = strconv.Atoi(v); err != nil || port < 1024 || port > 65535 {
				return usage("--port is 1024 to 65535")
			}
		}
		// To add a person changes nothing else.
		readOnly, tailnet := a.has("read-only"), !a.has("serve")
		if a.has("also") && was.On {
			readOnly, tailnet = readOnly || was.ReadOnly, tailnet && was.Tailnet
		}
		if _, err := web.TurnOn(logins, port, readOnly, tailnet); err != nil {
			return err
		}
	case "off":
		if err := web.TurnOff(); err != nil {
			return err
		}
	}
	c, st := web.Load(), web.ReadStatus()
	address, unknown := "", error(nil)
	if c.On && c.Tailnet {
		var m web.Machine
		if m, unknown = here(); unknown == nil {
			address = c.Address(m)
		}
	}
	if a.has("json") {
		v := map[string]any{"schema": 1, "on": c.On}
		if c.On {
			v["port"], v["logins"], v["connector"], v["error"], v["asked"], v["read_only"] = c.Port, c.Logins, hub.ConnectorRunning(), st.Error, st.Asked, c.ReadOnly
			if c.Tailnet {
				v["mode"], v["address"], v["listening"] = "tailnet", address, append([]string{}, st.Listening...)
			} else {
				v["mode"], v["target"] = "serve", c.Target()
			}
		}
		return json.NewEncoder(out).Encode(v)
	}
	tailscale := web.TailscaleCommand()
	if tailscale == "" {
		tailscale = "tailscale"
	}
	if was.On && !was.Tailnet && (!c.On || c.Tailnet) {
		defer fmt.Fprintf(out, "The Tailscale Serve entry of before leads nowhere now. To remove it, see it with: %s serve status\n", tailscale)
	}
	if !c.On {
		fmt.Fprintln(out, "sunstack: the web app is off (sunstack web on, in a terminal)")
		return nil
	}
	fmt.Fprintf(out, "sunstack: the web app is on, for %s%s\n", strings.Join(c.Logins, ", "), map[bool]string{true: ", to read only"}[c.ReadOnly])
	switch {
	case address != "":
		fmt.Fprintf(out, "Open it on a device that is signed in to Tailscale as one of them:\n  %s\nThe end of the address is a secret: do not share it.\n", address)
	case c.Tailnet:
		fmt.Fprintf(out, "Its address is not known now: %v. sunstack web shows it later.\n", unknown)
	case sub == "on" && (was.Port != c.Port || was.Secret != c.Secret) || st.Asked == "":
		fmt.Fprintf(out, "To open it from your other devices, run this once, yourself:\n  %s serve --bg %s\nIt prints the address. The end of the line is a secret of this machine: do not share it.\n", tailscale, c.Target())
	}
	switch {
	case !hub.ConnectorRunning():
		fmt.Fprintln(out, "No connector runs on this host, so nothing serves it yet: sunstack hub connect --install starts one.")
	case sub != "": // the connector has not looked yet
	case st.Error != "":
		fmt.Fprintln(out, core.VisibleControls("It cannot be served now, and is tried again: "+st.Error))
	case c.Tailnet && len(st.Listening) == 0:
		fmt.Fprintln(out, "The connector has not opened it yet. That takes a few seconds.")
	case st.Asked != "":
		fmt.Fprintln(out, "Last asked"+map[bool]string{false: " through Tailscale Serve"}[c.Tailnet]+": "+st.Asked)
	}
	return nil
}
