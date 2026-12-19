package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// DefaultAppWebViewUA is the exact App WebView User-Agent string captured from device.
const DefaultAppWebViewUA = "Mozilla/5.0 (Linux; Android 15; LGE-AN00 Build/HONORLGE-AN00; wv) AppleWebKit/537.36 (KHTML, like Gecko) Version/4.0 Chrome/150.0.7871.181 Mobile Safari/537.36mxsa_mxbc"

// Paths centralizes all runtime and config file paths.
type Paths struct {
	Root           string
	Core           string
	Work           string
	Inbox          string
	Secrets        string
	Shots          string
	Snapshots      string
	StrictImg      string
	CredsFile      string
	BrowserProfile string
	TicketFile     string
	SendResultFile string
	InjBrowser     string
	InjRunScript   string
}

// Resolve locates the project root (directory containing core/ or work/, or cwd).
func Resolve() Paths {
	root := findRoot()
	work := filepath.Join(root, "work")
	return Paths{
		Root:           root,
		Core:           filepath.Join(root, "core"),
		Work:           work,
		Inbox:          filepath.Join(work, "inbox"),
		Secrets:        filepath.Join(work, "secrets"),
		Shots:          filepath.Join(work, "shots"),
		Snapshots:      filepath.Join(work, "upload_snapshots"),
		StrictImg:      filepath.Join(work, "mixue_sticker_strict.png"),
		CredsFile:      filepath.Join(work, "secrets", "mixue_creds.json"),
		BrowserProfile: filepath.Join(work, "chrome_captcha_send"),
		TicketFile:     filepath.Join(work, "pc_ticket.json"),
		SendResultFile: filepath.Join(work, "pc_send_result.json"),
		InjBrowser:     filepath.Join(work, "mixue_swap_browser.js"),
		InjRunScript:   filepath.Join(work, "mixue_swap_inject.js"),
	}
}

func findRoot() string {
	if env := strings.TrimSpace(os.Getenv("MIXUE_ROOT")); env != "" {
		return env
	}
	cwd, err := os.Getwd()
	if err == nil {
		if hasCoreOrWork(cwd) {
			return cwd
		}
		if parent := filepath.Dir(cwd); hasCoreOrWork(parent) {
			return parent
		}
	}
	if exe, err := os.Executable(); err == nil {
		dir := filepath.Dir(exe)
		if hasCoreOrWork(dir) {
			return dir
		}
	}
	if cwd != "" {
		return cwd
	}
	return "."
}

func hasCoreOrWork(dir string) bool {
	if st, err := os.Stat(filepath.Join(dir, "core")); err == nil && st.IsDir() {
		return true
	}
	if st, err := os.Stat(filepath.Join(dir, "work")); err == nil && st.IsDir() {
		return true
	}
	return false
}

// EnsureWorkDirs creates runtime directories as needed.
func (p Paths) EnsureWorkDirs() error {
	for _, d := range []string{p.Work, p.Inbox, p.Secrets, p.Shots, p.Snapshots} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	return nil
}

// AppContract holds the App-family request template (core/app_contract.json).
type AppContract struct {
	AppID   string            `json:"appId"`
	T       string            `json:"t"`
	Sign    string            `json:"sign"`
	Headers map[string]string `json:"headers"`
}

// DefaultAppContract returns the built-in captured contract template.
func DefaultAppContract() AppContract {
	return AppContract{
		AppID: "ba660596c1d911ebabac005056883e3e",
		T:     "1797628072835",
		Sign:  "zubTWhfMdFjPxqIA6iIBmSOIC3o1ePGB2HISjYkOZaZ2yn8lwDNWz72QUxiZgFfzckMBNQojalt6us7Jypw56Y5texUMxumB1zth__YXWqeJVpCI13XZiLSrlSrQFUXSRbsx5SUegPaPCYpefwS60664Aw54crbjS67plVwWEXs7xD_0UzCX5liwbAZmIHsogCG2Vi3JcLo3RndC3ak_7iTW3MV4B52E6zFziuVXKIs2tG4he3Mp9Ll7SEgZWPU0aQDkWIweYg6q6uWVB3iTqfyGh_XniDrhniOHYZcp6Sig5KYXqJ6lZwPN7soqDjMMpqN5r1Y0espPB82jp5vL9A==",
		Headers: map[string]string{
			"app":        "mxbc",
			"appchannel": "mxbc",
			"appversion": "3.3.67",
			"User-Agent": "HONOR LGE-AN00 Android15 API35",
		},
	}
}

// LoadAppContract reads core/app_contract.json, falling back to built-in defaults.
func (p Paths) LoadAppContract() AppContract {
	def := DefaultAppContract()
	raw, err := os.ReadFile(filepath.Join(p.Core, "app_contract.json"))
	if err != nil {
		return def
	}
	var c AppContract
	if err := json.Unmarshal(raw, &c); err != nil || c.AppID == "" {
		return def
	}
	if len(c.Headers) == 0 {
		c.Headers = def.Headers
	}
	return c
}

// DeviceProfile holds the mobile fingerprint profile (core/device_profile.json).
type DeviceProfile struct {
	Platform            string   `json:"platform"`
	Vendor              string   `json:"vendor"`
	Languages           []string `json:"languages"`
	Language            string   `json:"language"`
	MaxTouchPoints      int      `json:"maxTouchPoints"`
	HardwareConcurrency int      `json:"hardwareConcurrency"`
	DeviceMemory        int      `json:"deviceMemory"`
	DPR                 float64  `json:"dpr"`
	Screen              struct {
		W          int `json:"w"`
		H          int `json:"h"`
		ColorDepth int `json:"colorDepth"`
		PixelDepth int `json:"pixelDepth"`
	} `json:"screen"`
	WebGL struct {
		Vendor           string `json:"vendor"`
		Renderer         string `json:"renderer"`
		UnmaskedVendor   string `json:"unmaskedVendor"`
		UnmaskedRenderer string `json:"unmaskedRenderer"`
	} `json:"webgl"`
}

// DefaultDeviceProfile returns the built-in Android 15 / LGE-AN00 / Adreno 730 profile.
func DefaultDeviceProfile() DeviceProfile {
	var p DeviceProfile
	p.Platform = "Linux armv81"
	p.Vendor = "Google Inc."
	p.Languages = []string{"zh-CN", "en-US"}
	p.Language = "zh-CN"
	p.MaxTouchPoints = 5
	p.HardwareConcurrency = 8
	p.DeviceMemory = 8
	p.DPR = 3.25
	p.Screen.W = 377
	p.Screen.H = 820
	p.Screen.ColorDepth = 24
	p.Screen.PixelDepth = 24
	p.WebGL.Vendor = "WebKit"
	p.WebGL.Renderer = "WebKit WebGL"
	p.WebGL.UnmaskedVendor = "Google Inc. (Qualcomm)"
	p.WebGL.UnmaskedRenderer = "ANGLE (Qualcomm, Adreno (TM) 730, OpenGL ES 3.2)"
	return p
}

// LoadDeviceProfile reads core/device_profile.json, falling back to built-in defaults.
func (p Paths) LoadDeviceProfile() DeviceProfile {
	def := DefaultDeviceProfile()
	raw, err := os.ReadFile(filepath.Join(p.Core, "device_profile.json"))
	if err != nil {
		return def
	}
	var prof DeviceProfile
	if err := json.Unmarshal(raw, &prof); err != nil {
		return def
	}
	if prof.Platform == "" {
		prof.Platform = def.Platform
	}
	if prof.Vendor == "" {
		prof.Vendor = def.Vendor
	}
	if len(prof.Languages) == 0 {
		prof.Languages = def.Languages
	}
	if prof.Screen.W == 0 {
		prof.Screen.W = def.Screen.W
	}
	if prof.Screen.H == 0 {
		prof.Screen.H = def.Screen.H
	}
	if prof.Screen.ColorDepth == 0 {
		prof.Screen.ColorDepth = def.Screen.ColorDepth
	}
	if prof.Screen.PixelDepth == 0 {
		prof.Screen.PixelDepth = def.Screen.PixelDepth
	}
	if prof.DPR == 0 {
		prof.DPR = def.DPR
	}
	if prof.MaxTouchPoints == 0 {
		prof.MaxTouchPoints = def.MaxTouchPoints
	}
	if prof.HardwareConcurrency == 0 {
		prof.HardwareConcurrency = def.HardwareConcurrency
	}
	if prof.DeviceMemory == 0 {
		prof.DeviceMemory = def.DeviceMemory
	}
	if prof.WebGL.Vendor == "" {
		prof.WebGL.Vendor = def.WebGL.Vendor
	}
	if prof.WebGL.Renderer == "" {
		prof.WebGL.Renderer = def.WebGL.Renderer
	}
	if prof.WebGL.UnmaskedVendor == "" {
		prof.WebGL.UnmaskedVendor = def.WebGL.UnmaskedVendor
	}
	if prof.WebGL.UnmaskedRenderer == "" {
		prof.WebGL.UnmaskedRenderer = def.WebGL.UnmaskedRenderer
	}
	return prof
}

// LoadWebViewUA reads core/app_webview_ua.txt, falling back to DefaultAppWebViewUA.
func (p Paths) LoadWebViewUA() string {
	raw, err := os.ReadFile(filepath.Join(p.Core, "app_webview_ua.txt"))
	if err != nil {
		return DefaultAppWebViewUA
	}
	ua := strings.TrimSpace(string(raw))
	if ua == "" {
		return DefaultAppWebViewUA
	}
	return ua
}
