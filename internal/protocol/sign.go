package protocol

import (
	"crypto/md5"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"mixue/internal/config"
)

const (
	Salt    = "c274bac6493544b89d9c4f9d8d542b84"
	AppBase = "https://mxsa.mxbc.net"
	BaseAPI = "https://mxsa.mxbc.net/api"
	SignS   = 2
)

// Sign computes md5(sortedQueryString + Salt), matching H5 frontend Zh().
// Keys are sorted lexicographically; falsy values are skipped except numeric 0;
// values are NOT URL-encoded; objects/slices use compact JSON.
func Sign(params map[string]any) (sig string, qs string) {
	keys := make([]string, 0, len(params))
	for k := range params {
		if k == "sign" {
			continue
		}
		if keepValue(params[k]) {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, k+"="+serializeValue(params[k]))
	}
	qs = strings.Join(parts, "&")
	sum := md5.Sum([]byte(qs + Salt))
	return hex.EncodeToString(sum[:]), qs
}

// BuildParams adds s=2, stamp=<ms>, and sign to a copy of extra.
func BuildParams(extra map[string]any) map[string]any {
	p := make(map[string]any, len(extra)+3)
	for k, v := range extra {
		p[k] = v
	}
	p["s"] = SignS
	p["stamp"] = time.Now().UnixMilli()
	sig, _ := Sign(p)
	p["sign"] = sig
	return p
}

func keepValue(v any) bool {
	if v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return x != ""
	case int, int8, int16, int32, int64, uint, uint8, uint16, uint32, uint64, float32, float64:
		// JS: if (r[p] || r[p] === 0) -> numeric 0 is kept!
		return true
	}
	rv := reflect.ValueOf(v)
	switch rv.Kind() {
	case reflect.Slice, reflect.Map, reflect.Array:
		return rv.Len() > 0
	}
	return true
}

func serializeValue(v any) string {
	switch x := v.(type) {
	case bool:
		if x {
			return "true"
		}
		return "false"
	case string:
		return x
	case int:
		return strconv.Itoa(x)
	case int64:
		return strconv.FormatInt(x, 10)
	case uint64:
		return strconv.FormatUint(x, 10)
	case float64:
		return strconv.FormatFloat(x, 'f', -1, 64)
	case float32:
		return strconv.FormatFloat(float64(x), 'f', -1, 32)
	default:
		rv := reflect.ValueOf(v)
		if rv.Kind() == reflect.Map || rv.Kind() == reflect.Slice || rv.Kind() == reflect.Struct {
			b, err := json.Marshal(v)
			if err == nil {
				return string(b)
			}
		}
		return fmt.Sprint(v)
	}
}

// Session holds in-memory credentials (Access-Token and optional x-ssos-cid).
// Never persisted unless explicitly requested by CLI --save (one-time file).
type Session struct {
	mu        sync.RWMutex
	token     string
	cid       string
	credsFile string
}

// NewSession creates a session store backed by memory, env vars, and one-time creds file.
func NewSession(paths config.Paths) *Session {
	return &Session{credsFile: paths.CredsFile}
}

// Set stores token and cid in process memory.
func (s *Session) Set(token, cid string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = strings.TrimSpace(token)
	s.cid = strings.TrimSpace(cid)
}

// Clear wipes in-memory credentials.
func (s *Session) Clear() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.token = ""
	s.cid = ""
}

// Creds returns current (token, cid) with priority:
// 1. In-memory session
// 2. MIXUE_TOKEN / MIXUE_CID environment variables
// 3. One-time work/secrets/mixue_creds.json (deleted immediately after read)
func (s *Session) Creds() (token, cid string) {
	s.mu.RLock()
	tok, c := s.token, s.cid
	s.mu.RUnlock()
	if tok != "" {
		return tok, c
	}
	if envTok := strings.TrimSpace(os.Getenv("MIXUE_TOKEN")); envTok != "" {
		return envTok, strings.TrimSpace(os.Getenv("MIXUE_CID"))
	}
	if s.loadOneTimeCreds() {
		s.mu.RLock()
		tok, c = s.token, s.cid
		s.mu.RUnlock()
		return tok, c
	}
	return "", ""
}

// ConsumeOneTimeCreds loads work/secrets/mixue_creds.json into memory and deletes it.
func (s *Session) ConsumeOneTimeCreds() bool {
	return s.loadOneTimeCreds()
}

func (s *Session) loadOneTimeCreds() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.token != "" || s.credsFile == "" {
		return s.token != ""
	}
	raw, err := os.ReadFile(s.credsFile)
	if err != nil {
		return false
	}
	_ = os.Remove(s.credsFile) // one-time: delete immediately after reading
	var d struct {
		Token string `json:"token"`
		CID   string `json:"cid"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return false
	}
	s.token = strings.TrimSpace(d.Token)
	s.cid = strings.TrimSpace(d.CID)
	return s.token != ""
}

// SaveOneTimeCreds writes credentials to work/secrets/mixue_creds.json for CLI handoff.
func (s *Session) SaveOneTimeCreds(token, cid string) error {
	if s.credsFile == "" {
		return fmt.Errorf("creds file path is empty")
	}
	if err := os.MkdirAll(filepath.Dir(s.credsFile), 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(map[string]string{
		"token": token,
		"cid":   cid,
	})
	if err != nil {
		return err
	}
	return os.WriteFile(s.credsFile, b, 0o600)
}

// MaskPhone masks all but the last 4 digits of a phone number.
func MaskPhone(p string) string {
	p = strings.TrimSpace(p)
	if len(p) <= 4 {
		return p
	}
	return strings.Repeat("*", len(p)-4) + p[len(p)-4:]
}

// MaskSecret never reveals any characters of a secret, only its length.
func MaskSecret(v string) string {
	if v == "" {
		return "(空)"
	}
	return fmt.Sprintf("<凭证 %d 字符，已隐藏>", len(v))
}
