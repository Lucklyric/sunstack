package setup

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// field is one key of a JSON object, kept in file order.
type field struct {
	Key string
	Val json.RawMessage
}

// parseObject decodes one complete JSON object without losing key order. It
// rejects anything else: truncated input, trailing content, comments, and
// duplicate keys, so a file is never rewritten from a partial reading.
func parseObject(b []byte) ([]field, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		return nil, errors.New("not a JSON object")
	}
	var fs []field
	seen := map[string]bool{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, err
		}
		key, ok := t.(string)
		if !ok {
			return nil, errors.New("invalid object key")
		}
		if seen[key] {
			return nil, fmt.Errorf("duplicate key %q", key)
		}
		seen[key] = true
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, err
		}
		fs = append(fs, field{key, v})
	}
	if t, err := dec.Token(); err != nil || t != json.Delim('}') {
		return nil, errors.New("unterminated JSON object")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, errors.New("unexpected content after the JSON object")
	}
	return fs, nil
}

func encodeObject(fs []field) []byte {
	var b bytes.Buffer
	b.WriteByte('{')
	for i, f := range fs {
		if i > 0 {
			b.WriteByte(',')
		}
		k, _ := json.Marshal(f.Key)
		b.Write(k)
		b.WriteByte(':')
		b.Write(f.Val)
	}
	b.WriteByte('}')
	return b.Bytes()
}

func get(fs []field, key string) (json.RawMessage, int) {
	for i, f := range fs {
		if f.Key == key {
			return f.Val, i
		}
	}
	return nil, -1
}

func set(fs []field, key string, v json.RawMessage) []field {
	if _, i := get(fs, key); i >= 0 {
		fs[i].Val = v
		return fs
	}
	return append(fs, field{key, v})
}

// editRule adds (add=true) or removes rule in permissions.<list> ("allow" or
// "ask"), keeping the rest of the file and its key order. It reports whether
// anything changed.
func editRule(src []byte, list, rule string, add bool) ([]byte, bool, error) {
	if len(bytes.TrimSpace(src)) == 0 {
		src = []byte("{}")
	}
	top, err := parseObject(src)
	if err != nil {
		return nil, false, err
	}
	permRaw, _ := get(top, "permissions")
	if permRaw == nil {
		permRaw = json.RawMessage("{}")
	}
	perm, err := parseObject(permRaw)
	if err != nil {
		return nil, false, fmt.Errorf("permissions: %w", err)
	}
	var allow []string
	if raw, _ := get(perm, list); raw != nil {
		if err := json.Unmarshal(raw, &allow); err != nil {
			return nil, false, fmt.Errorf("permissions.%s: %w", list, err)
		}
	}
	has := false
	var kept []string
	for _, r := range allow {
		if r == rule {
			has = true
			if !add {
				continue
			}
		}
		kept = append(kept, r)
	}
	if has == add {
		return src, false, nil
	}
	if add {
		kept = append(kept, rule)
	}
	if kept == nil {
		kept = []string{}
	}
	allowRaw, _ := json.Marshal(kept)
	perm = set(perm, list, allowRaw)
	top = set(top, "permissions", encodeObject(perm))
	var out bytes.Buffer
	if err := json.Indent(&out, encodeObject(top), "", "  "); err != nil {
		return nil, false, err
	}
	out.WriteByte('\n')
	return out.Bytes(), true, nil
}

// replaceIfUnchanged atomically replaces path with data, unless its content no
// longer equals want (someone edited it since we read it).
func replaceIfUnchanged(path string, want, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".sunstack.*")
	if err != nil {
		return err
	}
	name := tmp.Name()
	defer os.Remove(name)
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Chmod(name, mode); err != nil {
		return err
	}
	cur, err := os.ReadFile(path)
	if err != nil && !os.IsNotExist(err) {
		return err
	}
	if !bytes.Equal(cur, want) {
		return fmt.Errorf("%s changed while sunstack was editing it; run the command again", path)
	}
	return os.Rename(name, path)
}
