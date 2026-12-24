package main

import (
	"encoding/json"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"

	"github.com/Lucklyric/sunstack/internal/core"
	"github.com/Lucklyric/sunstack/internal/hub"
	"github.com/Lucklyric/sunstack/internal/web"
)

// webCommand is sunstack web: whether the connector serves the web app, and
// to whom. The Tailscale command is printed, never run.
func webCommand(rest []string, out io.Writer) error {
	a, err := parse(rest, "login also port", "read-only json")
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
	if sub != "on" && (a.has("login") || a.has("also") || a.has("port") || a.has("read-only")) || sub != "" && sub != "on" && sub != "off" {
		return usage("sunstack web [on --login LOGIN[,LOGIN] [--port N] [--read-only] | on --also LOGIN | off] [--json]")
	}
	if sub != "" {
		if err := core.UserOnly("sunstack web " + sub); err != nil {
			return err
		}
	}
	was := web.Load()
	switch sub {
	case "on":
		logins := was.Logins
		if a.has("login") {
			logins = nil
		}
		for _, l := range strings.Split(a.flags["login"]+","+a.flags["also"], ",") {
			if l = strings.TrimSpace(l); l != "" && !slices.Contains(logins, l) {
				logins = append(logins, l)
			}
		}
		if len(logins) == 0 {
			return usage("say who may open it: sunstack web on --login ana@example.com (your Tailscale login; everyone on the list can read everything and do what you can)")
		}
		port := 0
		if v := a.flags["port"]; v != "" {
			if port, err = strconv.Atoi(v); err != nil || port < 1024 || port > 65535 {
				return usage("--port is 1024 to 65535")
			}
		}
		if _, err := web.TurnOn(logins, port, a.has("read-only") || a.has("also") && was.ReadOnly); err != nil {
			return err
		}
	case "off":
		if err := web.TurnOff(); err != nil {
			return err
		}
	}
	c, st := web.Load(), web.ReadStatus()
	if a.has("json") {
		v := map[string]any{"schema": 1, "on": c.On}
		if c.On {
			v["port"], v["logins"], v["target"], v["connector"], v["error"], v["asked"], v["read_only"] = c.Port, c.Logins, c.Target(), hub.ConnectorRunning(), st.Error, st.Asked, c.ReadOnly
		}
		return json.NewEncoder(out).Encode(v)
	}
	if !c.On {
		fmt.Fprintln(out, "sunstack: the web app is off (sunstack web on --login <your Tailscale login>, in a terminal)")
		if was.On {
			fmt.Fprintln(out, "Its Tailscale Serve entry leads nowhere now. To remove it, see it with: tailscale serve status")
		}
		return nil
	}
	fmt.Fprintf(out, "sunstack: the web app is on, on port %d of this machine, for %s%s\n", c.Port, strings.Join(c.Logins, ", "), map[bool]string{true: ", to read only"}[c.ReadOnly])
	if sub == "on" && (was.Port != c.Port || was.Secret != c.Secret) || st.Asked == "" {
		fmt.Fprintf(out, "To open it from your other devices, run this once, yourself:\n  tailscale serve --bg %s\nIt prints the address. The end of the line is a secret of this machine: do not share it.\n", c.Target())
	}
	switch {
	case !hub.ConnectorRunning():
		fmt.Fprintln(out, "No connector runs on this host, so nothing serves it yet: sunstack hub connect --install starts one.")
	case st.Error != "":
		fmt.Fprintln(out, core.VisibleControls("It cannot be served: "+st.Error))
	case st.Asked != "" && sub == "":
		fmt.Fprintln(out, "Last asked through Tailscale Serve: "+st.Asked)
	}
	return nil
}
