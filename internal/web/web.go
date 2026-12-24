package web

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/Lucklyric/sunstack/internal/core"
)

// DefaultPort is where the app listens on this machine.
const DefaultPort = 7732

// Config is the user's choice, in <home>/web.json. Off unless on.
type Config struct {
	On     bool     `json:"on"`
	Port   int      `json:"port,omitempty"`
	Logins []string `json:"logins,omitempty"`
	Secret string   `json:"secret,omitempty"`
	// ReadOnly: nothing can be changed from the app.
	ReadOnly bool `json:"read_only,omitempty"`
	// Tailnet: on this machine's Tailscale addresses. Without it the app is
	// for Tailscale Serve, as a file of v0.30.0 is.
	Tailnet bool `json:"tailnet,omitempty"`
}

func configPath() string { return filepath.Join(core.Home(), "web.json") }
func statusPath() string { return filepath.Join(core.Home(), "cache", "web.json") }

// Load reads the choice.
func Load() (c Config) {
	b, err := os.ReadFile(configPath())
	if err != nil || json.Unmarshal(b, &c) != nil || !c.On || c.Secret == "" || len(c.Logins) == 0 || c.Port < 1 || c.Port > 65535 {
		return Config{}
	}
	return c
}

var loginRe = regexp.MustCompile(`^[^\s,;<>"'\\]{1,254}$`)

// TurnOn records who may open the app and on which port. The secret stays
// while the app is on, so the address or the user's Serve entry stays good. It
// changes with the way in: an address is seen by more eyes than a Serve entry.
func TurnOn(logins []string, port int, readOnly, tailnet bool) (Config, error) {
	for _, l := range logins {
		if !loginRe.MatchString(l) {
			return Config{}, &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: fmt.Sprintf("%q is no login: give it as Tailscale shows it, such as ana@example.com", l)}
		}
	}
	c := Load()
	if c.Secret == "" || c.Tailnet != tailnet {
		c.Secret = core.NewToken() + core.NewToken()
	}
	c.On, c.Logins, c.ReadOnly, c.Tailnet = true, logins, readOnly, tailnet
	if port != 0 || c.Port == 0 {
		c.Port = port
	}
	if c.Port == 0 {
		c.Port = DefaultPort
	}
	return c, save(c)
}

// TurnOff forgets the logins and the secret.
func TurnOff() error { return save(Config{}) }

func save(c Config) error {
	b, err := json.MarshalIndent(c, "", "  ")
	if err == nil {
		err = core.WriteFile(configPath(), append(b, '\n'), 0o600)
	}
	if err != nil {
		return &core.Error{Code: core.ExitFail, Reason: "fs", Msg: err.Error()}
	}
	return nil
}

// Target is what the user gives to Tailscale Serve.
func (c Config) Target() string { return "http://127.0.0.1:" + strconv.Itoa(c.Port) + "/" + c.Secret }

// Address is what the user opens, on a device of the tailnet.
func (c Config) Address(m Machine) string {
	host := m.Name
	if host == "" {
		host = m.IPs[0]
	}
	return "http://" + net.JoinHostPort(host, strconv.Itoa(c.Port)) + "/" + c.Secret + "/"
}

// Status is what the connector says of the app.
type Status struct {
	PID  int `json:"pid"`
	Port int `json:"port,omitempty"`
	// Listening is the machine's Tailscale addresses that the app is on.
	Listening []string `json:"listening,omitempty"`
	Error     string   `json:"error,omitempty"`
	// Asked is when a request with a login last came.
	Asked string `json:"asked,omitempty"`
}

// ReadStatus is the connector's word, empty when none has said anything.
func ReadStatus() (s Status) {
	if b, err := os.ReadFile(statusPath()); err == nil {
		_ = json.Unmarshal(b, &s)
	}
	return s
}

func (s Status) write() {
	if b, err := json.Marshal(s); err == nil {
		_ = core.WriteFile(statusPath(), append(b, '\n'), 0o600)
	}
}

// watchEvery is how often the connector looks at the user's choice and at the
// machine's addresses, and retryAfter how long it waits after a failure when
// neither changed.
const (
	watchEvery = 2 * time.Second
	retryAfter = 5 * time.Second
)

// Run serves the app while the user has it on, for as long as the connector
// runs. A change of the choice closes every open page's connections, so one
// whose login is no longer allowed ends too.
func Run(logw io.Writer) {
	for s := (server{logw: logw}); ; time.Sleep(watchEvery) {
		s.look()
	}
}

// server is the app as the connector runs it now.
type server struct {
	logw  io.Writer
	c     Config
	stop  func()   // nil while it does not run
	ips   []string // the machine's Tailscale addresses when it started
	at    []string // those of them that it listens on
	here  []string // the interfaces' addresses at the last try
	tried time.Time
	said  string
}

// look brings the app in line with the user's choice and with Tailscale.
func (s *server) look() {
	c := Load()
	var here []string
	if c.Tailnet {
		here = localIPs()
	}
	if reflect.DeepEqual(c, s.c) {
		if s.stop != nil && slices.Equal(among(s.ips, here), s.at) || !c.On {
			return
		}
		if s.stop == nil && slices.Equal(here, s.here) && time.Since(s.tried) < retryAfter {
			return
		}
	}
	if s.stop != nil {
		s.stop()
		s.stop = nil
	}
	s.c, s.here = c, here
	if !c.On {
		os.Remove(statusPath())
		return
	}
	err := s.start()
	s.tried = time.Now()
	if err == nil {
		s.said = ""
		return
	}
	if s.said != err.Error() {
		s.said = err.Error()
		fmt.Fprintf(s.logw, "%s web: %v\n", time.Now().UTC().Format(time.RFC3339), err)
	}
	Status{PID: os.Getpid(), Error: s.said}.write()
}

// start listens and serves. On the tailnet that is each Tailscale address of
// the machine, since its name can lead to either, and never another address.
func (s *server) start() error {
	c, who, on := s.c, byServe, []string{"127.0.0.1"}
	s.ips, s.at = nil, nil
	if c.Tailnet {
		m, err := ThisMachine()
		if err != nil {
			return err
		}
		s.ips, s.at = m.IPs, among(m.IPs, s.here)
		if len(s.at) == 0 {
			return errors.New("no network interface has this machine's Tailscale address")
		}
		who, on = byConnection(), s.at
	}
	var listeners []net.Listener
	for _, ip := range on {
		l, err := net.Listen("tcp", net.JoinHostPort(ip, strconv.Itoa(c.Port)))
		if err != nil {
			for _, l := range listeners {
				l.Close()
			}
			return err
		}
		listeners = append(listeners, l)
	}
	st := Status{PID: os.Getpid(), Port: c.Port, Listening: s.at}
	st.write()
	var asked atomic.Int64
	seen := func() {
		now := time.Now()
		if last := asked.Load(); now.Unix()-last > 60 && asked.CompareAndSwap(last, now.Unix()) {
			said := st
			said.Asked = now.UTC().Format(time.RFC3339)
			said.write()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv := &http.Server{
		Handler:           &access{secret: c.Secret, who: who, logins: c.Logins, tailnet: c.Tailnet, readOnly: c.ReadOnly, seen: seen, next: Handler(Here{})},
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    64 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	for _, l := range listeners {
		go func() {
			if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
				Status{PID: os.Getpid(), Error: err.Error()}.write()
			}
		}()
	}
	followed := make(chan struct{})
	go func() { feed.follow(ctx, s.logw); close(followed) }()
	s.stop = func() { cancel(); _ = srv.Close(); <-followed }
	return nil
}

// Protect puts the access rules before a handler, for a sample of the app.
func Protect(secret string, logins []string, next http.Handler) http.Handler {
	return &access{secret: secret, who: byServe, logins: logins, seen: func() {}, next: next}
}
