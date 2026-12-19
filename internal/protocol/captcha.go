package protocol

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/chromedp/cdproto/browser"
	"github.com/chromedp/cdproto/cdp"
	"github.com/chromedp/cdproto/emulation"
	"github.com/chromedp/cdproto/page"
	"github.com/chromedp/chromedp"
	"github.com/chromedp/chromedp/remote"

	"mixue/internal/config"
)

const (
	H5Origin     = "https://mxsa-h5.mxbc.net/"
	SceneDefault = "1ok2es7s"
)

// CaptchaInitScript hooks window.initAliyunCaptcha to capture the ticket and blocks history.back().
const CaptchaInitScript = `
(function(){
  var real = null;
  try {
    Object.defineProperty(window, 'initAliyunCaptcha', {
      configurable: true,
      get: function(){ return real; },
      set: function(fn){
        real = function(cfg){
          try {
            if (cfg && typeof cfg.captchaVerifyCallback === 'function') {
              var cb = cfg.captchaVerifyCallback;
              cfg.captchaVerifyCallback = function(res){
                try { window.__captchaToken = res; } catch(e){}
                return cb.apply(this, arguments);
              };
            }
          } catch(e){}
          return fn.apply(this, arguments);
        };
      }
    });
  } catch(e){}
  try { history.back = function(){}; } catch(e){}
  try { history.go = function(){}; } catch(e){}
})();
`

// BuildSpoofJS generates the mobile fingerprint spoof script (matching tools/mixue_spoof.py).
// Note: WebGL UNMASKED constants are 0x9245 / 0x9246 and patched on prototypes only
// without creating any new WebGL contexts.
func BuildSpoofJS(prof config.DeviceProfile, ua string) string {
	langsJSON, _ := json.Marshal(prof.Languages)
	firstLang := "zh-CN"
	if len(prof.Languages) > 0 {
		firstLang = prof.Languages[0]
	}
	uaJSON, _ := json.Marshal(ua)
	platJSON, _ := json.Marshal(prof.Platform)
	vendJSON, _ := json.Marshal(prof.Vendor)
	glVendJSON, _ := json.Marshal(prof.WebGL.Vendor)
	glRendJSON, _ := json.Marshal(prof.WebGL.Renderer)
	glUnvJSON, _ := json.Marshal(prof.WebGL.UnmaskedVendor)
	glUnrJSON, _ := json.Marshal(prof.WebGL.UnmaskedRenderer)

	return fmt.Sprintf(`
(function(){
  var UA = %s;
  var W = %d, H = %d, DPR = %v;
  function def(obj, name, value){
    try {
      Object.defineProperty(obj, name, {get: function(){ return value; }, configurable: true});
    } catch(e){ try { obj[name] = value; } catch(e2){} }
  }
  function fakeUAData(mobile){
    var brands = [{brand:'Chromium', version:'150'},
                  {brand:'Google Chrome', version:'150'},
                  {brand:'Not?A_Brand', version:'24'}];
    return {
      brands: brands, mobile: mobile, platform: 'Android',
      getHighEntropyValues: function(){
        return Promise.resolve({
          architecture: 'arm', bitness: '64', model: 'LGE-AN00',
          platform: 'Android', platformVersion: '15.0.0',
          uaFullVersion: '150.0.7871.181', fullVersionList: brands,
          wow64: false, mobile: mobile, formFactors: ['Mobile']
        });
      },
      toJSON: function(){ return {brands: brands, mobile: mobile, platform:'Android'}; }
    };
  }
  def(navigator, 'userAgent', UA);
  def(navigator, 'appVersion', UA.replace(/^Mozilla\/5\.0 /, ''));
  def(navigator, 'platform', %s);
  def(navigator, 'vendor', %s);
  def(navigator, 'maxTouchPoints', %d);
  def(navigator, 'hardwareConcurrency', %d);
  def(navigator, 'deviceMemory', %d);
  try { Object.defineProperty(navigator, 'languages', {get: function(){ return %s; }, configurable: true}); } catch(e){}
  try { Object.defineProperty(navigator, 'language', {get: function(){ return %q; }, configurable: true}); } catch(e){}
  try { Object.defineProperty(navigator, 'userAgentData', {get: function(){ return fakeUAData(true); }, configurable: true}); } catch(e){}
  def(screen, 'width', W); def(screen, 'height', H);
  def(screen, 'availWidth', W); def(screen, 'availHeight', H);
  def(screen, 'colorDepth', %d); def(screen, 'pixelDepth', %d);
  def(window, 'devicePixelRatio', DPR);
  def(window, 'innerWidth', W); def(window, 'innerHeight', H);
  def(window, 'outerWidth', W); def(window, 'outerHeight', H);
  try { Object.defineProperty(screen, 'orientation', {get: function(){ return {type:'portrait-primary', angle:0}; }, configurable: true}); } catch(e){}
  var GL_VENDOR = %s, GL_RENDERER = %s, GL_UNV = %s, GL_UNR = %s;
  (function(){
    if (window.__glPatched) return;
    window.__glPatched = true;
    function patch(proto){
      if(!proto || proto.__glPatched) return;
      proto.__glPatched = true;
      var getP = proto.getParameter;
      proto.getParameter = function(p){
        try {
          if (p === 0x1F00) return GL_VENDOR;
          if (p === 0x1F01) return GL_RENDERER;
          if (p === 0x9245) return GL_UNV;
          if (p === 0x9246) return GL_UNR;
        } catch(e){}
        return getP.apply(this, arguments);
      };
    }
    patch(window.WebGLRenderingContext && window.WebGLRenderingContext.prototype);
    patch(window.WebGL2RenderingContext && window.WebGL2RenderingContext.prototype);
  })();
  try { Object.defineProperty(navigator, 'webdriver', {get: function(){ return false; }, configurable: true}); } catch(e){}
  try { delete window.chrome; } catch(e){}
  try { Object.defineProperty(window, 'chrome', {get: function(){ return undefined; }, configurable: true}); } catch(e){}
})();
`,
		uaJSON, prof.Screen.W, prof.Screen.H, prof.DPR,
		platJSON, vendJSON,
		prof.MaxTouchPoints, prof.HardwareConcurrency, prof.DeviceMemory,
		langsJSON, firstLang,
		prof.Screen.ColorDepth, prof.Screen.PixelDepth,
		glVendJSON, glRendJSON, glUnvJSON, glUnrJSON,
	)
}

// PickBrowser locates Chrome or Edge on the local machine.
func PickBrowser() string {
	var candidates []string
	if runtime.GOOS == "windows" {
		candidates = []string{
			`C:\Program Files\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Google\Chrome\Application\chrome.exe`,
			`C:\Program Files (x86)\Microsoft\Edge\Application\msedge.exe`,
			`C:\Program Files\Microsoft\Edge\Application\msedge.exe`,
		}
	} else if runtime.GOOS == "darwin" {
		candidates = []string{
			"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
			"/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge",
		}
	} else {
		candidates = []string{
			"/usr/bin/google-chrome",
			"/usr/bin/chromium",
			"/usr/bin/chromium-browser",
			"/usr/bin/microsoft-edge",
		}
	}
	for _, p := range candidates {
		if st, err := os.Stat(p); err == nil && !st.IsDir() {
			return p
		}
	}
	return ""
}

// SendSMSResult captures the outcome of the interactive captcha + SMS send flow.
type SendSMSResult struct {
	Verdict    string `json:"verdict"` // "sent" | "verify_failed" | "error"
	HTTPStatus int    `json:"status"`
	Resp       string `json:"resp"`
	PhoneTail  string `json:"phone_tail"`
	TicketLen  int    `json:"ticket_len"`
	Timestamp  string `json:"ts"`
}

// SendSMSWithBrowserCaptcha opens Chrome/Edge with mobile emulation + spoof JS so the
// user can manually complete the Aliyun slider captcha, then sends captchaSms via App contract.
func (c *Client) SendSMSWithBrowserCaptcha(ctx context.Context, phone string, timeout time.Duration, logf func(string)) (*SendSMSResult, error) {
	if logf == nil {
		logf = func(string) {}
	}
	if timeout <= 0 {
		timeout = 300 * time.Second
	}
	_ = c.Paths.EnsureWorkDirs()

	exe := PickBrowser()
	if exe == "" {
		return nil, fmt.Errorf("未找到 Chrome 或 Edge 浏览器")
	}

	ua := c.Paths.LoadWebViewUA()
	prof := c.Paths.LoadDeviceProfile()
	contract := c.Paths.LoadAppContract()
	spoofJS := BuildSpoofJS(prof, ua)

	logf(fmt.Sprintf("目标手机号: %s | 浏览器: %s", MaskPhone(phone), exe))
	logf("正在打开官方人机校验页，请在弹出的浏览器窗口里手动拖动滑块…")

	port, err := pickFreePort()
	if err != nil {
		return nil, fmt.Errorf("分配调试端口失败: %w", err)
	}
	tmpProfile, err := os.MkdirTemp("", "mixue-captcha-*")
	if err != nil {
		return nil, fmt.Errorf("创建临时浏览器目录失败: %w", err)
	}
	defer func() {
		go func(dir string) {
			time.Sleep(800 * time.Millisecond)
			_ = os.RemoveAll(dir)
		}(tmpProfile)
	}()

	args := []string{
		fmt.Sprintf("--remote-debugging-port=%d", port),
		"--user-data-dir=" + tmpProfile,
		"--no-first-run",
		"--no-default-browser-check",
		"--disable-blink-features=AutomationControlled",
		"--disable-extensions",
		"--disable-sync",
		"--disable-background-networking",
		"--window-size=460,980",
		"--window-position=40,40",
		"--user-agent=" + ua,
		"about:blank",
	}
	cmd := exec.Command(exe, args...)
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("启动浏览器失败: %w", err)
	}
	closed := false
	closeBrowserProc := func(bCtx context.Context) {
		if closed {
			return
		}
		closed = true
		if bCtx != nil {
			cCtx, cCancel := context.WithTimeout(bCtx, 2*time.Second)
			_, _ = chromedp.Call(cCtx, browser.Close, cdp.Empty{})
			cCancel()
		}
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
			_, _ = cmd.Process.Wait()
		}
	}

	wsURL, err := waitDevToolsWS(ctx, port, 20*time.Second)
	if err != nil {
		closeBrowserProc(nil)
		return nil, fmt.Errorf("等待浏览器调试端口就绪失败: %w", err)
	}

	allocCtx, cancelAlloc := remote.NewAllocator(ctx, wsURL)
	defer cancelAlloc()

	browserCtx, cancelBrowser := chromedp.NewContext(allocCtx)
	defer func() {
		closeBrowserProc(browserCtx)
		cancelBrowser()
	}()

	runCtx, cancelTimeout := context.WithTimeout(browserCtx, timeout)
	defer cancelTimeout()

	targetURL := fmt.Sprintf("%s#/captcha?id=%s&h5Jump=1", H5Origin, SceneDefault)

	// Setup kernel-level mobile emulation + init scripts before navigation.
	// Use page.Navigate (non-blocking like domcontentloaded) and page.BringToFront.
	err = chromedp.Do(browserCtx,
		chromedp.Func(func(ctx context.Context, _ *chromedp.Target) error {
			if _, err := chromedp.Call(ctx, emulation.SetUserAgentOverride, emulation.SetUserAgentOverrideParams{
				UserAgent: ua,
			}); err != nil {
				return err
			}
			if _, err := chromedp.Call(ctx, emulation.SetDeviceMetricsOverride, emulation.SetDeviceMetricsOverrideParams{
				Width:             int64(prof.Screen.W),
				Height:            int64(prof.Screen.H),
				DeviceScaleFactor: prof.DPR,
				Mobile:            true,
			}); err != nil {
				return err
			}
			if _, err := chromedp.Call(ctx, emulation.SetTouchEmulationEnabled, emulation.SetTouchEmulationEnabledParams{
				Enabled:        true,
				MaxTouchPoints: int64(prof.MaxTouchPoints),
			}); err != nil {
				return err
			}
			if _, err := chromedp.Call(ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
				Source: CaptchaInitScript,
			}); err != nil {
				return err
			}
			if _, err := chromedp.Call(ctx, page.AddScriptToEvaluateOnNewDocument, page.AddScriptToEvaluateOnNewDocumentParams{
				Source: spoofJS,
			}); err != nil {
				return err
			}
			if _, err := chromedp.Call(ctx, page.Navigate, page.NavigateParams{
				URL: targetURL,
			}); err != nil {
				return err
			}
			_, _ = chromedp.Call(ctx, page.BringToFront, cdp.Empty{})
			return nil
		}),
	)
	if err != nil {
		return nil, fmt.Errorf("打开校验页失败: %w", err)
	}

	// Best-effort clear any stale token from previous rounds after initial load.
	time.Sleep(1200 * time.Millisecond)
	_, _ = chromedp.Run(runCtx, chromedp.Evaluate[chromedp.Void](`(function(){ try{localStorage.removeItem('captchaVerifyParam');}catch(e){} try{window.__captchaToken=null;}catch(e){} })()`))

	logf("校验页已就绪（已注入移动端仿真与指纹），等待滑块通过…")

	// Poll for ticket from localStorage or window.__captchaToken
	var ticket string
	start := time.Now()
	lastLog := time.Time{}

	type pollState struct {
		LS          string `json:"ls"`
		G           string `json:"g"`
		HasElement  bool   `json:"hasElement"`
		AliyunReady bool   `json:"aliyunReady"`
	}

	pollExpr := `(function(){
		var ls = null, g = null;
		try { ls = localStorage.getItem('captchaVerifyParam'); } catch(e){}
		try { g = window.__captchaToken || null; } catch(e){}
		var el = document.querySelector('#captcha-element');
		return {
			ls: ls || '',
			g: (typeof g === 'string') ? g : (g ? JSON.stringify(g) : ''),
			hasElement: !!el,
			aliyunReady: (typeof window.initAliyunCaptcha === 'function')
		};
	})()`

	for {
		if runCtx.Err() != nil {
			return nil, fmt.Errorf("等待滑块超时或已取消")
		}
		st, err := chromedp.Run(runCtx, chromedp.Evaluate[pollState](pollExpr))
		if err == nil {
			if st.LS != "" {
				ticket = st.LS
				break
			}
			if st.G != "" {
				ticket = st.G
				break
			}
		}
		if time.Since(lastLog) >= 8*time.Second {
			lastLog = time.Now()
			logf(fmt.Sprintf("  [%3.0fs] 等待滑块… 元素=%v 阿里云SDK=%v", time.Since(start).Seconds(), st.HasElement, st.AliyunReady))
		}
		select {
		case <-runCtx.Done():
			return nil, fmt.Errorf("等待滑块超时或已取消")
		case <-time.After(300 * time.Millisecond):
		}
	}

	logf(fmt.Sprintf("校验通过，已获取票据（%d 字符），正在发送短信验证码…", len(ticket)))
	closeBrowserProc(browserCtx)
	cancelBrowser()
	cancelAlloc()

	// Save ticket metadata (without logging plaintext)
	if tb, err := json.Marshal(map[string]any{
		"ticket": ticket,
		"len":    len(ticket),
		"ts":     time.Now().Format("2006-01-02 15:04:05"),
	}); err == nil {
		_ = os.WriteFile(c.Paths.TicketFile, tb, 0o600)
	}

	// Send SMS using App contract
	status, respTxt, err := PostAppContractSMS(ctx, phone, ticket, contract)
	if err != nil {
		return nil, fmt.Errorf("发码请求失败: %w", err)
	}

	verdict := ClassifySMSResponse(respTxt)
	tail := phone
	if len(tail) > 4 {
		tail = tail[len(tail)-4:]
	}
	res := &SendSMSResult{
		Verdict:    verdict,
		HTTPStatus: status,
		Resp:       respTxt,
		PhoneTail:  tail,
		TicketLen:  len(ticket),
		Timestamp:  time.Now().Format("2006-01-02 15:04:05"),
	}
	if rb, err := json.MarshalIndent(res, "", "  "); err == nil {
		_ = os.WriteFile(c.Paths.SendResultFile, rb, 0o644)
	}
	logf(fmt.Sprintf("发码响应: HTTP %d → 判定: %s (%s)", status, verdict, truncate(respTxt, 200)))
	return res, nil
}

// PostAppContractSMS sends POST /api/v1/app/captchaSms using the App contract.
func PostAppContractSMS(ctx context.Context, phone, ticket string, contract config.AppContract) (int, string, error) {
	tVal, _ := strconv.ParseInt(contract.T, 10, 64)
	body := map[string]any{
		"mobilePhone":        phone,
		"t":                  tVal,
		"appId":              contract.AppID,
		"sign":               contract.Sign,
		"captchaVerifyParam": ticket,
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return 0, "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, BaseAPI+CaptchaSMSPath, bytes.NewReader(payload))
	if err != nil {
		return 0, "", err
	}
	req.Header.Set("app", "mxbc")
	req.Header.Set("appchannel", "mxbc")
	req.Header.Set("appversion", "3.3.67")
	req.Header.Set("User-Agent", "HONOR LGE-AN00 Android15 API35")
	req.Header.Set("Accept", "*/*")
	req.Header.Set("Content-Type", "application/json; charset=UTF-8")
	for k, v := range contract.Headers {
		req.Header.Set(k, v)
	}

	client := &http.Client{Timeout: 30 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return 0, "", err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(raw), nil
}

// ClassifySMSResponse strictly checks top-level code == 0.
func ClassifySMSResponse(respText string) string {
	var d map[string]any
	if err := json.Unmarshal([]byte(respText), &d); err != nil || d == nil {
		return "error"
	}
	if code, ok := TopCode(d); ok && code == 0 {
		return "sent"
	}
	if msg, ok := d["msg"].(string); ok && strings.Contains(msg, "人机验证") {
		return "verify_failed"
	}
	return "error"
}

func pickFreePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port, nil
}

func waitDevToolsWS(ctx context.Context, port int, timeout time.Duration) (string, error) {
	httpClient := &http.Client{
		Timeout: 2 * time.Second,
		Transport: &http.Transport{
			Proxy: nil, // never let system proxy intercept 127.0.0.1
		},
	}
	versionURL := fmt.Sprintf("http://127.0.0.1:%d/json/version", port)
	deadline := time.Now().Add(timeout)
	var lastErr error
	for time.Now().Before(deadline) {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		req, _ := http.NewRequestWithContext(ctx, http.MethodGet, versionURL, nil)
		resp, err := httpClient.Do(req)
		if err == nil {
			body, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode == 200 {
				var info struct {
					WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
				}
				if json.Unmarshal(body, &info) == nil && info.WebSocketDebuggerURL != "" {
					return info.WebSocketDebuggerURL, nil
				}
			}
			lastErr = fmt.Errorf("HTTP %d", resp.StatusCode)
		} else {
			lastErr = err
		}
		select {
		case <-ctx.Done():
			return "", ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
	return "", fmt.Errorf("超时未连上浏览器 DevTools (127.0.0.1:%d): %v", port, lastErr)
}
