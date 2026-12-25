package protocol

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"mixue/internal/config"
	"mixue/internal/sticker"
)

const (
	BrowserUA  = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/159.0.0.0 Safari/537.36"
	H5BaseURL  = "https://mxsa-h5.mxbc.net/#/cup-sticker"
	FileName   = "cup-sticker-preview.png"
	UploadScen = 2
)

// Client talks to mxsa.mxbc.net with persistent cookie jar and WAF retry.
type Client struct {
	HTTP    *http.Client
	Session *Session
	Paths   config.Paths
}

// NewClient creates a Mixue API client.
func NewClient(paths config.Paths, sess *Session) *Client {
	jar, _ := cookiejar.New(nil)
	return &Client{
		HTTP: &http.Client{
			Jar:     jar,
			Timeout: 30 * time.Second,
		},
		Session: sess,
		Paths:   paths,
	}
}

// Work represents an item from /v1/cupsticker/work/list.
type Work struct {
	ID       string `json:"id"`
	ImageURL string `json:"imageUrl"`
}

// DeriveCID extracts x-ssos-cid from a JWT token's sub claim when cid is not explicitly set.
func DeriveCID(token string) string {
	parts := strings.Split(token, ".")
	if len(parts) < 2 {
		return ""
	}
	raw, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return ""
	}
	var payload map[string]any
	if err := json.Unmarshal(raw, &payload); err != nil {
		return ""
	}
	sub := strings.TrimSpace(fmt.Sprint(payload["sub"]))
	for _, pref := range []string{"wxmini_", "phone_", "wx_"} {
		if strings.HasPrefix(sub, pref) {
			return strings.TrimPrefix(sub, pref)
		}
	}
	for _, r := range sub {
		if r < '0' || r > '9' {
			return ""
		}
	}
	return sub
}

func (c *Client) apiHeaders(withJSONContentType bool) http.Header {
	tok, cid := c.Session.Creds()
	if cid == "" && tok != "" {
		cid = DeriveCID(tok)
	}
	h := http.Header{}
	h.Set("Accept", "application/json, text/plain, */*")
	h.Set("Accept-Language", "zh-CN")
	h.Set("Origin", H5Origin)
	h.Set("Referer", H5Origin+"/")
	h.Set("Sec-Fetch-Site", "same-site")
	h.Set("Sec-Fetch-Mode", "cors")
	h.Set("Sec-Fetch-Dest", "empty")
	h.Set("User-Agent", BrowserUA)
	if withJSONContentType {
		h.Set("Content-Type", "application/json;charset=UTF-8")
	}
	if cid != "" {
		h.Set("x-ssos-cid", cid)
	}
	if tok != "" {
		h.Set("Access-Token", tok)
	}
	return h
}

// H5URL builds the official H5 cup-sticker URL with current credentials.
func (c *Client) H5URL() string {
	tok, cid := c.Session.Creds()
	q := url.Values{}
	q.Set("accessToken", tok)
	q.Set("platform", "weixin")
	q.Set("cid", cid)
	q.Set("needToken", "2")
	q.Set("source", "checkout")
	q.Set("category", "custom")
	q.Set("orderType", "1")
	return H5BaseURL + "?" + q.Encode()
}

// GetJSON performs a signed GET request to BaseAPI + path.
func (c *Client) GetJSON(ctx context.Context, path string, extra map[string]any) (int, map[string]any, []byte, error) {
	params := BuildParams(extra)
	keys := make([]string, 0, len(params))
	for k := range params {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	parts := make([]string, 0, len(keys))
	for _, k := range keys {
		parts = append(parts, fmt.Sprintf("%s=%s", k, serializeValue(params[k])))
	}
	fullURL := BaseAPI + path + "?" + strings.Join(parts, "&")
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, fullURL, nil)
	if err != nil {
		return 0, nil, nil, err
	}
	req.Header = c.apiHeaders(false)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, nil, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	_ = json.Unmarshal(raw, &out)
	return resp.StatusCode, out, raw, nil
}

// PostSigned performs a signed POST request to BaseAPI + path with WAF backoff retry.
func (c *Client) PostSigned(ctx context.Context, path string, body map[string]any, extraHeaders map[string]string, retries int) (int, map[string]any, []byte, http.Header, error) {
	signed := BuildParams(body)
	return c.PostRaw(ctx, path, signed, extraHeaders, retries)
}

// PostRaw performs a POST request with exact body (without adding s/stamp/sign) and WAF retry.
func (c *Client) PostRaw(ctx context.Context, path string, body any, extraHeaders map[string]string, retries int) (int, map[string]any, []byte, http.Header, error) {
	if retries <= 0 {
		retries = 1
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, nil, nil, nil, err
	}
	var lastStatus int
	var lastRaw []byte
	var lastHdr http.Header
	var lastErr error

	for attempt := 0; attempt < retries; attempt++ {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, BaseAPI+path, bytes.NewReader(payload))
		if err != nil {
			return 0, nil, nil, nil, err
		}
		req.Header = c.apiHeaders(true)
		for k, v := range extraHeaders {
			req.Header.Set(k, v)
		}
		resp, err := c.HTTP.Do(req)
		if err != nil {
			lastErr = err
			lastStatus = 0
			lastRaw = nil
			lastHdr = nil
		} else {
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			lastStatus = resp.StatusCode
			lastRaw = raw
			lastHdr = resp.Header
			lastErr = nil
		}

		txt := string(lastRaw)
		waf := lastStatus == 405 || strings.Contains(txt, "invalid token") || strings.Contains(strings.ToLower(txt), "<!doctype")
		if !waf {
			break
		}
		if attempt < retries-1 {
			wait := time.Duration(3*(attempt+1)) * time.Second
			select {
			case <-ctx.Done():
				return lastStatus, nil, lastRaw, lastHdr, ctx.Err()
			case <-time.After(wait):
			}
		}
	}

	var out map[string]any
	if len(lastRaw) > 0 {
		_ = json.Unmarshal(lastRaw, &out)
	}
	return lastStatus, out, lastRaw, lastHdr, lastErr
}

// GetBytes downloads raw bytes from a URL.
func (c *Client) GetBytes(ctx context.Context, rawURL string) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return 0, nil, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, b, err
}

// PutBytes PUTs raw bytes to a presigned OSS URL with empty Content-Type (matching H5).
func (c *Client) PutBytes(ctx context.Context, rawURL string, data []byte) (int, []byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPut, rawURL, bytes.NewReader(data))
	if err != nil {
		return 0, nil, err
	}
	req.Header.Set("Content-Type", "")
	req.Header.Set("Origin", H5Origin)
	req.Header.Set("Referer", H5Origin+"/")
	req.Header.Set("User-Agent", BrowserUA)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(resp.Body)
	return resp.StatusCode, b, err
}

// TopCode extracts top-level integer code from API response.
func TopCode(d map[string]any) (int, bool) {
	if d == nil {
		return 0, false
	}
	v, ok := d["code"]
	if !ok || v == nil {
		return 0, false
	}
	switch n := v.(type) {
	case float64:
		return int(n), true
	case int:
		return n, true
	case json.Number:
		i, err := n.Int64()
		return int(i), err == nil
	}
	return 0, false
}

// ListWorks fetches the user's cup sticker works.
func (c *Client) ListWorks(ctx context.Context) ([]Work, error) {
	st, d, raw, err := c.GetJSON(ctx, "/v1/cupsticker/work/list", nil)
	if err != nil {
		return nil, err
	}
	code, ok := TopCode(d)
	if st != 200 || !ok || code != 0 {
		msg := ""
		if d != nil {
			msg = fmt.Sprint(d["msg"])
		}
		if msg == "" {
			msg = truncate(string(raw), 160)
		}
		return nil, fmt.Errorf("HTTP %d code=%v %s", st, d["code"], msg)
	}
	items, _ := d["data"].([]any)
	works := make([]Work, 0, len(items))
	for _, it := range items {
		m, ok := it.(map[string]any)
		if !ok {
			continue
		}
		works = append(works, Work{
			ID:       fmt.Sprint(m["id"]),
			ImageURL: fmt.Sprint(m["imageUrl"]),
		})
	}
	return works, nil
}

// DeleteWork deletes a single work by ID.
func (c *Client) DeleteWork(ctx context.Context, id string) (bool, map[string]any, error) {
	st, d, _, _, err := c.PostSigned(ctx, "/v1/cupsticker/work/delete", map[string]any{"id": id}, nil, 2)
	if err != nil {
		return false, d, err
	}
	code, ok := TopCode(d)
	good := st == 200 && ok && code == 0 && d["data"] != false
	return good, d, nil
}

// UploadOptions configures the layered upload & verification pipeline.
type UploadOptions struct {
	Save               bool
	Cleanup            bool
	DryRun             bool
	AllowNonCompliant  bool
	SaveEvidence       bool
}

// UploadResult summarizes all verification layers.
type UploadResult struct {
	Success  bool
	WorkID   string
	ImageURL string
	SHA256   string
	Failed   []string
}

// UploadAndVerify executes the full 5-layer cup sticker upload and verification pipeline.
func (c *Client) UploadAndVerify(ctx context.Context, pngData []byte, opts UploadOptions, logf func(string)) UploadResult {
	if logf == nil {
		logf = func(string) {}
	}
	// Refresh eXIf timestamp right before upload so work/save pre-check always sees a fresh timestamp.
	if len(pngData) >= 8 && bytes.Equal(pngData[:8], []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'}) {
		pngData = sticker.RefreshExif(pngData)
		logf("[0] 已刷新 PNG eXIf 时间戳为当前时刻")
	}
	res := UploadResult{SHA256: SHA256Hex(pngData)}

	tok, _ := c.Session.Creds()
	if tok == "" {
		logf("缺少 Access-Token，请先登录或设置 MIXUE_TOKEN")
		res.Failed = []string{"AUTH"}
		return res
	}

	logf(fmt.Sprintf("待上传内容: %d bytes  sha256=%s", len(pngData), res.SHA256))

	// [0] Format check
	okFmt, notes := sticker.CheckFormat(pngData)
	logf("[0] 小程序格式预检")
	for _, n := range notes {
		logf("    " + n)
	}
	if !okFmt && !opts.AllowNonCompliant {
		logf("    → 不符合小程序格式，拒绝上传")
		res.Failed = []string{"FORMAT"}
		return res
	}

	// [0.5] Activity switch pre-check (permitWork)
	if opts.Save && !opts.DryRun {
		if _, cfg, _, err := c.GetJSON(ctx, "/v1/cupsticker/config", nil); err == nil && cfg != nil {
			if dataMap, ok := cfg["data"].(map[string]any); ok {
				if pw, exists := dataMap["permitWork"]; exists && pw != nil {
					pwStr := fmt.Sprint(pw)
					logf(fmt.Sprintf("[0.5] 活动配置: permitWork=%s status=%v %v", pwStr, dataMap["status"], dataMap["marketingName"]))
					if pwStr != "1" {
						logf("    → 服务端当前暂不支持创作作品 (permitWork=" + pwStr + ")，已停止上传")
						res.Failed = []string{"PERMIT_WORK"}
						return res
					}
				}
			}
		}
	}

	// [1] Get presigned URL
	st, d, _, err := c.GetJSON(ctx, "/v1/file/getSignedUrl", map[string]any{
		"fileName": FileName,
		"scene":    UploadScen,
	})
	logf(fmt.Sprintf("[1] getSignedUrl HTTP %d", st))
	signedURL, _ := d["data"].(string)
	if err != nil || st != 200 || signedURL == "" {
		logf(fmt.Sprintf("    失败: %v %v", err, d))
		res.Failed = []string{"SIGNED_URL"}
		return res
	}
	imageURL := strings.SplitN(signedURL, "?", 2)[0]
	res.ImageURL = imageURL
	logf("    上传地址: " + imageURL)
	if u, err := url.Parse(signedURL); err == nil {
		if exp := u.Query().Get("Expires"); exp != "" {
			logf("    预签名有效期: Expires=" + exp)
		}
	}

	if opts.DryRun {
		logf("[dryrun] 不上传、不保存")
		res.Success = true
		return res
	}

	// [2] PUT bytes (L1a)
	st, putResp, err := c.PutBytes(ctx, signedURL, pngData)
	okPut := err == nil && (st == 200 || st == 201 || st == 204)
	logf(fmt.Sprintf("[2] PUT HTTP %d %s", st, truncate(string(putResp), 120)))
	logf("    L1a OSS 接受上传: " + passFail(okPut))

	// [3] GET back object and compare SHA-256 (L1b)
	st, back, err := c.GetBytes(ctx, imageURL)
	okL1b := false
	if err == nil && st == 200 {
		backSha := SHA256Hex(back)
		okL1b = backSha == res.SHA256
		logf(fmt.Sprintf("[3] 回读对象 HTTP %d sha256=%s", st, backSha))
		logf("    L1b OSS 存下的就是我们的字节: " + passFail(okL1b))
	} else {
		logf(fmt.Sprintf("[3] L1b SKIP: 回读失败 (HTTP %d, %v)", st, err))
	}

	if !opts.Save {
		logf("[PUT_ONLY] 不做 work/save，不产生作品记录")
		if okPut && okL1b {
			res.Success = true
			logf("[结果] 全部已测层通过")
		} else {
			if !okPut {
				res.Failed = append(res.Failed, "L1a")
			}
			if !okL1b {
				res.Failed = append(res.Failed, "L1b")
			}
			logf("[结果] 存在未通过层: " + strings.Join(res.Failed, ", "))
		}
		return res
	}

	// [4] work/save (L2) - official compact key order: imageUrl, sign, s, stamp
	saveParams := BuildParams(map[string]any{"imageUrl": imageURL})
	saveBody := struct {
		ImageURL string `json:"imageUrl"`
		Sign     string `json:"sign"`
		S        int    `json:"s"`
		Stamp    int64  `json:"stamp"`
	}{
		ImageURL: imageURL,
		Sign:     fmt.Sprint(saveParams["sign"]),
		S:        SignS,
		Stamp:    saveParams["stamp"].(int64),
	}
	st, d, _, _, err = c.PostRaw(ctx, "/v1/cupsticker/work/save", saveBody, nil, 2)
	code, okCode := TopCode(d)
	okSave := err == nil && st == 200 && okCode && code == 0
	var workID string
	if d != nil && d["data"] != nil {
		workID = fmt.Sprint(d["data"])
	}
	res.WorkID = workID
	if !okSave && d != nil && d["msg"] != nil {
		logf(fmt.Sprintf("[4] work/save HTTP %d -> code=%v msg=%v data=%s", st, d["code"], d["msg"], workID))
	} else {
		logf(fmt.Sprintf("[4] work/save HTTP %d -> code=%v data=%s", st, d["code"], workID))
	}
	logf("    L2 服务端收下 imageUrl: " + passFail(okSave))

	// [5] work/list reconciliation (L3)
	works, listErr := c.ListWorks(ctx)
	var hit *Work
	for i := range works {
		if strings.SplitN(works[i].ImageURL, "?", 2)[0] == imageURL {
			hit = &works[i]
			break
		}
	}
	okL3 := listErr == nil && hit != nil
	logf(fmt.Sprintf("[5] work/list 作品数: %d", len(works)))
	if hit != nil {
		if res.WorkID == "" {
			res.WorkID = hit.ID
		}
		logf("    L3 列表里有我们这条: PASS id=" + hit.ID)
	} else {
		logf(fmt.Sprintf("    L3 列表里有我们这条: FAIL (%v)", listErr))
	}

	// [6] Download work image & compare SHA-256 (L4)
	okL4 := false
	if hit != nil && hit.ImageURL != "" {
		st, rawWork, err := c.GetBytes(ctx, hit.ImageURL)
		if err == nil && st == 200 {
			h := SHA256Hex(rawWork)
			okL4 = h == res.SHA256
			logf(fmt.Sprintf("[6] 下载作品图 HTTP %d sha256=%s", st, h))
			logf("    L4 作品图就是我们那张: " + passFail(okL4))
			if opts.SaveEvidence {
				_ = os.MkdirAll(c.Paths.Work, 0o755)
				fn := filepath.Join(c.Paths.Work, fmt.Sprintf("mixue_work_%s.png", hit.ID))
				if err := os.WriteFile(fn, rawWork, 0o644); err == nil {
					logf("    存证图: " + fn)
				}
			}
		} else {
			logf(fmt.Sprintf("[6] L4 SKIP: 作品图下载失败 (HTTP %d, %v)", st, err))
		}
	} else {
		logf("[6] 没有可下载的作品图，L4 SKIP")
	}

	// [7] Optional cleanup
	okCleanup := true
	if opts.Cleanup {
		wid := res.WorkID
		if wid == "" {
			logf("[7] 没拿到作品 id，删除未执行 FAIL")
			okCleanup = false
		} else {
			good, delResp, delErr := c.DeleteWork(ctx, wid)
			logf(fmt.Sprintf("[7] work/delete id=%s -> %v %v %s", wid, delResp, delErr, passFail(good)))
			okCleanup = good
			after, err := c.ListWorks(ctx)
			still := false
			if err == nil {
				for _, w := range after {
					if w.ID == wid {
						still = true
						break
					}
				}
				logf(fmt.Sprintf("    清理后作品数: %d | 目标 id 仍在列表: %v", len(after), still))
				okCleanup = okCleanup && !still
			} else {
				logf(fmt.Sprintf("    清理后列表复核失败: %v FAIL", err))
				okCleanup = false
			}
		}
		logf("    CLEANUP: " + passFail(okCleanup))
	}

	checks := []struct {
		name string
		ok   bool
	}{
		{"L1a", okPut},
		{"L1b", okL1b},
		{"L2", okSave},
		{"L3", okL3},
		{"L4", okL4},
	}
	if opts.Cleanup {
		checks = append(checks, struct {
			name string
			ok   bool
		}{"CLEANUP", okCleanup})
	}
	for _, ch := range checks {
		if !ch.ok {
			res.Failed = append(res.Failed, ch.name)
		}
	}
	if len(res.Failed) == 0 {
		res.Success = true
		logf("[结果] 全部已测层通过")
	} else {
		logf("[结果] 未全部通过 (" + strings.Join(res.Failed, ", ") + ")")
	}
	return res
}

// SHA256Hex returns lowercase hex SHA-256 of data.
func SHA256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func passFail(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}

func truncate(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
