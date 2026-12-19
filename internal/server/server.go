package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"mixue/internal/config"
	"mixue/internal/protocol"
	"mixue/internal/sticker"
	"mixue/web"
)

const hookSrc = `
function __mixueInstall(b64) {
  var bytes = Uint8Array.from(atob(b64), function (c) { return c.charCodeAt(0); });
  window.__mixueSwap = { payload: bytes, hits: 0, lastUrl: null, payloadBytes: bytes.length };
  if (!window.__mixueSwapInstalled) {
    window.__mixueSwapInstalled = true;
    var origOpen = XMLHttpRequest.prototype.open;
    XMLHttpRequest.prototype.open = function (m, u) {
      this.__m = m; this.__u = String(u);
      return origOpen.apply(this, arguments);
    };
    var origSend = XMLHttpRequest.prototype.send;
    XMLHttpRequest.prototype.send = function (b) {
      var sw = window.__mixueSwap;
      if (this.__m === "PUT" && /cupsticker/i.test(this.__u || "") && sw && sw.payload) {
        sw.hits++; sw.lastUrl = this.__u;
        return origSend.call(this, sw.payload.buffer);
      }
      return origSend.call(this, b);
    };
    var of = window.fetch;
    window.fetch = function (input, init) {
      var url = typeof input === "string" ? input : ((input && input.url) || "");
      var method = String(((init && init.method) || (input && input.method) || "GET")).toUpperCase();
      var sw = window.__mixueSwap;
      if (method === "PUT" && /cupsticker/i.test(url) && sw && sw.payload) {
        sw.hits++; sw.lastUrl = url;
        var o = {};
        if (init) { for (var k in init) o[k] = init[k]; }
        o.body = sw.payload.buffer;
        return of.call(this, input, o);
      }
      return of.call(this, input, init);
    };
  }
  return { installed: true, bytes: window.__mixueSwap.payloadBytes };
}
`

type logEntry struct {
	T string `json:"t"`
	S string `json:"s"`
}

type currentInfo struct {
	Path        string   `json:"path"`
	Bytes       int      `json:"bytes"`
	SHA256      string   `json:"sha256"`
	Compliant   bool     `json:"compliant"`
	Notes       []string `json:"notes"`
	ParamsLabel string   `json:"params_label,omitempty"`
}

type loginState struct {
	Phone    string `json:"phone"`
	Busy     bool   `json:"busy"`
	CodeSent bool   `json:"code_sent"`
	SentAt   string `json:"sent_at"`
	LoggedIn bool   `json:"logged_in"`
	Error    string `json:"error"`
}

// Server hosts the local Mixue cup-sticker console on 127.0.0.1.
type Server struct {
	Paths  config.Paths
	Client *protocol.Client
	Host   string
	Port   int

	mu      sync.Mutex
	runMu   sync.Mutex
	busy    bool
	logs    []logEntry
	current *currentInfo
	login   loginState
}

// New creates a configured Server instance.
func New(paths config.Paths, client *protocol.Client, port int) *Server {
	s := &Server{
		Paths:  paths,
		Client: client,
		Host:   "127.0.0.1",
		Port:   port,
	}
	_ = paths.EnsureWorkDirs()
	s.refreshCurrent()
	return s
}

func (s *Server) addLog(line string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.logs = append(s.logs, logEntry{
		T: time.Now().Format("15:04:05"),
		S: line,
	})
	if len(s.logs) > 400 {
		s.logs = s.logs[len(s.logs)-400:]
	}
}

func (s *Server) getLogs() []logEntry {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]logEntry, len(s.logs))
	copy(out, s.logs)
	return out
}

func (s *Server) refreshCurrent() *currentInfo {
	raw, err := os.ReadFile(s.Paths.StrictImg)
	if err != nil {
		return nil
	}
	ok, notes := sticker.CheckFormat(raw)
	s.mu.Lock()
	defer s.mu.Unlock()
	label := ""
	if s.current != nil {
		label = s.current.ParamsLabel
	}
	s.current = &currentInfo{
		Path:        s.Paths.StrictImg,
		Bytes:       len(raw),
		SHA256:      protocol.SHA256Hex(raw),
		Compliant:   ok,
		Notes:       notes,
		ParamsLabel: label,
	}
	cp := *s.current
	return &cp
}

func (s *Server) writeInjectors(b64 string) {
	browser, runscript := injectorSources(b64)
	_ = os.MkdirAll(s.Paths.Work, 0o755)
	_ = os.WriteFile(s.Paths.InjBrowser, []byte(browser), 0o644)
	_ = os.WriteFile(s.Paths.InjRunScript, []byte(runscript), 0o644)
}

func injectorSources(b64 string) (string, string) {
	raw, _ := base64.StdEncoding.DecodeString(b64)
	browser := fmt.Sprintf(
		"// 蜜雪杯贴 · 浏览器改包注入器（独立版，直接粘进 DevTools Console 执行）\n"+
			"// 载荷 %d bytes；重复粘贴会替换载荷，补丁不会重复安装\n"+
			"(function () {\n%s\n  window.__mixueInstall = __mixueInstall;\n"+
			"  var r = window.__mixueInstall(%q);\n"+
			"  console.log('[mixue] 改包钩子已装载，载荷', r.bytes, 'bytes');\n"+
			"})();\n", len(raw), hookSrc, b64)
	runscript := fmt.Sprintf(
		"// run_script 版注入器\n"+
			"const r = await page.evaluate((b64) => {\n%s\n"+
			"  window.__mixueInstall = __mixueInstall;\n"+
			"  return window.__mixueInstall(b64);\n}, %q);\nreturn r;\n", hookSrc, b64)
	return browser, runscript
}

// ListenAndServe checks port availability and starts the HTTP server.
func (s *Server) ListenAndServe() error {
	addr := fmt.Sprintf("%s:%d", s.Host, s.Port)
	if conn, err := net.DialTimeout("tcp", addr, 500*time.Millisecond); err == nil {
		conn.Close()
		return fmt.Errorf("端口 %d 已被占用，请关闭已有实例或通过 --port / MIXUE_CONSOLE_PORT 指定其他端口", s.Port)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/", s.handleIndex)
	mux.HandleFunc("/mixue_editor.js", s.handleEditorJS)
	mux.HandleFunc("/h5", s.handleH5)
	mux.HandleFunc("/api/status", s.handleStatus)
	mux.HandleFunc("/api/log", s.handleLog)
	mux.HandleFunc("/api/preview", s.handlePreview)
	mux.HandleFunc("/api/injector", s.handleInjector)
	mux.HandleFunc("/api/render", s.handleRender)
	mux.HandleFunc("/api/convert", s.handleConvert)
	mux.HandleFunc("/api/run", s.handleRun)
	mux.HandleFunc("/api/login/send_code", s.handleSendCode)
	mux.HandleFunc("/api/login/verify", s.handleLoginVerify)
	mux.HandleFunc("/api/works", s.handleWorks)
	mux.HandleFunc("/api/works/delete", s.handleWorksDelete)

	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return err
	}
	fmt.Printf("蜜雪杯贴 DIY 控制台已启动: http://%s/\n", addr)
	return http.Serve(ln, mux)
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	b, _ := json.Marshal(v)
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_, _ = w.Write(b)
}

func (s *Server) handleIndex(w http.ResponseWriter, r *http.Request) {
	if r.URL.Path != "/" && r.URL.Path != "/index.html" {
		http.NotFound(w, r)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(web.IndexHTML)
}

func (s *Server) handleEditorJS(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(web.EditorJS)
}

func (s *Server) handleH5(w http.ResponseWriter, r *http.Request) {
	http.Redirect(w, r, s.Client.H5URL(), http.StatusFound)
}

func (s *Server) handleStatus(w http.ResponseWriter, r *http.Request) {
	cur := s.refreshCurrent()
	tok, cid := s.Client.Session.Creds()

	var works any
	if tok != "" {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		list, err := s.Client.ListWorks(ctx)
		cancel()
		if err == nil {
			works = len(list)
		} else {
			works = "ERR"
		}
	}

	s.mu.Lock()
	ls := s.login
	s.mu.Unlock()
	ls.Phone = protocol.MaskPhone(ls.Phone)
	if tok != "" {
		ls.LoggedIn = true
	}

	s.runMu.Lock()
	running := s.busy
	s.runMu.Unlock()

	writeJSON(w, http.StatusOK, map[string]any{
		"token_ready":    tok != "",
		"cid_ready":      cid != "",
		"works":          works,
		"current":        cur,
		"presets":        sticker.PresetNames(),
		"default_preset": "atkinson_hd",
		"running":        running,
		"port":           s.Port,
		"login":          ls,
	})
}

func (s *Server) handleLog(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"log": s.getLogs()})
}

func (s *Server) handlePreview(w http.ResponseWriter, r *http.Request) {
	raw, err := os.ReadFile(s.Paths.StrictImg)
	if err != nil {
		writeJSON(w, http.StatusNotFound, map[string]any{"success": false, "error": "还没有成品图"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"b64":     base64.StdEncoding.EncodeToString(raw),
		"bytes":   len(raw),
		"sha256":  protocol.SHA256Hex(raw),
	})
}

func (s *Server) handleInjector(w http.ResponseWriter, r *http.Request) {
	raw, _ := os.ReadFile(s.Paths.StrictImg)
	b64 := base64.StdEncoding.EncodeToString(raw)
	browser, runscript := injectorSources(b64)
	mode := r.URL.Query().Get("mode")
	if mode == "" {
		mode = "browser"
	}
	code := browser
	if mode == "run_script" {
		code = runscript
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"success":       true,
		"code":          code,
		"mode":          mode,
		"payload_bytes": len(raw),
		"bytes":         len(code),
	})
}

func (s *Server) handleRender(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"success": false, "error": "需要 POST"})
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "解析表单失败: " + err.Error()})
		return
	}
	f, _, err := r.FormFile("file")
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "缺少 file 字段"})
		return
	}
	defer f.Close()
	rawIn, err := io.ReadAll(f)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "读取图片失败"})
		return
	}
	img, _, err := sticker.DecodeImage(rawIn)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "图片解码失败: " + err.Error()})
		return
	}
	b := img.Bounds()
	if b.Dx() != sticker.Width || b.Dy() != sticker.Height {
		writeJSON(w, http.StatusBadRequest, map[string]any{
			"success": false,
			"error":   fmt.Sprintf("尺寸应为 %d×%d，实收 %d×%d", sticker.Width, sticker.Height, b.Dx(), b.Dy()),
		})
		return
	}

	pngBytes, err := sticker.ToStrictBytes(img, sticker.Options{
		Fit:       "stretch",
		Trim:      false,
		Mode:      "binary",
		Threshold: 128,
	})
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "error": "1-bit 编码失败: " + err.Error()})
		return
	}

	_ = os.MkdirAll(s.Paths.Work, 0o755)
	if err := os.WriteFile(s.Paths.StrictImg, pngBytes, 0o644); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "error": "保存成品失败: " + err.Error()})
		return
	}

	b64 := base64.StdEncoding.EncodeToString(pngBytes)
	s.writeInjectors(b64)
	ok, notes := sticker.CheckFormat(pngBytes)
	sha := protocol.SHA256Hex(pngBytes)

	s.mu.Lock()
	s.current = &currentInfo{
		Path:        s.Paths.StrictImg,
		Bytes:       len(pngBytes),
		SHA256:      sha,
		Compliant:   ok,
		Notes:       notes,
		ParamsLabel: "浏览器 WYSIWYG 渲染",
	}
	s.mu.Unlock()

	s.addLog(fmt.Sprintf("成品已生成: 严格 1-bit PNG %d bytes，格式校验 %s (sha256=%s…)", len(pngBytes), passStr(ok), sha[:12]))
	writeJSON(w, http.StatusOK, map[string]any{
		"success":   true,
		"bytes":     len(pngBytes),
		"sha256":    sha,
		"compliant": ok,
		"notes":     notes,
		"b64":       b64,
	})
}

func (s *Server) handleConvert(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"success": false, "error": "需要 POST"})
		return
	}
	q := r.URL.Query()
	presetName := q.Get("preset")
	opts := sticker.DefaultOptions()
	if presetName != "" {
		if p, ok := sticker.Presets[presetName]; ok {
			opts = p
		}
	}
	if v := q.Get("fit"); v != "" {
		opts.Fit = v
	}
	if v := q.Get("method"); v != "" {
		opts.Mode = v
	}
	if v := q.Get("level"); v != "" {
		opts.Level = v
	}
	if v, err := strconv.ParseFloat(q.Get("lo"), 64); err == nil {
		opts.Lo = v
	}
	if v, err := strconv.ParseFloat(q.Get("hi"), 64); err == nil {
		opts.Hi = v
	}
	if v, err := strconv.ParseFloat(q.Get("gamma"), 64); err == nil {
		opts.Gamma = v
	}
	if v, err := strconv.Atoi(q.Get("threshold")); err == nil {
		opts.Threshold = v
	}

	var rawIn []byte
	var err error
	ct := r.Header.Get("Content-Type")
	if strings.Contains(ct, "multipart/form-data") {
		if err = r.ParseMultipartForm(32 << 20); err == nil {
			f, _, ferr := r.FormFile("file")
			if ferr == nil {
				defer f.Close()
				rawIn, err = io.ReadAll(f)
			} else {
				err = ferr
			}
		}
	} else {
		rawIn, err = io.ReadAll(r.Body)
	}
	if err != nil || len(rawIn) == 0 {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "读取图片失败"})
		return
	}

	img, _, err := sticker.DecodeImage(rawIn)
	if err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "解码失败: " + err.Error()})
		return
	}
	pngBytes, err := sticker.ToStrictBytes(img, opts)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]any{"success": false, "error": "转换失败: " + err.Error()})
		return
	}
	_ = os.MkdirAll(s.Paths.Work, 0o755)
	_ = os.WriteFile(s.Paths.StrictImg, pngBytes, 0o644)
	b64 := base64.StdEncoding.EncodeToString(pngBytes)
	s.writeInjectors(b64)
	ok, notes := sticker.CheckFormat(pngBytes)
	sha := protocol.SHA256Hex(pngBytes)
	s.refreshCurrent()

	writeJSON(w, http.StatusOK, map[string]any{
		"success":   true,
		"bytes":     len(pngBytes),
		"sha256":    sha,
		"compliant": ok,
		"notes":     notes,
		"b64":       b64,
	})
}

func (s *Server) handleRun(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"success": false, "error": "需要 POST"})
		return
	}
	var req struct {
		Cleanup      bool   `json:"cleanup"`
		Save         *bool  `json:"save"`
		ExpectSHA256 string `json:"expect_sha256"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	save := true
	if req.Save != nil {
		save = *req.Save
	}

	s.runMu.Lock()
	if s.busy {
		s.runMu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"success": false, "error": "已有上传任务在运行"})
		return
	}
	s.busy = true
	s.runMu.Unlock()

	release := func() {
		s.runMu.Lock()
		s.busy = false
		s.runMu.Unlock()
	}

	tok, _ := s.Client.Session.Creds()
	if tok == "" {
		release()
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "请先登录蜜雪账号（或设置 MIXUE_TOKEN）"})
		return
	}

	rawImg, err := os.ReadFile(s.Paths.StrictImg)
	if err != nil {
		release()
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "没有可上传的成品图"})
		return
	}
	actual := protocol.SHA256Hex(rawImg)
	expect := strings.ToLower(strings.TrimSpace(req.ExpectSHA256))
	if expect != "" && actual != expect {
		release()
		writeJSON(w, http.StatusConflict, map[string]any{
			"success": false,
			"stale":   true,
			"error":   fmt.Sprintf("当前成品与预览不一致 (%s ≠ %s)，正在重新出图", actual[:12], expect[:12]),
		})
		return
	}

	// Pin snapshot atomically
	_ = os.MkdirAll(s.Paths.Snapshots, 0o755)
	snap := filepath.Join(s.Paths.Snapshots, fmt.Sprintf("upload_%s.png", actual[:16]))
	tmp := snap + ".tmp"
	if err := os.WriteFile(tmp, rawImg, 0o644); err == nil {
		_ = os.Rename(tmp, snap)
	}
	s.addLog(fmt.Sprintf("上传快照已锁定: %s (sha256=%s…)", filepath.Base(snap), actual[:12]))
	s.addLog(fmt.Sprintf("=== 开始上传并执行 5 层校验 (save=%v cleanup=%v) ===", save, req.Cleanup))

	go func(data []byte, saveWork, cleanup bool) {
		defer release()
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		res := s.Client.UploadAndVerify(ctx, data, protocol.UploadOptions{
			Save:         saveWork,
			Cleanup:      cleanup,
			SaveEvidence: true,
		}, s.addLog)
		if res.Success {
			s.addLog("=== 上传结束：成功 ===")
		} else {
			s.addLog("=== 上传结束：失败 (" + strings.Join(res.Failed, ", ") + ") ===")
		}
	}(rawImg, save, req.Cleanup)

	writeJSON(w, http.StatusOK, map[string]any{"success": true, "msg": "已启动上传任务"})
}

var phoneRe = regexp.MustCompile(`^\d{11}$`)

func (s *Server) handleSendCode(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"success": false, "error": "需要 POST"})
		return
	}
	var req struct {
		Phone string `json:"phone"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	phone := strings.TrimSpace(req.Phone)
	if !phoneRe.MatchString(phone) {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "请填写 11 位手机号"})
		return
	}

	s.mu.Lock()
	if s.login.Busy {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"success": false, "error": "上一轮发码仍在进行中"})
		return
	}
	s.login = loginState{Phone: phone, Busy: true}
	s.mu.Unlock()

	s.addLog("=== 登录：开始发码（浏览器将弹出，请本人拖动滑块）===")

	go func(ph string) {
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		res, err := s.Client.SendSMSWithBrowserCaptcha(ctx, ph, 5*time.Minute, s.addLog)
		var logMsg string
		s.mu.Lock()
		s.login.Busy = false
		if err != nil {
			s.login.Error = err.Error()
			logMsg = "发码失败: " + err.Error()
		} else if res.Verdict == "sent" {
			s.login.CodeSent = true
			s.login.SentAt = time.Now().Format("15:04:05")
			s.login.Error = ""
			logMsg = "=== 发码成功，短信已发出 ==="
		} else {
			s.login.Error = fmt.Sprintf("服务端判定 %s (HTTP %d)", res.Verdict, res.HTTPStatus)
			logMsg = "=== 发码未成功: " + s.login.Error + " ==="
		}
		s.mu.Unlock()
		s.addLog(logMsg)
	}(phone)

	writeJSON(w, http.StatusOK, map[string]any{
		"success": true,
		"msg":     "浏览器窗口已弹出，请本人拖动滑块",
	})
}

func (s *Server) handleLoginVerify(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"success": false, "error": "需要 POST"})
		return
	}
	var req struct {
		Phone string `json:"phone"`
		Code  string `json:"code"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)

	s.mu.Lock()
	fallbackPhone := s.login.Phone
	s.mu.Unlock()

	phone := strings.TrimSpace(req.Phone)
	if phone == "" {
		phone = fallbackPhone
	}
	code := strings.TrimSpace(req.Code)
	if phone == "" || code == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "手机号或验证码为空"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()
	res, err := s.Client.LoginWithSMS(ctx, phone, code, "", "")
	if err != nil {
		s.mu.Lock()
		s.login.Error = err.Error()
		s.mu.Unlock()
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": err.Error()})
		return
	}

	s.Client.Session.Set(res.Token, res.CID)
	s.mu.Lock()
	s.login.Phone = phone
	s.login.LoggedIn = true
	s.login.Error = ""
	s.mu.Unlock()

	s.addLog(fmt.Sprintf("登录成功：Access-Token %d 字符（仅内存保存），cid %d 字符", len(res.Token), len(res.CID)))
	writeJSON(w, http.StatusOK, map[string]any{
		"success":   true,
		"token_len": len(res.Token),
		"cid_len":   len(res.CID),
	})
}

func (s *Server) handleWorks(w http.ResponseWriter, r *http.Request) {
	tok, _ := s.Client.Session.Creds()
	if tok == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"success": false, "error": "未登录"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	list, err := s.Client.ListWorks(ctx)
	if err != nil {
		writeJSON(w, http.StatusBadGateway, map[string]any{"success": false, "error": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"success": true, "works": list})
}

func (s *Server) handleWorksDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"success": false, "error": "需要 POST"})
		return
	}
	var req struct {
		ID string `json:"id"`
	}
	_ = json.NewDecoder(r.Body).Decode(&req)
	id := strings.TrimSpace(req.ID)
	if id == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"success": false, "error": "缺少作品 ID"})
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
	defer cancel()
	ok, _, err := s.Client.DeleteWork(ctx, id)
	if err != nil || !ok {
		msg := "删除失败"
		if err != nil {
			msg = err.Error()
		}
		writeJSON(w, http.StatusBadGateway, map[string]any{"success": false, "error": msg})
		return
	}
	s.addLog("已删除作品 id=" + id)
	writeJSON(w, http.StatusOK, map[string]any{"success": true})
}

func passStr(ok bool) string {
	if ok {
		return "PASS"
	}
	return "FAIL"
}
