package hub

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ed25519"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/Lucklyric/sunstack/internal/core"
)

// Each host seals mail to the receiving host's X25519 key and signs it with
// its own Ed25519 key, so the hub carries mail it cannot read or forge
// (design §19.4). Go's standard library only.

// Keys are this host's key pairs, in ~/.sunstack/keys.json (0600).
type Keys struct {
	Seal []byte `json:"seal"` // X25519 private key
	Sign []byte `json:"sign"` // Ed25519 private key (seed and public key)
}

// PublicKeys are a host's public halves, as the roster carries them.
type PublicKeys struct {
	Seal string `json:"seal"` // base64 X25519 public key
	Sign string `json:"sign"` // base64 Ed25519 public key
}

func keysPath() string { return filepath.Join(core.Home(), "keys.json") }

// LoadKeys reads this host's keys, making them on first use. Making them
// runs under a lock and reads again, so every caller gets the pair on disk
// (§34.11).
func LoadKeys() (*Keys, error) {
	if k, err := readKeys(); k != nil || err != nil {
		return k, err
	}
	if err := os.MkdirAll(filepath.Join(core.Home(), "locks"), 0o700); err != nil {
		return nil, err
	}
	unlock, err := core.LockDir(filepath.Join(core.Home(), "locks", "keys"), "the host keys")
	if err != nil {
		return nil, err
	}
	defer unlock()
	if k, err := readKeys(); k != nil || err != nil {
		return k, err
	}
	var k Keys
	sk, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	_, sg, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	k = Keys{Seal: sk.Bytes(), Sign: sg}
	if err := writeJSON(keysPath(), &k, 0o600); err != nil {
		return nil, err
	}
	return &k, nil
}

// readKeys returns the keys on disk, or nil when there are none yet.
func readKeys() (*Keys, error) {
	var k Keys
	if err := readJSON(keysPath(), &k); err == nil && len(k.Seal) == 32 && len(k.Sign) == ed25519.PrivateKeySize {
		return &k, nil
	} else if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	return nil, nil
}

// Public returns the public halves.
func (k *Keys) Public() PublicKeys {
	sk, _ := ecdh.X25519().NewPrivateKey(k.Seal)
	return PublicKeys{
		Seal: base64.StdEncoding.EncodeToString(sk.PublicKey().Bytes()),
		Sign: base64.StdEncoding.EncodeToString(ed25519.PrivateKey(k.Sign).Public().(ed25519.PublicKey)),
	}
}

// Fingerprint is a short, readable digest of a host's public keys, for
// comparing on two screens.
func (p PublicKeys) Fingerprint() string {
	sum := sha256.Sum256([]byte(p.Seal + "\n" + p.Sign))
	s := strings.ToUpper(base64.RawStdEncoding.EncodeToString(sum[:12]))
	s = strings.NewReplacer("+", "X", "/", "Y").Replace(s)
	return s[0:4] + "-" + s[4:8] + "-" + s[8:12] + "-" + s[12:16]
}

func (p PublicKeys) equal(o PublicKeys) bool { return p.Seal == o.Seal && p.Sign == o.Sign }

func (p PublicKeys) valid() bool {
	a, err1 := base64.StdEncoding.DecodeString(p.Seal)
	b, err2 := base64.StdEncoding.DecodeString(p.Sign)
	return err1 == nil && err2 == nil && len(a) == 32 && len(b) == ed25519.PublicKeySize
}

// Letter is what only the receiving host reads.
type Letter struct {
	From        string `json:"from"` // the sender on its host: user, or <team>/<agent>
	To          string `json:"to"`   // the address on the receiving host
	Type        string `json:"type"`
	ReplyTo     string `json:"reply_to,omitempty"`
	FromSession string `json:"from_session,omitempty"`
	At          string `json:"at"`
	Body        string `json:"body"`
	// Op: who asks and why it is allowed, for the operation log. A host
	// before the log ignores it.
	Op *core.OpInfo `json:"op,omitempty"`

	log *core.OpLine // the asking host's begin line, written once the ID is known
	ask *asked       // the request that waits for an answer, noted once the ID is known
}

func mailAAD(id, from, to string) []byte { return []byte(id + "|" + from + "|" + to) }

// seal encrypts a letter to the receiving host and signs the result.
func seal(k *Keys, to PublicKeys, m *Mail, l *Letter) error {
	rpub, err := base64.StdEncoding.DecodeString(to.Seal)
	if err != nil {
		return err
	}
	peer, err := ecdh.X25519().NewPublicKey(rpub)
	if err != nil {
		return err
	}
	eph, err := ecdh.X25519().GenerateKey(rand.Reader)
	if err != nil {
		return err
	}
	shared, err := eph.ECDH(peer)
	if err != nil {
		return err
	}
	aad := mailAAD(m.ID, m.FromHost, m.ToHost)
	key, err := hkdf.Key(sha256.New, shared, append(eph.PublicKey().Bytes(), rpub...), "sunstack mail v1", 32)
	if err != nil {
		return err
	}
	plain, err := json.Marshal(l)
	if err != nil {
		return err
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	nonce := make([]byte, gcm.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return err
	}
	ct := gcm.Seal(nonce, nonce, plain, aad)
	m.Eph = base64.StdEncoding.EncodeToString(eph.PublicKey().Bytes())
	m.Sealed = base64.StdEncoding.EncodeToString(ct)
	m.Sig = base64.StdEncoding.EncodeToString(ed25519.Sign(ed25519.PrivateKey(k.Sign), signed(m)))
	return nil
}

func signed(m *Mail) []byte {
	s := m.ID + "|" + m.FromHost + "|" + m.ToHost + "|" + m.Eph + "|" + m.Sealed
	if m.InReply != "" {
		s += "|" + m.InReply
	}
	return []byte(s)
}

// open checks the sender's signature against its pinned key and decrypts.
func open(k *Keys, from PublicKeys, m *Mail) (*Letter, error) {
	spub, err := base64.StdEncoding.DecodeString(from.Sign)
	if err != nil || len(spub) != ed25519.PublicKeySize {
		return nil, errors.New("no key pinned for the sending host")
	}
	sig, err := base64.StdEncoding.DecodeString(m.Sig)
	if err != nil || !ed25519.Verify(ed25519.PublicKey(spub), signed(m), sig) {
		return nil, errors.New("bad signature: the message was changed, or not sent by that host")
	}
	epub, err := base64.StdEncoding.DecodeString(m.Eph)
	if err != nil {
		return nil, errors.New("bad envelope")
	}
	eph, err := ecdh.X25519().NewPublicKey(epub)
	if err != nil {
		return nil, errors.New("bad envelope")
	}
	sk, err := ecdh.X25519().NewPrivateKey(k.Seal)
	if err != nil {
		return nil, err
	}
	shared, err := sk.ECDH(eph)
	if err != nil {
		return nil, errors.New("bad envelope")
	}
	key, err := hkdf.Key(sha256.New, shared, append(epub, sk.PublicKey().Bytes()...), "sunstack mail v1", 32)
	if err != nil {
		return nil, err
	}
	ct, err := base64.StdEncoding.DecodeString(m.Sealed)
	if err != nil {
		return nil, errors.New("bad envelope")
	}
	block, _ := aes.NewCipher(key)
	gcm, _ := cipher.NewGCM(block)
	if len(ct) < gcm.NonceSize() {
		return nil, errors.New("bad envelope")
	}
	plain, err := gcm.Open(nil, ct[:gcm.NonceSize()], ct[gcm.NonceSize():], mailAAD(m.ID, m.FromHost, m.ToHost))
	if err != nil {
		return nil, errors.New("the message cannot be opened with this host's key")
	}
	var l Letter
	if err := json.Unmarshal(plain, &l); err != nil {
		return nil, errors.New("bad letter")
	}
	return &l, nil
}

// Pin is the key this host trusts for another host.
type Pin struct {
	Name    string      `json:"name"`
	Keys    PublicKeys  `json:"keys"`
	Changed *PublicKeys `json:"changed,omitempty"` // a different key the roster now shows
	// Former names this host was trusted under. They stay its own, so no
	// other host can take one over through later roster renames; org trust
	// moves one (§34.8).
	Former []string `json:"former,omitempty"`
	// Untrusted: pinned at first sight on the roster's word, and the user has
	// not run sunstack org trust for it. Such a host reads here like any
	// member; spawn and update wait for the user's trust. A pin made before
	// this field counts as trusted.
	Untrusted bool `json:"untrusted,omitempty"`
	// Control: the user of this host lets that host's user open a terminal
	// here (sunstack org trust --control). Never set by anything else, so it
	// is off for every host trusted before; a new key starts without it.
	Control bool `json:"control,omitempty"`
}

func pinsPath() string { return filepath.Join(remoteDir(), "pins.json") }

// lockPins serializes changes to pins.json: the connector's roster updates
// and the user's trust.
func lockPins() (func(), error) {
	return core.LockDir(filepath.Join(remoteDir(), "pins.lock"), "the pinned keys")
}

func loadPins() map[string]*Pin {
	pins := map[string]*Pin{}
	_ = readJSON(pinsPath(), &pins)
	return pins
}

// pinRoster pins hosts seen for the first time and marks changed keys.
// A host seen for the first time under a name another pinned host had is
// pinned as changed, so mail waits for the user's trust: the hub cannot
// hand a known name to a new key.
func pinRoster(r *Roster) error {
	unlock, err := lockPins()
	if err != nil {
		return err
	}
	defer unlock()
	pins := loadPins()
	named := map[string]string{} // lower-case name -> ID, before this roster, former names too
	for id, p := range pins {
		named[strings.ToLower(p.Name)] = id
	}
	for id, p := range pins { // a current name always wins over a former one
		for _, n := range p.Former {
			k := strings.ToLower(n)
			if prev, ok := named[k]; !ok {
				named[k] = id
			} else if prev != id && !strings.EqualFold(pins[prev].Name, n) {
				named[k] = "" // two hosts' former name: no roster gives it to either
			}
		}
	}
	changed := false
	for _, h := range r.Hosts {
		if !h.Keys.valid() || !idRe.MatchString(h.ID) || !nameRe.MatchString(h.Name) {
			continue
		}
		p := pins[h.ID]
		switch {
		case p == nil:
			if id, ok := named[strings.ToLower(h.Name)]; ok && id != h.ID {
				k := h.Keys
				pins[h.ID] = &Pin{Name: h.Name, Changed: &k, Untrusted: true}
			} else {
				pins[h.ID] = &Pin{Name: h.Name, Keys: h.Keys, Untrusted: true}
			}
			changed = true
		case p.Keys != h.Keys && (p.Changed == nil || *p.Changed != h.Keys):
			k := h.Keys
			p.Changed, changed = &k, true
		case p.Keys == h.Keys && p.Changed != nil:
			p.Changed, changed = nil, true
		}
		if p != nil && p.Name != h.Name {
			// A name another pinned host had stays with that host.
			if id, ok := named[strings.ToLower(h.Name)]; !ok || id == h.ID {
				if p.Keys.valid() { // a name never trusted is not kept
					p.Former = addName(p.Former, p.Name)
				}
				p.Name, changed = h.Name, true
			}
		}
	}
	if !changed {
		return nil
	}
	return writeJSON(pinsPath(), pins, 0o600)
}

// Trust accepts a host's new key after the user compared fingerprints, or,
// for a host pinned at first sight, accepts it for spawn and update.
func Trust(name string) (string, error) {
	unlock, err := lockPins()
	if err != nil {
		return "", err
	}
	defer unlock()
	pins := loadPins()
	// The roster now gives this name to a host pinned with the key it shows,
	// but the name is still another's: trusting moves it (§34.8).
	if r := cachedHosts(); r != nil {
		if h := r.byName(name); h != nil {
			if p := pins[h.ID]; p != nil && p.Changed == nil && p.Keys == h.Keys && !strings.EqualFold(p.Name, name) {
				giveName(pins, h.ID, h.Name)
				return p.Keys.Fingerprint(), writeJSON(pinsPath(), pins, 0o600)
			}
		}
	}
	var hit, same *Pin
	hitID := ""
	for id, p := range pins {
		if !strings.EqualFold(p.Name, name) {
			continue
		}
		if p.Changed == nil {
			same = p
			continue
		}
		if hit != nil {
			return "", failErr("ambiguous", "two hosts called %s have new keys; ask the hub's user to revoke the wrong one", name)
		}
		hit, hitID = p, id
	}
	switch {
	case hit != nil:
		if !hit.Keys.valid() {
			hit.Former = nil // names it held before any key was trusted were never its own
		}
		hit.Keys, hit.Changed, hit.Untrusted, hit.Control = *hit.Changed, nil, false, false
		giveName(pins, hitID, hit.Name) // the name is this key's alone now
		return hit.Keys.Fingerprint(), writeJSON(pinsPath(), pins, 0o600)
	case same != nil && same.Untrusted:
		same.Untrusted = false
		return same.Keys.Fingerprint(), writeJSON(pinsPath(), pins, 0o600)
	case same != nil:
		return "", failErr("unchanged", "%s's key has not changed (%s)", same.Name, same.Keys.Fingerprint())
	}
	return "", failErr("not_found", "no pinned host %s (sunstack org keys lists them)", name)
}

// SetControl lets the host called name open a terminal here, or takes that
// back. The host must be trusted first.
func SetControl(name string, on bool) (fingerprint string, err error) {
	unlock, err := lockPins()
	if err != nil {
		return "", err
	}
	defer unlock()
	id, _, err := pinByName(name)
	if err != nil {
		return "", err
	}
	pins := loadPins()
	p := pins[id]
	if on && p.Untrusted {
		return "", failErr("untrusted", "%s is not trusted here yet: sunstack org trust %s", name, name)
	}
	p.Control = on
	return p.Keys.Fingerprint(), writeJSON(pinsPath(), pins, 0o600)
}

// ControlWarning is what control allows, printed when it is given.
const ControlWarning = `  control: that host's user may open this host's tmux as if sitting at it: see and type in every
           pane, start and end programs, and answer any prompt, with your account's rights here.
           Only the user, never an agent. Each terminal is in log/ops.jsonl on both hosts
`

// KeysText is `sunstack org keys`: this host's fingerprint and the ones it
// trusts, to compare on two screens.
func KeysText() (string, error) {
	k, err := LoadKeys()
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("This host (" + core.ThisHost().Name + "): " + k.Public().Fingerprint() + "\n")
	pins := loadPins()
	if len(pins) > 0 {
		b.WriteString("Trusted keys of the other hosts:\n")
	}
	for id, p := range pins {
		if id == core.ThisHost().ID {
			continue
		}
		line := "  " + p.Name + ": " + p.Keys.Fingerprint()
		if !p.Keys.valid() && p.Changed != nil {
			line = "  " + p.Name + ": NEW HOST under a name another host had, key " + p.Changed.Fingerprint() + " (mail refused; compare, then sunstack org trust " + p.Name + ")"
		} else if p.Changed != nil {
			line += "  KEY CHANGED to " + p.Changed.Fingerprint() + " (mail refused; compare, then sunstack org trust " + p.Name + ")"
		}
		b.WriteString(line + "\n")
	}
	return b.String(), nil
}

func addName(list []string, n string) []string {
	for _, x := range list {
		if strings.EqualFold(x, n) {
			return list
		}
	}
	return append(list, n)
}

func dropName(list []string, n string) []string {
	var out []string
	for _, x := range list {
		if !strings.EqualFold(x, n) {
			out = append(out, x)
		}
	}
	return out
}

// giveName makes name the pin id's alone: no other pin keeps it, as its
// current name or a former one. One the pin had before stays its former.
func giveName(pins map[string]*Pin, id, name string) {
	for oid, o := range pins {
		o.Former = dropName(o.Former, name)
		if oid != id && strings.EqualFold(o.Name, name) {
			o.Name = oid // a revoked or replaced host keeps no name
		}
	}
	p := pins[id]
	if !strings.EqualFold(p.Name, name) {
		p.Former = addName(p.Former, p.Name)
	}
	p.Name = name
}
