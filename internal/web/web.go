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
// while the app is on, so the user's Serve entry stays good.
func TurnOn(logins []string, port int, readOnly bool) (Config, error) {
	for _, l := range logins {
		if !loginRe.MatchString(l) {
			return Config{}, &core.Error{Code: core.ExitUsage, Reason: "usage", Msg: fmt.Sprintf("%q is no login: give it as Tailscale shows it, such as ana@example.com", l)}
		}
	}
	c := Load()
	if c.Secret == "" {
		c.Secret = core.NewToken() + core.NewToken()
	}
	c.On, c.Logins, c.ReadOnly = true, logins, readOnly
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

// Status is what the connector says of the app.
type Status struct {
	PID   int    `json:"pid"`
	Port  int    `json:"port,omitempty"`
	Error string `json:"error,omitempty"`
	// Asked is when a request last came through Serve.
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

// watchEvery is how often the connector looks at the user's choice.
const watchEvery = 2 * time.Second

// Run serves the app while the user has it on, for as long as the connector
// runs. A change of the choice closes every open page's connections, so one
// whose login is no longer allowed ends too.
func Run(logw io.Writer) {
	var now Config
	var stop func()
	said := ""
	for ; ; time.Sleep(watchEvery) {
		c := Load()
		if reflect.DeepEqual(c, now) {
			continue
		}
		if stop != nil {
			stop()
			stop = nil
		}
		now = c
		if !c.On {
			os.Remove(statusPath())
			continue
		}
		end, err := start(c, logw)
		if err != nil {
			now = Config{} // tried again
			if said != err.Error() {
				said = err.Error()
				fmt.Fprintf(logw, "%s web: %v\n", time.Now().UTC().Format(time.RFC3339), err)
				Status{PID: os.Getpid(), Error: said}.write()
			}
			continue
		}
		stop, said = end, ""
	}
}

func start(c Config, logw io.Writer) (stop func(), err error) {
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(c.Port)))
	if err != nil {
		return nil, err
	}
	st := Status{PID: os.Getpid(), Port: c.Port}
	st.write()
	var asked atomic.Int64
	seen := func() {
		now := time.Now()
		if last := asked.Load(); now.Unix()-last > 60 && asked.CompareAndSwap(last, now.Unix()) {
			s := st
			s.Asked = now.UTC().Format(time.RFC3339)
			s.write()
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	srv := &http.Server{
		Handler:           &access{secret: c.Secret, logins: c.Logins, readOnly: c.ReadOnly, seen: seen, next: Handler(Here{})},
		ReadHeaderTimeout: 10 * time.Second,
		MaxHeaderBytes:    64 << 10,
		BaseContext:       func(net.Listener) context.Context { return ctx },
	}
	go func() {
		if err := srv.Serve(l); !errors.Is(err, http.ErrServerClosed) {
			Status{PID: os.Getpid(), Error: err.Error()}.write()
		}
	}()
	followed := make(chan struct{})
	go func() { feed.follow(ctx, logw); close(followed) }()
	return func() { cancel(); _ = srv.Close(); <-followed }, nil
}

// Protect puts the access rules before a handler, for a sample of the app.
func Protect(secret string, logins []string, next http.Handler) http.Handler {
	return &access{secret: secret, logins: logins, seen: func() {}, next: next}
}
